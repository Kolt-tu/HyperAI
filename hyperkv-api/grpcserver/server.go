package grpcserver

import (
	"context"
	"hyperkv-api/cache"
	"hyperkv-api/llm"
	pb "hyperkv-api/proto"
)

// CacheBackend 定义 gRPC 服务依赖的缓存存储与编排能力（由 *cache.Store 实现）
type CacheBackend interface {
	LookupCache(ctx context.Context, query string, enableCache, enableSemantic bool, threshold float32) (*cache.LookupResult, error)
	SaveQAWithVector(ctx context.Context, qa *cache.CachedQA, vec []float32, enableSemantic bool) error
	GetTokens(ctx context.Context, role, content, name, model string) (int, error)
	GetContext(ctx context.Context, key string) (string, bool, error)
	SetContext(ctx context.Context, key, value string, ttlSeconds int) error
	SaveChatRecord(ctx context.Context, rec *cache.ChatRecord) (int64, error)
	RecordCacheHit(ctx context.Context, isSemantic bool, savedTokens int) error
	RecordLLMUsage(ctx context.Context, consumedTokens int) error
	GetStats(ctx context.Context) (*cache.StatsSnapshot, error)
}

// LLMBackend 定义 gRPC 服务依赖的公有大模型代理能力（由 *llm.Client 实现）
type LLMBackend interface {
	Chat(ctx context.Context, req *llm.ChatRequest) (*llm.ChatResponse, error)
	ChatStream(ctx context.Context, req *llm.ChatRequest, onChunk func(llm.StreamChunk) error) error
}

// Server 实现 pb.HyperKVServiceServer，面向 ai-chat-service 提供标准 gRPC + Server-Streaming 接口
type Server struct {
	pb.UnimplementedHyperKVServiceServer
	store CacheBackend
	llm   LLMBackend
}

func NewServer(store CacheBackend, llmClient LLMBackend) *Server {
	return &Server{store: store, llm: llmClient}
}

func (s *Server) LookupCache(ctx context.Context, req *pb.LookupCacheRequest) (*pb.LookupCacheResponse, error) {
	res, err := s.store.LookupCache(ctx, req.GetQuery(), req.GetEnableCache(), req.GetEnableSemantic(), req.GetSemanticThreshold())
	if err != nil {
		return nil, err
	}
	out := &pb.LookupCacheResponse{}
	if res == nil {
		return out, nil
	}
	out.Hit = res.Hit
	out.IsSemantic = res.IsSemantic
	out.Similarity = res.Similarity
	out.Vector = res.Vector
	if res.QA != nil {
		out.Qa = &pb.CachedQA{
			Question:         res.QA.Question,
			Answer:           res.QA.Answer,
			PromptTokens:     int32(res.QA.PromptTokens),
			CompletionTokens: int32(res.QA.CompletionTokens),
			TotalTokens:      int32(res.QA.TotalTokens),
			Model:            res.QA.Model,
			CreatedAt:        res.QA.CreatedAt,
		}
	}
	return out, nil
}

func (s *Server) SaveCache(ctx context.Context, req *pb.SaveCacheRequest) (*pb.OkResponse, error) {
	var qa *cache.CachedQA
	if src := req.GetQa(); src != nil {
		qa = &cache.CachedQA{
			Question:         src.GetQuestion(),
			Answer:           src.GetAnswer(),
			PromptTokens:     int(src.GetPromptTokens()),
			CompletionTokens: int(src.GetCompletionTokens()),
			TotalTokens:      int(src.GetTotalTokens()),
			Model:            src.GetModel(),
			CreatedAt:        src.GetCreatedAt(),
		}
	}
	if err := s.store.SaveQAWithVector(ctx, qa, req.GetVector(), req.GetEnableSemantic()); err != nil {
		return nil, err
	}
	return &pb.OkResponse{Ok: true}, nil
}

func (s *Server) GetTokens(ctx context.Context, req *pb.GetTokensRequest) (*pb.GetTokensResponse, error) {
	n, err := s.store.GetTokens(ctx, req.GetRole(), req.GetContent(), req.GetName(), req.GetModel())
	if err != nil {
		return nil, err
	}
	return &pb.GetTokensResponse{NumTokens: int32(n)}, nil
}

func (s *Server) GetContext(ctx context.Context, req *pb.GetContextRequest) (*pb.GetContextResponse, error) {
	val, found, err := s.store.GetContext(ctx, req.GetKey())
	if err != nil {
		return nil, err
	}
	return &pb.GetContextResponse{Found: found, Value: val}, nil
}

func (s *Server) SetContext(ctx context.Context, req *pb.SetContextRequest) (*pb.OkResponse, error) {
	if err := s.store.SetContext(ctx, req.GetKey(), req.GetValue(), int(req.GetTtlSeconds())); err != nil {
		return nil, err
	}
	return &pb.OkResponse{Ok: true}, nil
}

func (s *Server) SaveChatRecord(ctx context.Context, req *pb.ChatRecord) (*pb.SaveChatRecordResponse, error) {
	rec := &cache.ChatRecord{
		ID:              req.GetId(),
		UserMsg:         req.GetUserMsg(),
		UserMsgTokens:   int(req.GetUserMsgTokens()),
		UserMsgKeywords: req.GetUserMsgKeywords(),
		AIMsg:           req.GetAiMsg(),
		AIMsgTokens:     int(req.GetAiMsgTokens()),
		ReqTokens:       int(req.GetReqTokens()),
		Source:          req.GetSource(),
		Model:           req.GetModel(),
		CreatedAt:       req.GetCreatedAt(),
	}
	id, err := s.store.SaveChatRecord(ctx, rec)
	if err != nil {
		return nil, err
	}
	return &pb.SaveChatRecordResponse{Id: id}, nil
}

func (s *Server) RecordCacheHit(ctx context.Context, req *pb.RecordCacheHitRequest) (*pb.OkResponse, error) {
	if err := s.store.RecordCacheHit(ctx, req.GetIsSemantic(), int(req.GetSavedTokens())); err != nil {
		return nil, err
	}
	return &pb.OkResponse{Ok: true}, nil
}

func (s *Server) RecordLLMUsage(ctx context.Context, req *pb.RecordLLMUsageRequest) (*pb.OkResponse, error) {
	if err := s.store.RecordLLMUsage(ctx, int(req.GetConsumedTokens())); err != nil {
		return nil, err
	}
	return &pb.OkResponse{Ok: true}, nil
}

func (s *Server) GetStats(ctx context.Context, _ *pb.Empty) (*pb.StatsSnapshot, error) {
	snap, err := s.store.GetStats(ctx)
	if err != nil {
		return nil, err
	}
	if snap == nil {
		return &pb.StatsSnapshot{}, nil
	}
	return &pb.StatsSnapshot{
		Product:        snap.Product,
		Engine:         snap.Engine,
		TokensConsumed: snap.TokensConsumed,
		TokensSaved:    snap.TokensSaved,
		TokenSaveRate:  snap.TokenSaveRate,
		LlmCalls:       snap.LLMCalls,
		ExactHits:      snap.ExactHits,
		SemanticHits:   snap.SemanticHits,
		CacheHitRate:   snap.CacheHitRate,
		TotalRecords:   snap.TotalRecords,
		VectorCount:    snap.VectorCount,
	}, nil
}

func toLLMRequest(req *pb.LLMChatRequest) *llm.ChatRequest {
	msgs := make([]llm.Message, 0, len(req.GetMessages()))
	for _, m := range req.GetMessages() {
		msgs = append(msgs, llm.Message{
			Role:    m.GetRole(),
			Content: m.GetContent(),
			Name:    m.GetName(),
		})
	}
	return &llm.ChatRequest{
		Model:               req.GetModel(),
		Messages:            msgs,
		Temperature:         req.GetTemperature(),
		TopP:                req.GetTopP(),
		PresencePenalty:     req.GetPresencePenalty(),
		FrequencyPenalty:    req.GetFrequencyPenalty(),
		MaxTokens:           int(req.GetMaxTokens()),
		MaxCompletionTokens: int(req.GetMaxCompletionTokens()),
		ReasoningEffort:     req.GetReasoningEffort(),
	}
}

func toProtoUsage(u *llm.Usage) *pb.LLMUsage {
	if u == nil {
		return nil
	}
	return &pb.LLMUsage{
		PromptTokens:     int32(u.PromptTokens),
		CompletionTokens: int32(u.CompletionTokens),
		TotalTokens:      int32(u.TotalTokens),
	}
}

func (s *Server) ChatCompletion(ctx context.Context, req *pb.LLMChatRequest) (*pb.LLMChatResponse, error) {
	res, err := s.llm.Chat(ctx, toLLMRequest(req))
	if err != nil {
		return nil, err
	}
	return &pb.LLMChatResponse{
		Id:           res.ID,
		Model:        res.Model,
		Content:      res.Content,
		FinishReason: res.FinishReason,
		Usage:        toProtoUsage(&res.Usage),
	}, nil
}

func (s *Server) ChatCompletionStream(req *pb.LLMChatRequest, stream pb.HyperKVService_ChatCompletionStreamServer) error {
	return s.llm.ChatStream(stream.Context(), toLLMRequest(req), func(chunk llm.StreamChunk) error {
		return stream.Send(&pb.LLMStreamChunk{
			Id:           chunk.ID,
			Model:        chunk.Model,
			Delta:        chunk.Delta,
			Reasoning:    chunk.Reasoning,
			FinishReason: chunk.FinishReason,
			Usage:        toProtoUsage(chunk.Usage),
			Error:        chunk.Error,
		})
	})
}
