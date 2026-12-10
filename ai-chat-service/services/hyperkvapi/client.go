package hyperkvapi

import (
	"ai-chat-service/pkg/config"
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/sashabaranov/go-openai"
)

// CachedQA 对应 cache-system 返回的结构化问答缓存条目
type CachedQA struct {
	Question         string `json:"q"`
	Answer           string `json:"a"`
	PromptTokens     int    `json:"pt"`
	CompletionTokens int    `json:"ct"`
	TotalTokens      int    `json:"tt"`
	Model            string `json:"m"`
	CreatedAt        int64  `json:"ts"`
}

// ChatRecord 全量对话账本记录（由 hyperkv-api 写入 HyperKV Master 并同步到 Slave）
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

// StatsSnapshot 实时统计快照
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

// LookupResult 统一缓存查询结果
type LookupResult struct {
	Hit        bool      `json:"hit"`
	IsSemantic bool      `json:"is_semantic"`
	Similarity float32   `json:"similarity"`
	ReadNode   string    `json:"read_node"`
	Vector     []float32 `json:"vector,omitempty"`
	QA         *CachedQA `json:"qa,omitempty"`
}

// LLMMessage 为通过 hyperkv-api 转发给公有大模型的消息格式
type LLMMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
	Name    string `json:"name,omitempty"`
}

// LLMChatRequest 为通过 hyperkv-api 代理调用公有大模型的统一请求体
type LLMChatRequest struct {
	Model               string       `json:"model"`
	Messages            []LLMMessage `json:"messages"`
	Temperature         float32      `json:"temperature"`
	TopP                float32      `json:"top_p"`
	PresencePenalty     float32      `json:"presence_penalty"`
	FrequencyPenalty    float32      `json:"frequency_penalty"`
	MaxTokens           int          `json:"max_tokens,omitempty"`
	MaxCompletionTokens int          `json:"max_completion_tokens,omitempty"`
	ReasoningEffort     string       `json:"reasoning_effort,omitempty"`
}

type LLMUsage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

type LLMChatResponse struct {
	ID           string   `json:"id"`
	Model        string   `json:"model"`
	Content      string   `json:"content"`
	FinishReason string   `json:"finish_reason"`
	Usage        LLMUsage `json:"usage"`
}

type LLMStreamChunk struct {
	ID           string    `json:"id,omitempty"`
	Model        string    `json:"model,omitempty"`
	Delta        string    `json:"delta,omitempty"`
	Reasoning    string    `json:"reasoning,omitempty"`
	FinishReason string    `json:"finish_reason,omitempty"`
	Usage        *LLMUsage `json:"usage,omitempty"`
	Error        string    `json:"error,omitempty"`
}

var (
	baseAddr   string
	httpClient = &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{
			MaxIdleConns:        100,
			MaxIdleConnsPerHost: 30,
			IdleConnTimeout:     90 * time.Second,
		},
	}
	// streamHTTPClient 不设全局 Client.Timeout，由请求级 ctx 与空闲超时看门狗精确控制长流生命周期
	streamHTTPClient = &http.Client{
		Transport: &http.Transport{
			MaxIdleConns:        100,
			MaxIdleConnsPerHost: 30,
			IdleConnTimeout:     90 * time.Second,
		},
	}
)

func resolveAddr(cnf *config.Config) string {
	if cnf != nil && strings.TrimSpace(cnf.DependOn.HyperKVAPI.Address) != "" {
		return strings.TrimRight(cnf.DependOn.HyperKVAPI.Address, "/")
	}
	return "http://hyperkv-api:8090"
}

// Init 初始化与 cache-system (hyperkv-api) 的 HTTP 长连接并等待其健康就绪
func Init(cnf *config.Config) {
	baseAddr = resolveAddr(cnf)
	var lastErr error
	for i := 0; i < 20; i++ {
		req, _ := http.NewRequest(http.MethodGet, baseAddr+"/health", nil)
		resp, err := httpClient.Do(req)
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return
			}
			lastErr = fmt.Errorf("status %d", resp.StatusCode)
		} else {
			lastErr = err
		}
		time.Sleep(1 * time.Second)
	}
	panic(fmt.Errorf("hyperkv-api connect failed after retries (%s): %w", baseAddr, lastErr))
}

func endpoint(path string) string {
	if baseAddr == "" {
		return resolveAddr(config.GetConfig()) + path
	}
	return baseAddr + path
}

func doJSON(ctx context.Context, method, path string, in, out any) error {
	var bodyReader *bytes.Reader
	if in != nil {
		bts, err := json.Marshal(in)
		if err != nil {
			return err
		}
		bodyReader = bytes.NewReader(bts)
	} else {
		bodyReader = bytes.NewReader(nil)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint(path), bodyReader)
	if err != nil {
		return err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rsp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer rsp.Body.Close()
	if rsp.StatusCode < 200 || rsp.StatusCode >= 300 {
		var errBody struct {
			Error string `json:"error"`
		}
		_ = json.NewDecoder(rsp.Body).Decode(&errBody)
		if errBody.Error != "" {
			return fmt.Errorf("hyperkv-api %s: %s", path, errBody.Error)
		}
		return fmt.Errorf("hyperkv-api %s: http %d", path, rsp.StatusCode)
	}
	if out != nil {
		return json.NewDecoder(rsp.Body).Decode(out)
	}
	return nil
}

// LookupCache 请求 cache-system 在 HyperKV Slave 上执行精确 GET 与语义 VSEARCH
func LookupCache(ctx context.Context, query string, enableCache, enableSemantic bool, threshold float32) (*LookupResult, error) {
	req := struct {
		Query             string  `json:"query"`
		EnableCache       bool    `json:"enable_cache"`
		EnableSemantic    bool    `json:"enable_semantic"`
		SemanticThreshold float32 `json:"semantic_threshold"`
	}{
		Query:             query,
		EnableCache:       enableCache,
		EnableSemantic:    enableSemantic,
		SemanticThreshold: threshold,
	}
	out := &LookupResult{}
	if err := doJSON(ctx, http.MethodPost, "/v1/cache/lookup", req, out); err != nil {
		return nil, err
	}
	return out, nil
}

// SaveCache 请求 cache-system 生成缺失向量并写入 HyperKV Master（同步到 Slave）
func SaveCache(ctx context.Context, semKey string, qa *CachedQA, vec []float32, enableSemantic bool) error {
	req := struct {
		SemKey         string    `json:"sem_key"`
		QA             *CachedQA `json:"qa"`
		Vector         []float32 `json:"vector,omitempty"`
		EnableSemantic bool      `json:"enable_semantic"`
	}{
		SemKey:         semKey,
		QA:             qa,
		Vector:         vec,
		EnableSemantic: enableSemantic,
	}
	return doJSON(ctx, http.MethodPost, "/v1/cache/save", req, nil)
}

// GetTokens 通过 cache-system 调用内部 tokenizer 服务计算 Token 数
func GetTokens(msg *openai.ChatCompletionMessage, model string) (int, error) {
	if msg == nil {
		return 0, nil
	}
	req := struct {
		Role    string `json:"role"`
		Content string `json:"content"`
		Name    string `json:"name,omitempty"`
		Model   string `json:"model"`
	}{
		Role:    msg.Role,
		Content: msg.Content,
		Name:    msg.Name,
		Model:   model,
	}
	var out struct {
		NumTokens int `json:"num_tokens"`
	}
	if err := doJSON(context.Background(), http.MethodPost, "/v1/tokens", req, &out); err != nil {
		return 0, err
	}
	return out.NumTokens, nil
}

func GetContext(ctx context.Context, key string) (string, bool, error) {
	var out struct {
		Found bool   `json:"found"`
		Value string `json:"value"`
	}
	err := doJSON(ctx, http.MethodGet, "/v1/context?key="+url.QueryEscape(key), nil, &out)
	if err != nil {
		return "", false, err
	}
	return out.Value, out.Found, nil
}

func SetContext(ctx context.Context, key, value string, ttlSeconds int) error {
	req := struct {
		Key        string `json:"key"`
		Value      string `json:"value"`
		TTLSeconds int    `json:"ttl_seconds"`
	}{
		Key:        key,
		Value:      value,
		TTLSeconds: ttlSeconds,
	}
	return doJSON(ctx, http.MethodPost, "/v1/context", req, nil)
}

func SaveChatRecord(ctx context.Context, rec *ChatRecord) (int64, error) {
	var out struct {
		ID int64 `json:"id"`
	}
	if err := doJSON(ctx, http.MethodPost, "/v1/records", rec, &out); err != nil {
		return 0, err
	}
	return out.ID, nil
}

func RecordCacheHit(ctx context.Context, isSemantic bool, savedTokens int) error {
	req := struct {
		IsSemantic  bool `json:"is_semantic"`
		SavedTokens int  `json:"saved_tokens"`
	}{
		IsSemantic:  isSemantic,
		SavedTokens: savedTokens,
	}
	return doJSON(ctx, http.MethodPost, "/v1/stats/hit", req, nil)
}

func RecordLLMUsage(ctx context.Context, consumedTokens int) error {
	req := struct {
		ConsumedTokens int `json:"consumed_tokens"`
	}{
		ConsumedTokens: consumedTokens,
	}
	return doJSON(ctx, http.MethodPost, "/v1/stats/llm", req, nil)
}

func GetStats(ctx context.Context) (*StatsSnapshot, error) {
	out := &StatsSnapshot{}
	if err := doJSON(ctx, http.MethodGet, "/v1/stats", nil, out); err != nil {
		return nil, err
	}
	return out, nil
}

// ChatCompletion 通过 hyperkv-api 代理非流式调用公有大模型
func ChatCompletion(ctx context.Context, reqBody *LLMChatRequest) (*LLMChatResponse, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	bts, err := json.Marshal(reqBody)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint("/v1/llm/chat"), bytes.NewReader(bts))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	rsp, err := streamHTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer rsp.Body.Close()
	if rsp.StatusCode < 200 || rsp.StatusCode >= 300 {
		var errBody struct {
			Error string `json:"error"`
		}
		_ = json.NewDecoder(rsp.Body).Decode(&errBody)
		if errBody.Error != "" {
			return nil, fmt.Errorf("hyperkv-api /v1/llm/chat: %s", errBody.Error)
		}
		return nil, fmt.Errorf("hyperkv-api /v1/llm/chat: http %d", rsp.StatusCode)
	}
	out := &LLMChatResponse{}
	if err := json.NewDecoder(rsp.Body).Decode(out); err != nil {
		return nil, err
	}
	return out, nil
}

// ChatCompletionStream 通过 hyperkv-api 代理流式调用公有大模型，消费 NDJSON 分片
func ChatCompletionStream(ctx context.Context, reqBody *LLMChatRequest, onChunk func(LLMStreamChunk) error) error {
	if ctx == nil {
		ctx = context.Background()
	}
	bts, err := json.Marshal(reqBody)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint("/v1/llm/chat/stream"), bytes.NewReader(bts))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	rsp, err := streamHTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer rsp.Body.Close()
	if rsp.StatusCode < 200 || rsp.StatusCode >= 300 {
		var errBody struct {
			Error string `json:"error"`
		}
		_ = json.NewDecoder(rsp.Body).Decode(&errBody)
		if errBody.Error != "" {
			return fmt.Errorf("hyperkv-api /v1/llm/chat/stream: %s", errBody.Error)
		}
		return fmt.Errorf("hyperkv-api /v1/llm/chat/stream: http %d", rsp.StatusCode)
	}

	sc := bufio.NewScanner(rsp.Body)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var chunk LLMStreamChunk
		if err := json.Unmarshal([]byte(line), &chunk); err != nil {
			return fmt.Errorf("decode llm stream chunk: %w", err)
		}
		if chunk.Error != "" {
			return errors.New(chunk.Error)
		}
		if err := onChunk(chunk); err != nil {
			return err
		}
	}
	return sc.Err()
}
