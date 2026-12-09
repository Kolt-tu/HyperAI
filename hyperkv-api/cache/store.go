package cache

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"hyperkv-api/resp"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	ContextPrefix     = "ai_chat_service_"
	keyTokensConsumed = "stats:tokens_consumed"
	keyTokensSaved    = "stats:tokens_saved"
	keyLLMCalls       = "stats:llm_calls"
	keyExactHits      = "stats:exact_hits"
	keySemanticHits   = "stats:semantic_hits"
	keyTotalRecords   = "stats:total_records"
	keyRecordSeq      = "rec:seq"
)

// CachedQA 统一存储在 HyperKV 中的结构化问答缓存条目
type CachedQA struct {
	Question         string `json:"q"`
	Answer           string `json:"a"`
	PromptTokens     int    `json:"pt"`
	CompletionTokens int    `json:"ct"`
	TotalTokens      int    `json:"tt"`
	Model            string `json:"m"`
	CreatedAt        int64  `json:"ts"`
}

// ChatRecord 全量对话账本记录（写入 HyperKV Master 并同步到 Slave）
type ChatRecord struct {
	ID              int64    `json:"id"`
	UserMsg         string   `json:"user_msg"`
	UserMsgTokens   int      `json:"user_msg_tokens"`
	UserMsgKeywords []string `json:"user_msg_keywords"`
	AIMsg           string   `json:"ai_msg"`
	AIMsgTokens     int      `json:"ai_msg_tokens"`
	ReqTokens       int      `json:"req_tokens"`
	Source          string   `json:"source"`
	Model           string   `json:"model"`
	CreatedAt       int64    `json:"created_at"`
}

// StatsSnapshot HyperAI + HyperKV 实时统计快照（含当前读节点标识）
type StatsSnapshot struct {
	Product        string  `json:"product"`
	Engine         string  `json:"engine"`
	ReadNode       string  `json:"read_node"`
	TokensConsumed int64   `json:"tokens_consumed"`
	TokensSaved    int64   `json:"tokens_saved"`
	TokenSaveRate  float64 `json:"token_save_rate"`
	LLMCalls       int64   `json:"llm_calls"`
	ExactHits      int64   `json:"exact_hits"`
	SemanticHits   int64   `json:"semantic_hits"`
	CacheHitRate   float64 `json:"cache_hit_rate"`
	TotalRecords   int64   `json:"total_records"`
	VectorCount    int64   `json:"vector_count"`
}

// LookupResult 缓存检索结果（L1 精确 + L2 语义）
type LookupResult struct {
	Hit        bool      `json:"hit"`
	IsSemantic bool      `json:"is_semantic"`
	Similarity float32   `json:"similarity"`
	ReadNode   string    `json:"read_node"`
	Vector     []float32 `json:"vector,omitempty"`
	QA         *CachedQA `json:"qa,omitempty"`
}

// Config cache-system 内部编排配置
type Config struct {
	MasterAddr        string
	SlaveAddr         string
	EmbeddingURL      string
	TokenizerURL      string
	SemanticThreshold float64
}

// Store 封装 cache-system：Master 写（SET + VSET 向量同步）、Slave 读（GET + VSEARCH 语义检索），
// 并协调内部 ONNX Embedding 与 Tokenizer 微服务
type Store struct {
	masterPool       *resp.Pool
	slavePool        *resp.Pool
	embeddingURL     string
	tokenizerURL     string
	defaultThreshold float64
	httpClient       *http.Client
}

// NewStore 初始化主从读写分离连接池（启动时重试等待 Master 就绪）
func NewStore(cfg Config) (*Store, error) {
	if strings.TrimSpace(cfg.MasterAddr) == "" {
		return nil, fmt.Errorf("master addr cannot be empty")
	}
	if cfg.SemanticThreshold <= 0 || cfg.SemanticThreshold > 1 {
		cfg.SemanticThreshold = 0.85
	}

	masterPool := resp.NewPool(cfg.MasterAddr)
	var lastErr error
	ready := false
	for i := 0; i < 15; i++ {
		c, err := resp.Dial(cfg.MasterAddr)
		if err == nil {
			if pingErr := c.Ping(context.Background()); pingErr == nil {
				masterPool.Put(c)
				ready = true
				break
			} else {
				_ = c.Close()
				lastErr = pingErr
			}
		} else {
			lastErr = err
		}
		time.Sleep(1 * time.Second)
	}
	if !ready {
		return nil, fmt.Errorf("hyperkv master connect failed (%s): %w", cfg.MasterAddr, lastErr)
	}

	var slavePool *resp.Pool
	if strings.TrimSpace(cfg.SlaveAddr) != "" {
		slavePool = resp.NewPool(cfg.SlaveAddr)
	}

	return &Store{
		masterPool:       masterPool,
		slavePool:        slavePool,
		embeddingURL:     strings.TrimRight(cfg.EmbeddingURL, "/"),
		tokenizerURL:     strings.TrimRight(cfg.TokenizerURL, "/"),
		defaultThreshold: cfg.SemanticThreshold,
		httpClient: &http.Client{
			Timeout: 8 * time.Second,
			Transport: &http.Transport{
				MaxIdleConns:        50,
				MaxIdleConnsPerHost: 20,
				IdleConnTimeout:     90 * time.Second,
			},
		},
	}, nil
}

// readClient 优先获取从库读连接；若从库未配置或不可用，透明降级为主库连接
func (s *Store) readClient() (*resp.Pool, *resp.Client, string) {
	if s.slavePool != nil {
		if c := s.slavePool.Get(); c != nil {
			return s.slavePool, c, "slave"
		}
	}
	if c := s.masterPool.Get(); c != nil {
		return s.masterPool, c, "master-fallback"
	}
	return nil, nil, ""
}

// HealthCheck 检查 Master（强依赖）与 Slave（弱依赖）状态
func (s *Store) HealthCheck(ctx context.Context) (masterOK bool, slaveState string) {
	mc := s.masterPool.Get()
	if mc != nil {
		masterOK = mc.Ping(ctx) == nil
		s.masterPool.Put(mc)
	}
	if s.slavePool == nil {
		slaveState = "disabled"
	} else {
		sc := s.slavePool.Get()
		if sc != nil && sc.Ping(ctx) == nil {
			slaveState = "ok"
		} else {
			slaveState = "degraded"
		}
		s.slavePool.Put(sc)
	}
	return masterOK, slaveState
}

func decodeCachedQA(raw string) *CachedQA {
	qa := &CachedQA{}
	if strings.HasPrefix(strings.TrimSpace(raw), "{") {
		if err := json.Unmarshal([]byte(raw), qa); err == nil && qa.Answer != "" {
			return qa
		}
	}
	return &CachedQA{Answer: raw}
}

func (s *Store) GetEmbedding(ctx context.Context, text string) ([]float32, error) {
	if s.embeddingURL == "" {
		return nil, fmt.Errorf("embedding url not configured")
	}
	body, err := json.Marshal(map[string]string{"text": text})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.embeddingURL+"/embed", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	rsp, err := s.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer rsp.Body.Close()

	var parsed struct {
		Code   int       `json:"code"`
		Vector []float32 `json:"vector"`
		Msg    string    `json:"msg"`
	}
	if err := json.NewDecoder(rsp.Body).Decode(&parsed); err != nil {
		return nil, err
	}
	if parsed.Code != 200 || len(parsed.Vector) == 0 {
		return nil, fmt.Errorf("embedding error: %s", parsed.Msg)
	}
	return parsed.Vector, nil
}

func (s *Store) GetTokens(ctx context.Context, role, content, name, model string) (int, error) {
	if s.tokenizerURL == "" {
		return 0, fmt.Errorf("tokenizer url not configured")
	}
	if model == "" {
		model = "gpt-3.5-turbo"
	}
	payload := map[string]string{"role": role, "content": content}
	if name != "" {
		payload["name"] = name
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, fmt.Sprintf("%s/tokenizer/%s", s.tokenizerURL, model), bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	rsp, err := s.httpClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer rsp.Body.Close()

	var parsed struct {
		Code   int    `json:"code"`
		Tokens int    `json:"num_tokens"`
		Msg    string `json:"msg"`
	}
	if err := json.NewDecoder(rsp.Body).Decode(&parsed); err != nil {
		return 0, err
	}
	if parsed.Code != 200 {
		return 0, fmt.Errorf("tokenizer error: %s", parsed.Msg)
	}
	return parsed.Tokens, nil
}

// LookupCache 在 Slave 节点上依次执行 L1 精确缓存 GET 与 L2 语义检索 VSEARCH
func (s *Store) LookupCache(ctx context.Context, query string, enableCache, enableSemantic bool, threshold float32) (*LookupResult, error) {
	res := &LookupResult{}
	if !enableCache || strings.TrimSpace(query) == "" {
		return res, nil
	}
	rPool, rc, node := s.readClient()
	if rc == nil {
		return nil, fmt.Errorf("hyperkv: no read node available")
	}
	defer rPool.Put(rc)
	res.ReadNode = node

	// L1: 在从库 O(1) 精确命中
	exactKey := BuildKey(query)
	if val, err := rc.Get(ctx, exactKey); err == nil && strings.TrimSpace(val) != "" {
		res.Hit = true
		res.Similarity = 1.0
		res.QA = decodeCachedQA(val)
		return res, nil
	} else if err != nil && err != resp.ErrNil {
		return res, err
	}

	// L2: 在从库执行近似语义向量检索（先检查 VSIZE，空库短路不调用 ONNX）
	if !enableSemantic {
		return res, nil
	}
	if vsize, err := rc.VSize(ctx); err == nil && vsize == 0 {
		return res, nil
	}

	vec, err := s.GetEmbedding(ctx, NormalizeQuestion(query))
	if err != nil {
		return res, nil // Embedding 异常降级走 LLM，不阻断对话
	}
	res.Vector = vec

	if threshold <= 0 || threshold > 1 {
		threshold = float32(s.defaultThreshold)
	}
	if IsContextualCacheQuery(query) && threshold < 0.88 {
		threshold = 0.88
	}

	matches, err := rc.VSearch(ctx, 5, threshold, vec)
	if err != nil || len(matches) == 0 {
		return res, err
	}
	for _, m := range matches {
		raw, gErr := rc.Get(ctx, m.Key)
		if gErr != nil || strings.TrimSpace(raw) == "" {
			continue
		}
		qa := decodeCachedQA(raw)
		if !IsSemanticCandidateCompatible(query, qa.Question) {
			continue
		}
		res.Hit = true
		res.IsSemantic = true
		res.Similarity = m.Score
		res.QA = qa
		return res, nil
	}
	return res, nil
}

// SaveQAWithVector 将精确问答缓存与语义向量写入 Master（自动主从同步到 Slave）
func (s *Store) SaveQAWithVector(ctx context.Context, semKey string, qa *CachedQA, vec []float32, enableSemantic bool) error {
	if qa == nil || strings.TrimSpace(qa.Answer) == "" {
		return nil
	}
	if len(vec) == 0 && enableSemantic {
		if v, err := s.GetEmbedding(ctx, NormalizeQuestion(qa.Question)); err == nil {
			vec = v
		}
	}
	mc := s.masterPool.Get()
	if mc == nil {
		return fmt.Errorf("hyperkv: master unavailable")
	}
	defer s.masterPool.Put(mc)

	bts, err := json.Marshal(qa)
	if err != nil {
		return err
	}
	payload := string(bts)
	if err := mc.Set(ctx, BuildKey(qa.Question), payload); err != nil {
		return err
	}
	if len(vec) > 0 && semKey != "" {
		if err := mc.Set(ctx, semKey, payload); err != nil {
			return err
		}
		if err := mc.VSet(ctx, semKey, vec); err != nil {
			return err
		}
	}
	return nil
}

func contextKey(key string) string {
	return ContextPrefix + key
}

// GetContext 从 Slave 读取多轮上下文节点（未命中时回读 Master 避免异步复制极短窗口遗漏）
func (s *Store) GetContext(ctx context.Context, key string) (string, bool, error) {
	fullKey := contextKey(key)
	rPool, rc, node := s.readClient()
	if rc != nil {
		val, err := rc.Get(ctx, fullKey)
		rPool.Put(rc)
		if err == nil {
			return val, true, nil
		}
		if err != resp.ErrNil {
			return "", false, err
		}
	}
	if node == "slave" {
		if mc := s.masterPool.Get(); mc != nil {
			val, err := mc.Get(ctx, fullKey)
			s.masterPool.Put(mc)
			if err == nil {
				return val, true, nil
			}
			if err != resp.ErrNil {
				return "", false, err
			}
		}
	}
	return "", false, nil
}

// SetContext 将多轮上下文节点写入 Master（SETEX 带 TTL）
func (s *Store) SetContext(ctx context.Context, key, value string, ttlSeconds int) error {
	mc := s.masterPool.Get()
	if mc == nil {
		return fmt.Errorf("hyperkv: master unavailable")
	}
	defer s.masterPool.Put(mc)
	return mc.SetEx(ctx, contextKey(key), value, ttlSeconds)
}

// SaveChatRecord 将全量对话记录写入 Master
func (s *Store) SaveChatRecord(ctx context.Context, rec *ChatRecord) (int64, error) {
	if rec == nil {
		return 0, nil
	}
	mc := s.masterPool.Get()
	if mc == nil {
		return 0, fmt.Errorf("hyperkv: master unavailable")
	}
	defer s.masterPool.Put(mc)

	id, err := mc.IncrBy(ctx, keyRecordSeq, 1)
	if err != nil {
		return 0, err
	}
	rec.ID = id
	bts, err := json.Marshal(rec)
	if err != nil {
		return id, err
	}
	if err := mc.Set(ctx, fmt.Sprintf("rec:%d", id), string(bts)); err != nil {
		return id, err
	}
	_, _ = mc.IncrBy(ctx, keyTotalRecords, 1)
	return id, nil
}

// RecordCacheHit 在 Master 原子累加缓存命中与节省 Token 数
func (s *Store) RecordCacheHit(ctx context.Context, isSemantic bool, savedTokens int) error {
	mc := s.masterPool.Get()
	if mc == nil {
		return fmt.Errorf("hyperkv: master unavailable")
	}
	defer s.masterPool.Put(mc)
	if isSemantic {
		_, _ = mc.IncrBy(ctx, keySemanticHits, 1)
	} else {
		_, _ = mc.IncrBy(ctx, keyExactHits, 1)
	}
	if savedTokens > 0 {
		_, _ = mc.IncrBy(ctx, keyTokensSaved, int64(savedTokens))
	}
	return nil
}

// RecordLLMUsage 在 Master 原子累加 LLM 调用次数与消耗 Token 数
func (s *Store) RecordLLMUsage(ctx context.Context, consumedTokens int) error {
	mc := s.masterPool.Get()
	if mc == nil {
		return fmt.Errorf("hyperkv: master unavailable")
	}
	defer s.masterPool.Put(mc)
	_, _ = mc.IncrBy(ctx, keyLLMCalls, 1)
	if consumedTokens > 0 {
		_, _ = mc.IncrBy(ctx, keyTokensConsumed, int64(consumedTokens))
	}
	return nil
}

func getInt64FromClient(ctx context.Context, c *resp.Client, key string) int64 {
	v, err := c.Get(ctx, key)
	if err != nil {
		return 0
	}
	n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
	if err != nil {
		return 0
	}
	return n
}

// GetStats 从 Slave（或降级 Master）读取实时统计快照
func (s *Store) GetStats(ctx context.Context) (*StatsSnapshot, error) {
	rPool, rc, node := s.readClient()
	if rc == nil {
		return nil, fmt.Errorf("hyperkv: no read node available")
	}
	defer rPool.Put(rc)

	snap := &StatsSnapshot{
		Product:        "HyperAI",
		Engine:         "HyperKV (Master-Slave)",
		ReadNode:       node,
		TokensConsumed: getInt64FromClient(ctx, rc, keyTokensConsumed),
		TokensSaved:    getInt64FromClient(ctx, rc, keyTokensSaved),
		LLMCalls:       getInt64FromClient(ctx, rc, keyLLMCalls),
		ExactHits:      getInt64FromClient(ctx, rc, keyExactHits),
		SemanticHits:   getInt64FromClient(ctx, rc, keySemanticHits),
		TotalRecords:   getInt64FromClient(ctx, rc, keyTotalRecords),
	}
	if vc, err := rc.VSize(ctx); err == nil {
		snap.VectorCount = vc
	}
	totalTok := snap.TokensConsumed + snap.TokensSaved
	if totalTok > 0 {
		snap.TokenSaveRate = float64(snap.TokensSaved) * 100.0 / float64(totalTok)
	}
	totalReq := snap.LLMCalls + snap.ExactHits + snap.SemanticHits
	if totalReq > 0 {
		snap.CacheHitRate = float64(snap.ExactHits+snap.SemanticHits) * 100.0 / float64(totalReq)
	}
	return snap, nil
}
