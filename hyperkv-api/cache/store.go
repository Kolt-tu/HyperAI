package cache

import (
	"aichat/zrpc"
	"context"
	"encoding/json"
	"fmt"
	"hyperkv-api/resp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	ContextPrefix          = "ai_chat_service_"
	DefaultCacheTTLSeconds = 604800 // 7 天默认缓存 TTL，避免持久化体积无限膨胀
	keyTokensConsumed      = "stats:tokens_consumed"
	keyTokensSaved         = "stats:tokens_saved"
	keyLLMCalls            = "stats:llm_calls"
	keyExactHits           = "stats:exact_hits"
	keySemanticHits        = "stats:semantic_hits"
	keyTotalRecords        = "stats:total_records"
	keyRecordSeq           = "rec:seq"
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

// StatsSnapshot HyperAI + HyperKV 实时统计快照
type StatsSnapshot struct {
	Product        string  `json:"product"`
	Engine         string  `json:"engine"`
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
	Vector     []float32 `json:"vector,omitempty"`
	QA         *CachedQA `json:"qa,omitempty"`
}

// Config cache-system 内部编排配置
type Config struct {
	MasterAddr        string
	SlaveAddr         string
	EmbeddingAddr     string
	TokenizerAddr     string
	SemanticThreshold float64
	CacheTTLSeconds   int
}

// Store 封装 cache-system：Master 写（SET/SETEX + VSET 向量同步）、Slave 读（GET + VSEARCH 语义检索），
// 并协调内部 ONNX Embedding (zRPC) 与 Tokenizer (zRPC) 微服务
type Store struct {
	masterPool       *resp.Pool
	slavePool        *resp.Pool
	embedPool        *zrpc.Pool
	tokenizerPool    *zrpc.Pool
	defaultThreshold float64
	cacheTTLSeconds  int
}

const startupProbeRetries = 25

func waitReady(addr, role string) (*resp.Pool, error) {
	pool := resp.NewPool(addr)
	var lastErr error
	for i := 0; i < startupProbeRetries; i++ {
		c, err := resp.Dial(addr)
		if err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			pingErr := c.Ping(ctx)
			cancel()
			_ = c.Close()
			if pingErr == nil {
				return pool, nil
			}
			lastErr = pingErr
		} else {
			lastErr = err
		}
		time.Sleep(1 * time.Second)
	}
	return nil, fmt.Errorf("hyperkv %s connect failed (%s): %w", role, addr, lastErr)
}

func waitZRPCReady(addr, role string) (*zrpc.Pool, error) {
	pool := zrpc.NewPool(addr)
	var lastErr error
	for i := 0; i < startupProbeRetries; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		err := pool.Call(ctx, "Health", "", nil, nil)
		cancel()
		if err == nil {
			return pool, nil
		}
		lastErr = err
		time.Sleep(1 * time.Second)
	}
	return nil, fmt.Errorf("zrpc %s connect failed (%s): %w", role, addr, lastErr)
}

// NewStore 初始化主从读写分离连接池及内部 zRPC 连接池（并发对 Master/Slave/Embedding/Tokenizer 执行启动探活）
func NewStore(cfg Config) (*Store, error) {
	if strings.TrimSpace(cfg.MasterAddr) == "" {
		return nil, fmt.Errorf("master addr cannot be empty")
	}
	if strings.TrimSpace(cfg.SlaveAddr) == "" {
		return nil, fmt.Errorf("slave addr cannot be empty")
	}
	if strings.TrimSpace(cfg.EmbeddingAddr) == "" {
		return nil, fmt.Errorf("embedding addr cannot be empty")
	}
	if strings.TrimSpace(cfg.TokenizerAddr) == "" {
		return nil, fmt.Errorf("tokenizer addr cannot be empty")
	}
	if cfg.SemanticThreshold <= 0 || cfg.SemanticThreshold > 1 {
		cfg.SemanticThreshold = 0.85
	}
	if cfg.CacheTTLSeconds == 0 {
		cfg.CacheTTLSeconds = DefaultCacheTTLSeconds
	}

	var (
		masterPool    *resp.Pool
		slavePool     *resp.Pool
		embedPool     *zrpc.Pool
		tokenizerPool *zrpc.Pool
		errs          [4]error
		wg            sync.WaitGroup
	)
	wg.Add(4)
	go func() {
		defer wg.Done()
		masterPool, errs[0] = waitReady(cfg.MasterAddr, "master")
	}()
	go func() {
		defer wg.Done()
		slavePool, errs[1] = waitReady(cfg.SlaveAddr, "slave")
	}()
	go func() {
		defer wg.Done()
		embedPool, errs[2] = waitZRPCReady(cfg.EmbeddingAddr, "embedding")
	}()
	go func() {
		defer wg.Done()
		tokenizerPool, errs[3] = waitZRPCReady(cfg.TokenizerAddr, "tokenizer")
	}()
	wg.Wait()

	for _, err := range errs {
		if err != nil {
			if masterPool != nil {
				masterPool.Close()
			}
			if slavePool != nil {
				slavePool.Close()
			}
			if embedPool != nil {
				embedPool.Close()
			}
			if tokenizerPool != nil {
				tokenizerPool.Close()
			}
			return nil, err
		}
	}

	return &Store{
		masterPool:       masterPool,
		slavePool:        slavePool,
		embedPool:        embedPool,
		tokenizerPool:    tokenizerPool,
		defaultThreshold: cfg.SemanticThreshold,
		cacheTTLSeconds:  cfg.CacheTTLSeconds,
	}, nil
}

// readClient 严格只从 Slave 获取读连接，不再回退到 Master
func (s *Store) readClient(ctx context.Context) (*resp.Client, error) {
	c := s.slavePool.Get(ctx)
	if c == nil {
		return nil, fmt.Errorf("hyperkv: slave unavailable")
	}
	return c, nil
}

// HealthCheck 检查 Master 与 Slave 状态（双方均为强依赖）
func (s *Store) HealthCheck(ctx context.Context) (masterOK, slaveOK bool) {
	if mc := s.masterPool.Get(ctx); mc != nil {
		masterOK = mc.Ping(ctx) == nil
		s.masterPool.Put(mc)
	}
	if sc := s.slavePool.Get(ctx); sc != nil {
		slaveOK = sc.Ping(ctx) == nil
		s.slavePool.Put(sc)
	}
	return masterOK, slaveOK
}

func decodeCachedQA(raw string) (*CachedQA, bool) {
	qa := &CachedQA{}
	if err := json.Unmarshal([]byte(raw), qa); err != nil || strings.TrimSpace(qa.Answer) == "" {
		return nil, false
	}
	return qa, true
}

func (s *Store) GetEmbedding(ctx context.Context, text string) ([]float32, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	var out struct {
		Vector []float32 `json:"vector"`
	}
	if err := s.embedPool.Call(ctx, "Embed", "", map[string]string{"text": text}, &out); err != nil {
		return nil, fmt.Errorf("embedding zrpc: %w", err)
	}
	if len(out.Vector) == 0 {
		return nil, fmt.Errorf("embedding: empty vector")
	}
	return out.Vector, nil
}

func (s *Store) GetTokens(ctx context.Context, role, content, name, model string) (int, error) {
	if model == "" {
		model = "gpt-3.5-turbo"
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	payload := map[string]string{
		"role":    role,
		"content": content,
		"model":   model,
	}
	if name != "" {
		payload["name"] = name
	}
	var out struct {
		NumTokens int `json:"num_tokens"`
	}
	if err := s.tokenizerPool.Call(ctx, "Tokenize", "", payload, &out); err != nil {
		return 0, fmt.Errorf("tokenizer zrpc: %w", err)
	}
	return out.NumTokens, nil
}

// LookupCache 在 Slave 节点上依次执行 L1 精确缓存 GET 与 L2 语义检索 VSEARCH
func (s *Store) LookupCache(ctx context.Context, query string, enableCache, enableSemantic bool, threshold float32) (*LookupResult, error) {
	res := &LookupResult{}
	if !enableCache || strings.TrimSpace(query) == "" {
		return res, nil
	}
	rc, err := s.readClient(ctx)
	if err != nil {
		return nil, err
	}
	defer s.slavePool.Put(rc)

	// L1: 在从库 O(1) 精确命中
	exactKey := BuildKey(query)
	if val, err := rc.Get(ctx, exactKey); err == nil && strings.TrimSpace(val) != "" {
		if qa, ok := decodeCachedQA(val); ok {
			res.Hit = true
			res.Similarity = 1.0
			res.QA = qa
			return res, nil
		}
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
		return res, nil // Embedding 异常仅跳过语义检索走 LLM，不阻断对话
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
		qa, ok := decodeCachedQA(raw)
		if !ok || !IsSemanticCandidateCompatible(query, qa.Question) {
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

// SaveQAWithVector 将精确问答缓存与语义向量共享同一个 exactKey 写入 Master（SETEX/SET + VSET，避免双份 payload 并控制 TTL）
func (s *Store) SaveQAWithVector(ctx context.Context, qa *CachedQA, vec []float32, enableSemantic bool) error {
	if qa == nil || strings.TrimSpace(qa.Answer) == "" {
		return nil
	}
	if len(vec) == 0 && enableSemantic {
		if v, err := s.GetEmbedding(ctx, NormalizeQuestion(qa.Question)); err == nil {
			vec = v
		}
	}
	mc := s.masterPool.Get(ctx)
	if mc == nil {
		return fmt.Errorf("hyperkv: master unavailable")
	}
	defer s.masterPool.Put(mc)

	bts, err := json.Marshal(qa)
	if err != nil {
		return err
	}
	exactKey := BuildKey(qa.Question)
	payload := string(bts)
	if s.cacheTTLSeconds > 0 {
		if err := mc.SetEx(ctx, exactKey, payload, s.cacheTTLSeconds); err != nil {
			return err
		}
	} else {
		if err := mc.Set(ctx, exactKey, payload); err != nil {
			return err
		}
	}
	if len(vec) > 0 {
		if err := mc.VSet(ctx, exactKey, vec); err != nil {
			return err
		}
	}
	return nil
}

func contextKey(key string) string {
	return ContextPrefix + key
}

// GetContext 严格只从 Slave 读取多轮上下文节点，不回读 Master
func (s *Store) GetContext(ctx context.Context, key string) (string, bool, error) {
	rc, err := s.readClient(ctx)
	if err != nil {
		return "", false, err
	}
	defer s.slavePool.Put(rc)
	val, err := rc.Get(ctx, contextKey(key))
	if err == resp.ErrNil {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return val, true, nil
}

// SetContext 将多轮上下文节点写入 Master（SETEX 带 TTL）
func (s *Store) SetContext(ctx context.Context, key, value string, ttlSeconds int) error {
	mc := s.masterPool.Get(ctx)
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
	mc := s.masterPool.Get(ctx)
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
	mc := s.masterPool.Get(ctx)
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
	mc := s.masterPool.Get(ctx)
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

// GetStats 严格从 Slave 读取实时统计快照（统计数据为亚毫秒级最终一致）
func (s *Store) GetStats(ctx context.Context) (*StatsSnapshot, error) {
	rc, err := s.readClient(ctx)
	if err != nil {
		return nil, err
	}
	defer s.slavePool.Put(rc)

	snap := &StatsSnapshot{
		Product:        "HyperAI",
		Engine:         "HyperKV (Master-Slave)",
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
