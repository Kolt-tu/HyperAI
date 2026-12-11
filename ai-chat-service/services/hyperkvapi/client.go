package hyperkvapi

import (
	"ai-chat-service/pkg/config"
	pb "ai-chat-service/services/hyperkvapi/proto"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/sashabaranov/go-openai"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/health/grpc_health_v1"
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
	targetAddr string
	clientOnce sync.Once
	grpcConn   *grpc.ClientConn
	grpcClient pb.HyperKVServiceClient
	connErr    error
)

func resolveAddr(cnf *config.Config) string {
	addr := ""
	if cnf != nil {
		addr = strings.TrimSpace(cnf.DependOn.HyperKVAPI.Address)
	}
	addr = strings.TrimPrefix(addr, "http://")
	addr = strings.TrimPrefix(addr, "https://")
	addr = strings.TrimRight(addr, "/")
	if addr == "" {
		return "hyperkv-api:50056"
	}
	return addr
}

func getClient() (pb.HyperKVServiceClient, error) {
	clientOnce.Do(func() {
		if targetAddr == "" {
			targetAddr = resolveAddr(config.GetConfig())
		}
		grpcConn, connErr = grpc.NewClient(
			targetAddr,
			grpc.WithTransportCredentials(insecure.NewCredentials()),
		)
		if connErr == nil {
			grpcClient = pb.NewHyperKVServiceClient(grpcConn)
		}
	})
	if connErr != nil {
		return nil, connErr
	}
	return grpcClient, nil
}

// Init 初始化与 cache-system (hyperkv-api) 的 gRPC 长连接并等待其 Health 就绪
func Init(cnf *config.Config) {
	targetAddr = resolveAddr(cnf)
	if _, err := getClient(); err != nil {
		panic(fmt.Errorf("hyperkv-api grpc dial failed (%s): %w", targetAddr, err))
	}
	hc := grpc_health_v1.NewHealthClient(grpcConn)
	var lastErr error
	for i := 0; i < 30; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		rsp, err := hc.Check(ctx, &grpc_health_v1.HealthCheckRequest{})
		cancel()
		if err == nil && rsp.GetStatus() == grpc_health_v1.HealthCheckResponse_SERVING {
			return
		}
		if err != nil {
			lastErr = err
		} else {
			lastErr = fmt.Errorf("status %s", rsp.GetStatus())
		}
		time.Sleep(1 * time.Second)
	}
	panic(fmt.Errorf("hyperkv-api connect failed after retries (%s): %w", targetAddr, lastErr))
}

func unaryCtx(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	if ctx == nil {
		ctx = context.Background()
	}
	if _, hasDeadline := ctx.Deadline(); hasDeadline {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, d)
}

// LookupCache 请求 cache-system 在 HyperKV Slave 上执行精确 GET 与语义 VSEARCH
func LookupCache(ctx context.Context, query string, enableCache, enableSemantic bool, threshold float32) (*LookupResult, error) {
	c, err := getClient()
	if err != nil {
		return nil, err
	}
	cctx, cancel := unaryCtx(ctx, 10*time.Second)
	defer cancel()

	rsp, err := c.LookupCache(cctx, &pb.LookupCacheRequest{
		Query:             query,
		EnableCache:       enableCache,
		EnableSemantic:    enableSemantic,
		SemanticThreshold: threshold,
	})
	if err != nil {
		return nil, err
	}
	out := &LookupResult{
		Hit:        rsp.GetHit(),
		IsSemantic: rsp.GetIsSemantic(),
		Similarity: rsp.GetSimilarity(),
		Vector:     rsp.GetVector(),
	}
	if qa := rsp.GetQa(); qa != nil {
		out.QA = &CachedQA{
			Question:         qa.GetQuestion(),
			Answer:           qa.GetAnswer(),
			PromptTokens:     int(qa.GetPromptTokens()),
			CompletionTokens: int(qa.GetCompletionTokens()),
			TotalTokens:      int(qa.GetTotalTokens()),
			Model:            qa.GetModel(),
			CreatedAt:        qa.GetCreatedAt(),
		}
	}
	return out, nil
}

// SaveCache 请求 cache-system 生成缺失向量并写入 HyperKV Master（同步到 Slave）
func SaveCache(ctx context.Context, qa *CachedQA, vec []float32, enableSemantic bool) error {
	c, err := getClient()
	if err != nil {
		return err
	}
	cctx, cancel := unaryCtx(ctx, 10*time.Second)
	defer cancel()

	var pbQA *pb.CachedQA
	if qa != nil {
		pbQA = &pb.CachedQA{
			Question:         qa.Question,
			Answer:           qa.Answer,
			PromptTokens:     int32(qa.PromptTokens),
			CompletionTokens: int32(qa.CompletionTokens),
			TotalTokens:      int32(qa.TotalTokens),
			Model:            qa.Model,
			CreatedAt:        qa.CreatedAt,
		}
	}
	_, err = c.SaveCache(cctx, &pb.SaveCacheRequest{
		Qa:             pbQA,
		Vector:         vec,
		EnableSemantic: enableSemantic,
	})
	return err
}

// GetTokens 通过 cache-system 调用内部 tokenizer 服务计算 Token 数
func GetTokens(ctx context.Context, msg *openai.ChatCompletionMessage, model string) (int, error) {
	if msg == nil {
		return 0, nil
	}
	c, err := getClient()
	if err != nil {
		return 0, err
	}
	cctx, cancel := unaryCtx(ctx, 5*time.Second)
	defer cancel()

	rsp, err := c.GetTokens(cctx, &pb.GetTokensRequest{
		Role:    msg.Role,
		Content: msg.Content,
		Name:    msg.Name,
		Model:   model,
	})
	if err != nil {
		return 0, err
	}
	return int(rsp.GetNumTokens()), nil
}

func GetContext(ctx context.Context, key string) (string, bool, error) {
	c, err := getClient()
	if err != nil {
		return "", false, err
	}
	cctx, cancel := unaryCtx(ctx, 5*time.Second)
	defer cancel()

	rsp, err := c.GetContext(cctx, &pb.GetContextRequest{Key: key})
	if err != nil {
		return "", false, err
	}
	return rsp.GetValue(), rsp.GetFound(), nil
}

func SetContext(ctx context.Context, key, value string, ttlSeconds int) error {
	c, err := getClient()
	if err != nil {
		return err
	}
	cctx, cancel := unaryCtx(ctx, 5*time.Second)
	defer cancel()

	_, err = c.SetContext(cctx, &pb.SetContextRequest{
		Key:        key,
		Value:      value,
		TtlSeconds: int32(ttlSeconds),
	})
	return err
}

func SaveChatRecord(ctx context.Context, rec *ChatRecord) (int64, error) {
	if rec == nil {
		return 0, nil
	}
	c, err := getClient()
	if err != nil {
		return 0, err
	}
	cctx, cancel := unaryCtx(ctx, 5*time.Second)
	defer cancel()

	rsp, err := c.SaveChatRecord(cctx, &pb.ChatRecord{
		Id:              rec.ID,
		UserMsg:         rec.UserMsg,
		UserMsgTokens:   int32(rec.UserMsgTokens),
		UserMsgKeywords: rec.UserMsgKeywords,
		AiMsg:           rec.AIMsg,
		AiMsgTokens:     int32(rec.AIMsgTokens),
		ReqTokens:       int32(rec.ReqTokens),
		Source:          rec.Source,
		Model:           rec.Model,
		CreatedAt:       rec.CreatedAt,
	})
	if err != nil {
		return 0, err
	}
	return rsp.GetId(), nil
}

func RecordCacheHit(ctx context.Context, isSemantic bool, savedTokens int) error {
	c, err := getClient()
	if err != nil {
		return err
	}
	cctx, cancel := unaryCtx(ctx, 5*time.Second)
	defer cancel()

	_, err = c.RecordCacheHit(cctx, &pb.RecordCacheHitRequest{
		IsSemantic:  isSemantic,
		SavedTokens: int32(savedTokens),
	})
	return err
}

func RecordLLMUsage(ctx context.Context, consumedTokens int) error {
	c, err := getClient()
	if err != nil {
		return err
	}
	cctx, cancel := unaryCtx(ctx, 5*time.Second)
	defer cancel()

	_, err = c.RecordLLMUsage(cctx, &pb.RecordLLMUsageRequest{
		ConsumedTokens: int32(consumedTokens),
	})
	return err
}

func GetStats(ctx context.Context) (*StatsSnapshot, error) {
	c, err := getClient()
	if err != nil {
		return nil, err
	}
	cctx, cancel := unaryCtx(ctx, 5*time.Second)
	defer cancel()

	rsp, err := c.GetStats(cctx, &pb.Empty{})
	if err != nil {
		return nil, err
	}
	return &StatsSnapshot{
		Product:        rsp.GetProduct(),
		Engine:         rsp.GetEngine(),
		TokensConsumed: rsp.GetTokensConsumed(),
		TokensSaved:    rsp.GetTokensSaved(),
		TokenSaveRate:  rsp.GetTokenSaveRate(),
		LLMCalls:       rsp.GetLlmCalls(),
		ExactHits:      rsp.GetExactHits(),
		SemanticHits:   rsp.GetSemanticHits(),
		CacheHitRate:   rsp.GetCacheHitRate(),
		TotalRecords:   rsp.GetTotalRecords(),
		VectorCount:    rsp.GetVectorCount(),
	}, nil
}

func toProtoLLMRequest(reqBody *LLMChatRequest) *pb.LLMChatRequest {
	msgs := make([]*pb.LLMMessage, 0, len(reqBody.Messages))
	for _, m := range reqBody.Messages {
		msgs = append(msgs, &pb.LLMMessage{
			Role:    m.Role,
			Content: m.Content,
			Name:    m.Name,
		})
	}
	return &pb.LLMChatRequest{
		Model:               reqBody.Model,
		Messages:            msgs,
		Temperature:         reqBody.Temperature,
		TopP:                reqBody.TopP,
		PresencePenalty:     reqBody.PresencePenalty,
		FrequencyPenalty:    reqBody.FrequencyPenalty,
		MaxTokens:           int32(reqBody.MaxTokens),
		MaxCompletionTokens: int32(reqBody.MaxCompletionTokens),
		ReasoningEffort:     reqBody.ReasoningEffort,
	}
}

// ChatCompletion 通过 hyperkv-api (gRPC) 代理非流式调用公有大模型
func ChatCompletion(ctx context.Context, reqBody *LLMChatRequest) (*LLMChatResponse, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	c, err := getClient()
	if err != nil {
		return nil, err
	}
	rsp, err := c.ChatCompletion(ctx, toProtoLLMRequest(reqBody))
	if err != nil {
		return nil, err
	}
	out := &LLMChatResponse{
		ID:           rsp.GetId(),
		Model:        rsp.GetModel(),
		Content:      rsp.GetContent(),
		FinishReason: rsp.GetFinishReason(),
	}
	if u := rsp.GetUsage(); u != nil {
		out.Usage = LLMUsage{
			PromptTokens:     int(u.GetPromptTokens()),
			CompletionTokens: int(u.GetCompletionTokens()),
			TotalTokens:      int(u.GetTotalTokens()),
		}
	}
	return out, nil
}

// ChatCompletionStream 通过 hyperkv-api (gRPC Server-Streaming) 代理流式调用公有大模型
func ChatCompletionStream(ctx context.Context, reqBody *LLMChatRequest, onChunk func(LLMStreamChunk) error) error {
	if ctx == nil {
		ctx = context.Background()
	}
	c, err := getClient()
	if err != nil {
		return err
	}
	stream, err := c.ChatCompletionStream(ctx, toProtoLLMRequest(reqBody))
	if err != nil {
		return err
	}
	for {
		chunk, err := stream.Recv()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if chunk.GetError() != "" {
			return errors.New(chunk.GetError())
		}
		out := LLMStreamChunk{
			ID:           chunk.GetId(),
			Model:        chunk.GetModel(),
			Delta:        chunk.GetDelta(),
			Reasoning:    chunk.GetReasoning(),
			FinishReason: chunk.GetFinishReason(),
		}
		if u := chunk.GetUsage(); u != nil {
			out.Usage = &LLMUsage{
				PromptTokens:     int(u.GetPromptTokens()),
				CompletionTokens: int(u.GetCompletionTokens()),
				TotalTokens:      int(u.GetTotalTokens()),
			}
		}
		if err := onChunk(out); err != nil {
			return err
		}
	}
}
