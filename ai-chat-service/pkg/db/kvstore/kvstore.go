package kvstore

import (
	"ai-chat-service/pkg/config"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	ContextPrefix      = "ai_chat_service_"
	keyTokensConsumed  = "stats:tokens_consumed"
	keyTokensSaved     = "stats:tokens_saved"
	keyLLMCalls        = "stats:llm_calls"
	keyExactHits       = "stats:exact_hits"
	keySemanticHits    = "stats:semantic_hits"
	keyTotalRecords    = "stats:total_records"
	keyRecordSeq       = "rec:seq"
)

// CachedQA 统一存储在 HyperKV 中的结构化问答缓存条目（含 Token 元数据用于统计节省量）
type CachedQA struct {
	Question         string `json:"q"`
	Answer           string `json:"a"`
	PromptTokens     int    `json:"pt"`
	CompletionTokens int    `json:"ct"`
	TotalTokens      int    `json:"tt"`
	Model            string `json:"m"`
	CreatedAt        int64  `json:"ts"`
}

// ChatRecord 全量对话账本记录（直接持久化到 HyperKV，彻底取代 MySQL）
type ChatRecord struct {
	ID              int64    `json:"id"`
	UserMsg         string   `json:"user_msg"`
	UserMsgTokens   int      `json:"user_msg_tokens"`
	UserMsgKeywords []string `json:"user_msg_keywords"`
	AIMsg           string   `json:"ai_msg"`
	AIMsgTokens     int      `json:"ai_msg_tokens"`
	ReqTokens       int      `json:"req_tokens"`
	Source          string   `json:"source"` // llm / exact_cache / semantic_cache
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

// KVStorePool 基于 sync.Pool 复用面向自研 C 语言 HyperKV 的零依赖 RESP2 长连接池
type KVStorePool interface {
	Get() *Client
	Put(client *Client)
}

type kvstorePool struct {
	addr string
	pool sync.Pool
}

func (p *kvstorePool) dialOrNil() *Client {
	c, err := Dial(p.addr)
	if err != nil {
		return nil
	}
	return c
}

const kvIdleCheckInterval = 20 * time.Second

func (p *kvstorePool) Get() *Client {
	raw := p.pool.Get()
	client, _ := raw.(*Client)
	if client == nil || client.broken || client.conn == nil {
		if client != nil {
			_ = client.Close()
		}
		return p.dialOrNil()
	}
	// 仅在连接空闲超过 20s 时探活，避免每次 Get/Put 都多花 2 次 PING 网络往返
	if time.Since(client.lastUsed) > kvIdleCheckInterval {
		if client.Ping(context.Background()) != nil {
			_ = client.Close()
			return p.dialOrNil()
		}
	}
	return client
}

func (p *kvstorePool) Put(client *Client) {
	if client == nil {
		return
	}
	if client.broken || client.conn == nil {
		_ = client.Close()
		return
	}
	p.pool.Put(client)
}

var pool KVStorePool

// InitKVStore 初始化自研 HyperKV 连接池（内置启动重试，彻底零 Redis / MySQL / 外部向量库依赖）
func InitKVStore(cnf *config.Config) {
	if cnf.KVStore.Host == "" || cnf.KVStore.Port == 0 {
		panic("kvstore.host 与 kvstore.port 不能为空")
	}
	addr := fmt.Sprintf("%s:%d", cnf.KVStore.Host, cnf.KVStore.Port)
	p := &kvstorePool{addr: addr}
	p.pool = sync.Pool{
		New: func() any {
			return p.dialOrNil()
		},
	}

	var lastErr error
	for i := 0; i < 15; i++ {
		c, err := Dial(addr)
		if err == nil {
			if pingErr := c.Ping(context.Background()); pingErr == nil {
				p.Put(c)
				pool = p
				return
			} else {
				_ = c.Close()
				lastErr = pingErr
			}
		} else {
			lastErr = err
		}
		time.Sleep(1 * time.Second)
	}
	panic(fmt.Errorf("HyperKV connect failed after retries (%s): %w", addr, lastErr))
}

func GetPool() KVStorePool {
	return pool
}

// ContextKey 为多轮对话上下文节点构造统一 Key 前缀
func ContextKey(key string, parts ...string) string {
	full := ContextPrefix + key
	if len(parts) == 0 {
		return full
	}
	return full + "_" + strings.Join(parts, "_")
}

// NormalizeQuestion 规范化问题文本（去首尾空白、ASCII 转小写、去末尾中英文标点），提升精确与语义缓存命中率
func NormalizeQuestion(question string) string {
	norm := strings.ToLower(strings.TrimSpace(question))
	norm = strings.TrimRight(norm, "？?。!！，, ")
	return strings.TrimSpace(norm)
}

// BuildKey 将用户输入规范化为精确问答缓存 Key
func BuildKey(question string) string {
	norm := NormalizeQuestion(question)
	if len(norm) <= 512 {
		return "qa:" + norm
	}
	sum := sha256.Sum256([]byte(norm))
	return "qa:sha256:" + hex.EncodeToString(sum[:])
}

func decodeCachedQA(raw string) *CachedQA {
	qa := &CachedQA{}
	if strings.HasPrefix(strings.TrimSpace(raw), "{") {
		if err := json.Unmarshal([]byte(raw), qa); err == nil && qa.Answer != "" {
			return qa
		}
	}
	// 向下兼容旧版纯文本 qa: 缓存条目
	return &CachedQA{Answer: raw}
}

// GetExactQA 精确查询 HyperKV 问答缓存
func GetExactQA(ctx context.Context, question string) (*CachedQA, bool, error) {
	if pool == nil {
		return nil, false, nil
	}
	c := pool.Get()
	if c == nil {
		return nil, false, fmt.Errorf("hyperkv: failed to dial")
	}
	defer pool.Put(c)
	val, err := c.Get(ctx, BuildKey(question))
	if err == ErrNil {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if strings.TrimSpace(val) == "" {
		return nil, false, nil
	}
	return decodeCachedQA(val), true, nil
}

// GetVectorCount 返回当前 HyperKV 中已索引的语义向量条数（用于冷启动快速短路，避免空库做同步推理）
func GetVectorCount(ctx context.Context) int64 {
	if pool == nil {
		return -1
	}
	c := pool.Get()
	if c == nil {
		return -1
	}
	defer pool.Put(c)
	n, err := c.VSize(ctx)
	if err != nil {
		return -1
	}
	return n
}

// SemanticCandidate 表示 HyperKV 语义检索返回的单条候选问答
type SemanticCandidate struct {
	QA    *CachedQA
	Score float32
}

// SearchSemanticQACandidates 返回 Top-K 条高于阈值的语义候选，便于业务层做编程语言/意图防误命中校验
func SearchSemanticQACandidates(ctx context.Context, vec []float32, threshold float32, topK int) ([]SemanticCandidate, error) {
	if pool == nil || len(vec) == 0 {
		return nil, nil
	}
	if topK <= 0 {
		topK = 5
	}
	c := pool.Get()
	if c == nil {
		return nil, fmt.Errorf("hyperkv: failed to dial")
	}
	defer pool.Put(c)

	matches, err := c.VSearch(ctx, topK, threshold, vec)
	if err != nil || len(matches) == 0 {
		return nil, err
	}
	results := make([]SemanticCandidate, 0, len(matches))
	for _, m := range matches {
		raw, err := c.Get(ctx, m.Key)
		if err == ErrNil || err != nil || strings.TrimSpace(raw) == "" {
			continue
		}
		results = append(results, SemanticCandidate{
			QA:    decodeCachedQA(raw),
			Score: m.Score,
		})
	}
	return results, nil
}

// SearchSemanticQA 调用 HyperKV 原生 VSEARCH 余弦相似度检索近似语义缓存
func SearchSemanticQA(ctx context.Context, vec []float32, threshold float32) (*CachedQA, float32, bool, error) {
	cands, err := SearchSemanticQACandidates(ctx, vec, threshold, 1)
	if err != nil || len(cands) == 0 {
		return nil, 0, false, err
	}
	return cands[0].QA, cands[0].Score, true, nil
}

// SaveQAWithVector 将精确问答缓存与语义向量原子写入 HyperKV（持久化进 journal.aof）
func SaveQAWithVector(ctx context.Context, semKey string, qa *CachedQA, vec []float32) error {
	if pool == nil || qa == nil || strings.TrimSpace(qa.Answer) == "" {
		return nil
	}
	c := pool.Get()
	if c == nil {
		return fmt.Errorf("hyperkv: failed to dial")
	}
	defer pool.Put(c)

	bts, err := json.Marshal(qa)
	if err != nil {
		return err
	}
	payload := string(bts)
	if err := c.Set(ctx, BuildKey(qa.Question), payload); err != nil {
		return err
	}
	if len(vec) > 0 && semKey != "" {
		if err := c.Set(ctx, semKey, payload); err != nil {
			return err
		}
		if err := c.VSet(ctx, semKey, vec); err != nil {
			return err
		}
	}
	return nil
}

// SaveChatRecord 将完整对话记录写入 HyperKV（完全取代 MySQL chat_records 表）
func SaveChatRecord(ctx context.Context, rec *ChatRecord) (int64, error) {
	if pool == nil || rec == nil {
		return 0, nil
	}
	c := pool.Get()
	if c == nil {
		return 0, fmt.Errorf("hyperkv: failed to dial")
	}
	defer pool.Put(c)

	id, err := c.IncrBy(ctx, keyRecordSeq, 1)
	if err != nil {
		return 0, err
	}
	rec.ID = id
	bts, err := json.Marshal(rec)
	if err != nil {
		return id, err
	}
	if err := c.Set(ctx, fmt.Sprintf("rec:%d", id), string(bts)); err != nil {
		return id, err
	}
	_, _ = c.IncrBy(ctx, keyTotalRecords, 1)
	return id, nil
}

// RecordLLMUsage 记录一次公有大模型调用消耗的 Tokens
func RecordLLMUsage(ctx context.Context, totalTokens int) {
	if pool == nil {
		return
	}
	c := pool.Get()
	if c == nil {
		return
	}
	defer pool.Put(c)
	_, _ = c.IncrBy(ctx, keyLLMCalls, 1)
	if totalTokens > 0 {
		_, _ = c.IncrBy(ctx, keyTokensConsumed, int64(totalTokens))
	}
}

// RecordCacheHit 记录一次精确或语义缓存命中及节省的 Tokens
func RecordCacheHit(ctx context.Context, isSemantic bool, savedTokens int) {
	if pool == nil {
		return
	}
	c := pool.Get()
	if c == nil {
		return
	}
	defer pool.Put(c)
	if isSemantic {
		_, _ = c.IncrBy(ctx, keySemanticHits, 1)
	} else {
		_, _ = c.IncrBy(ctx, keyExactHits, 1)
	}
	if savedTokens > 0 {
		_, _ = c.IncrBy(ctx, keyTokensSaved, int64(savedTokens))
	}
}

func getInt64Key(ctx context.Context, c *Client, key string) int64 {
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

// GetStats 从 HyperKV 读取实时累计 Token 消耗、节省与缓存命中统计
func GetStats(ctx context.Context) (*StatsSnapshot, error) {
	snap := &StatsSnapshot{
		Product: "HyperAI",
		Engine:  "HyperKV",
	}
	if pool == nil {
		return snap, nil
	}
	c := pool.Get()
	if c == nil {
		return snap, fmt.Errorf("hyperkv: failed to dial")
	}
	defer pool.Put(c)

	snap.TokensConsumed = getInt64Key(ctx, c, keyTokensConsumed)
	snap.TokensSaved = getInt64Key(ctx, c, keyTokensSaved)
	snap.LLMCalls = getInt64Key(ctx, c, keyLLMCalls)
	snap.ExactHits = getInt64Key(ctx, c, keyExactHits)
	snap.SemanticHits = getInt64Key(ctx, c, keySemanticHits)
	snap.TotalRecords = getInt64Key(ctx, c, keyTotalRecords)
	if vs, err := c.VSize(ctx); err == nil {
		snap.VectorCount = vs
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
