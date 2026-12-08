package server

import (
	chat_context "ai-chat-service/chat-server/chat-context"
	metrics_bus "ai-chat-service/chat-server/metrics-bus"
	"ai-chat-service/pkg/config"
	"ai-chat-service/pkg/db/kvstore"
	"ai-chat-service/pkg/log"
	"ai-chat-service/proto"
	"ai-chat-service/services/tokenizer"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/sashabaranov/go-openai"
	"google.golang.org/protobuf/encoding/protojson"
)

var protoUnmarshaler = protojson.UnmarshalOptions{DiscardUnknown: true}

type chatService struct {
	proto.UnimplementedChatServer
	config     *config.Config
	busMetrics *metrics_bus.BusMetrics
}

func NewChatService(cnf *config.Config, busMetrics *metrics_bus.BusMetrics) proto.ChatServer {
	return &chatService{
		config:     cnf,
		busMetrics: busMetrics,
	}
}

func estimateSavedTokens(qa *kvstore.CachedQA, question, model string) int {
	if qa != nil && qa.TotalTokens > 0 {
		return qa.TotalTokens
	}
	if qa == nil {
		return 0
	}
	qt, _ := tokenizer.GetTokens(&openai.ChatCompletionMessage{Role: openai.ChatMessageRoleUser, Content: question}, model)
	at, _ := tokenizer.GetTokens(&openai.ChatCompletionMessage{Role: openai.ChatMessageRoleAssistant, Content: qa.Answer}, model)
	total := qt + at
	if total <= 0 {
		total = len([]rune(question)) + len([]rune(qa.Answer))
	}
	return total
}

func formatCacheBadge(isSemantic bool, sim float32, latency time.Duration, savedNow int, snap *kvstore.StatsSnapshot) string {
	var header string
	if isSemantic {
		header = fmt.Sprintf("🧠 **来源：HyperKV 近似语义缓存命中（相似度 %.2f）**", sim)
	} else {
		header = "⚡ **来源：HyperKV 精确缓存命中**"
	}
	ms := latency.Milliseconds()
	if ms < 1 {
		ms = 1
	}
	if snap != nil {
		return fmt.Sprintf("\n\n---\n> %s ｜ 耗时 **%dms** ｜ 本次节省 **%d tokens**\n> 📊 累计消耗 **%d** tokens ｜ 累计节省 **%d** tokens（节省率 **%.1f%%**）",
			header, ms, savedNow, snap.TokensConsumed, snap.TokensSaved, snap.TokenSaveRate)
	}
	return fmt.Sprintf("\n\n---\n> %s ｜ 耗时 **%dms** ｜ 本次节省 **%d tokens**", header, ms, savedNow)
}

func formatLLMBadge(model string, ttft, total time.Duration, consumedNow int, snap *kvstore.StatsSnapshot) string {
	header := fmt.Sprintf("☁️ **来源：公有大模型生成（%s）**", model)
	if snap != nil {
		return fmt.Sprintf("\n\n---\n> %s ｜ 首字 **%.2fs** · 总耗时 **%.2fs** ｜ 本次消耗 **%d tokens**\n> 📊 累计消耗 **%d** tokens ｜ 累计节省 **%d** tokens（节省率 **%.1f%%**）",
			header, ttft.Seconds(), total.Seconds(), consumedNow, snap.TokensConsumed, snap.TokensSaved, snap.TokenSaveRate)
	}
	return fmt.Sprintf("\n\n---\n> %s ｜ 首字 **%.2fs** · 总耗时 **%.2fs** ｜ 本次消耗 **%d tokens**",
		header, ttft.Seconds(), total.Seconds(), consumedNow)
}

func (s *chatService) saveTurnContextAsync(in *proto.ChatCompletionRequest, resultID string, currMsg openai.ChatCompletionMessage, currTokens int, replyContent, model string, ttl int) {
	if strings.TrimSpace(replyContent) == "" {
		return
	}
	go func() {
		if currTokens == 0 {
			currTokens, _ = tokenizer.GetTokens(&currMsg, model)
		}
		replyMsg := openai.ChatCompletionMessage{
			Role:    openai.ChatMessageRoleAssistant,
			Content: replyContent,
		}
		replyTokens, err := tokenizer.GetTokens(&replyMsg, model)
		if err != nil {
			log.Error("计算回答 Token 失败: ", err)
		}

		cache := chat_context.NewKVStoreCache()
		defer cache.Close()

		reqID := in.Id
		if reqID == "" {
			reqID = uuid.New().String()
		}
		if err := cache.Set(reqID, &chat_context.ChatMessage{
			ID:      reqID,
			PID:     in.Pid,
			Message: currMsg,
			Tokens:  currTokens,
		}, ttl); err != nil {
			log.Error("写入用户上下文失败: ", err)
			return
		}
		if err := cache.Set(resultID, &chat_context.ChatMessage{
			ID:      resultID,
			PID:     reqID,
			Message: replyMsg,
			Tokens:  replyTokens,
		}, ttl); err != nil {
			log.Error("写入 AI 上下文失败: ", err)
		}
	}()
}

// persistQAAsync 异步将问答缓存、语义向量、关键词、全量对话记录全部落盘到自研 HyperKV
// 仅对单轮独立提问（allowCache=true）写入精确缓存与语义向量，避免多轮追问污染独立问答缓存
func (s *chatService) persistQAAsync(a *app, question, answer string, currTokens, reqTokens, replyTokens int, queryVec []float32, model, source string, allowCache bool) {
	if strings.TrimSpace(answer) == "" {
		return
	}
	go func() {
		ctx := context.Background()
		s.busMetrics.QuestionsTotalCounter.Inc()

		keywords := a.keywords(question)
		if len(keywords) > 0 {
			s.busMetrics.KeywordsQuestionsTotalCounter.Inc()
		}

		if source == "llm" && allowCache {
			// 若前面尚未生成向量，异步补生成并写入 HyperKV 原生向量索引
			vec := queryVec
			if len(vec) == 0 && s.config.KVStore.EnableSemantic {
				if v, err := tokenizer.GetEmbedding(question); err == nil {
					vec = v
				} else {
					log.Error("异步生成语义向量失败: ", err)
				}
			}
			totalTokens := reqTokens + replyTokens
			qa := &kvstore.CachedQA{
				Question:         question,
				Answer:           answer,
				PromptTokens:     reqTokens,
				CompletionTokens: replyTokens,
				TotalTokens:      totalTokens,
				Model:            model,
				CreatedAt:        time.Now().Unix(),
			}
			semKey := "sem:" + uuid.New().String()
			if err := kvstore.SaveQAWithVector(ctx, semKey, qa, vec); err != nil {
				log.Error("写入 HyperKV 缓存与向量失败: ", err)
			}
		}

		rec := &kvstore.ChatRecord{
			UserMsg:         question,
			UserMsgTokens:   currTokens,
			UserMsgKeywords: keywords,
			AIMsg:           answer,
			AIMsgTokens:     replyTokens,
			ReqTokens:       reqTokens,
			Source:          source,
			Model:           model,
			CreatedAt:       time.Now().Unix(),
		}
		if _, err := kvstore.SaveChatRecord(ctx, rec); err != nil {
			log.Error("写入 HyperKV 对话账本失败: ", err)
		}
	}()
}

// lookupCache 依次执行：L1 HyperKV 精确缓存 -> L2 本地 ONNX 向量生成 + HyperKV 原生余弦相似度检索
func (s *chatService) lookupCache(ctx context.Context, question string) (qa *kvstore.CachedQA, isSemantic bool, sim float32, vec []float32, hit bool) {
	if !s.config.KVStore.EnableCache {
		return nil, false, 0, nil, false
	}
	// L1: O(1) 精确命中
	if cached, ok, err := kvstore.GetExactQA(ctx, question); err != nil {
		log.Error("查询 HyperKV 精确缓存失败: ", err)
	} else if ok {
		return cached, false, 1.0, nil, true
	}

	// L2: 近似语义向量检索（本地 ONNX bge-small-zh-v1.5 + HyperKV 原生 VSEARCH）
	if s.config.KVStore.EnableSemantic {
		qvec, err := tokenizer.GetEmbedding(question)
		if err != nil {
			log.Error("生成查询向量失败: ", err)
			return nil, false, 0, nil, false
		}
		vec = qvec
		threshold := float32(s.config.KVStore.SemanticThreshold)
		if cached, score, ok, err := kvstore.SearchSemanticQA(ctx, qvec, threshold); err != nil {
			log.Error("HyperKV 向量语义检索失败: ", err)
		} else if ok {
			return cached, true, score, vec, true
		}
	}
	return nil, false, 0, vec, false
}

func (s *chatService) ChatCompletion(ctx context.Context, in *proto.ChatCompletionRequest) (*proto.ChatCompletionResponse, error) {
	startTime := time.Now()
	ctxCache := chat_context.NewKVStoreCache()
	defer ctxCache.Close()

	app := s.newApp(in, ctxCache)

	ok, tip, err := app.sensitive(in)
	if err != nil {
		s.busMetrics.ErrQuestionsTotalCounter.Inc()
		return nil, err
	}
	if !ok {
		s.busMetrics.SensitiveQuestionsTotalCounter.Inc()
		return app.buildChatCompletionResponse(tip), nil
	}

	var queryVec []float32
	if !in.EnableContext {
		if cached, isSem, sim, qvec, hit := s.lookupCache(ctx, in.Message); hit {
			saved := estimateSavedTokens(cached, in.Message, app.openaiConf.Model)
			kvstore.RecordCacheHit(ctx, isSem, saved)
			if isSem {
				s.busMetrics.SemanticCacheHitsTotalCounter.Inc()
			} else {
				s.busMetrics.KVStoreCacheHitsTotalCounter.Inc()
			}
			s.busMetrics.TokensSavedTotalCounter.Add(float64(saved))

			snap, _ := kvstore.GetStats(ctx)
			badge := formatCacheBadge(isSem, sim, time.Since(startTime), saved, snap)
			res := app.buildChatCompletionResponse(cached.Answer + badge)
			currMsg := openai.ChatCompletionMessage{Role: openai.ChatMessageRoleUser, Content: in.Message}
			s.saveTurnContextAsync(in, res.Id, currMsg, 0, cached.Answer, app.openaiConf.Model, app.openaiConf.ContextTTL)
			source := "exact_cache"
			if isSem {
				source = "semantic_cache"
			}
			s.persistQAAsync(app, in.Message, cached.Answer, 0, 0, cached.CompletionTokens, qvec, app.openaiConf.Model, source, false)
			return res, nil
		} else {
			queryVec = qvec
		}
	}

	req, reqTokens, currTokens, currMessage, err := app.buildChatCompletionRequest(in, false)
	if err != nil {
		s.busMetrics.ErrQuestionsTotalCounter.Inc()
		return nil, err
	}

	resp, err := app.getOpenaiClient().CreateChatCompletion(ctx, req)
	if err != nil {
		s.busMetrics.ErrQuestionsTotalCounter.Inc()
		log.Error("调用公有大模型失败: ", err)
		return nil, err
	}

	answer := ""
	if len(resp.Choices) > 0 {
		answer = resp.Choices[0].Message.Content
	}
	replyTokens := 0
	if strings.TrimSpace(answer) != "" {
		replyTokens, _ = tokenizer.GetTokens(&openai.ChatCompletionMessage{Role: openai.ChatMessageRoleAssistant, Content: answer}, app.openaiConf.Model)
	}
	consumed := reqTokens + replyTokens
	kvstore.RecordLLMUsage(ctx, consumed)
	s.busMetrics.TokensConsumedTotalCounter.Add(float64(consumed))
	snap, _ := kvstore.GetStats(ctx)
	totalDur := time.Since(startTime)
	badge := formatLLMBadge(app.openaiConf.Model, totalDur, totalDur, consumed, snap)

	res := &proto.ChatCompletionResponse{}
	rawBytes, err := json.Marshal(resp)
	if err != nil {
		return nil, err
	}
	if err = protoUnmarshaler.Unmarshal(rawBytes, res); err != nil {
		return nil, err
	}
	if len(res.Choices) > 0 && res.Choices[0].Message != nil {
		res.Choices[0].Message.Content += badge
	}

	if strings.TrimSpace(answer) != "" {
		resultID := resp.ID
		if resultID == "" {
			resultID = uuid.New().String()
		}
		s.saveTurnContextAsync(in, resultID, currMessage, currTokens, answer, app.openaiConf.Model, app.openaiConf.ContextTTL)
		s.persistQAAsync(app, in.Message, answer, currTokens, reqTokens, replyTokens, queryVec, app.openaiConf.Model, "llm", !in.EnableContext)
	}
	return res, nil
}

func (s *chatService) ChatCompletionStream(in *proto.ChatCompletionRequest, stream proto.Chat_ChatCompletionStreamServer) error {
	startTime := time.Now()
	ctx := context.Background()
	ctxCache := chat_context.NewKVStoreCache()
	defer ctxCache.Close()

	app := s.newApp(in, ctxCache)

	ok, tip, err := app.sensitive(in)
	if err != nil {
		s.busMetrics.ErrQuestionsTotalCounter.Inc()
		return err
	}
	if !ok {
		s.busMetrics.SensitiveQuestionsTotalCounter.Inc()
		id := uuid.New().String()
		for _, chunk := range app.buildChatCompletionStreamResponseList(id, tip) {
			if err := stream.Send(chunk); err != nil {
				return err
			}
		}
		return nil
	}

	var queryVec []float32
	if !in.EnableContext {
		if cached, isSem, sim, qvec, hit := s.lookupCache(ctx, in.Message); hit {
			saved := estimateSavedTokens(cached, in.Message, app.openaiConf.Model)
			kvstore.RecordCacheHit(ctx, isSem, saved)
			if isSem {
				s.busMetrics.SemanticCacheHitsTotalCounter.Inc()
			} else {
				s.busMetrics.KVStoreCacheHitsTotalCounter.Inc()
			}
			s.busMetrics.TokensSavedTotalCounter.Add(float64(saved))

			snap, _ := kvstore.GetStats(ctx)
			badge := formatCacheBadge(isSem, sim, time.Since(startTime), saved, snap)
			resultID := uuid.New().String()
			for _, chunk := range app.buildChatCompletionStreamResponseList(resultID, cached.Answer+badge) {
				if err := stream.Send(chunk); err != nil {
					return err
				}
			}
			currMsg := openai.ChatCompletionMessage{Role: openai.ChatMessageRoleUser, Content: in.Message}
			s.saveTurnContextAsync(in, resultID, currMsg, 0, cached.Answer, app.openaiConf.Model, app.openaiConf.ContextTTL)
			source := "exact_cache"
			if isSem {
				source = "semantic_cache"
			}
			s.persistQAAsync(app, in.Message, cached.Answer, 0, 0, cached.CompletionTokens, qvec, app.openaiConf.Model, source, false)
			return nil
		} else {
			queryVec = qvec
		}
	}

	req, reqTokens, currTokens, currMessage, err := app.buildChatCompletionRequest(in, true)
	if err != nil {
		s.busMetrics.ErrQuestionsTotalCounter.Inc()
		return err
	}

	chatStream, err := app.getOpenaiClient().CreateChatCompletionStream(ctx, req)
	if err != nil {
		s.busMetrics.ErrQuestionsTotalCounter.Inc()
		log.Error("创建公有大模型流失败: ", err)
		return err
	}
	defer chatStream.Close()

	var resultID string
	var contentBuilder strings.Builder
	var ttft time.Duration
	for {
		resp, err := chatStream.Recv()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			s.busMetrics.ErrQuestionsTotalCounter.Inc()
			log.Error("接收大模型流出错: ", err)
			return err
		}
		if resp.ID != "" {
			resultID = resp.ID
		}
		if len(resp.Choices) == 0 {
			continue
		}
		deltaText := resp.Choices[0].Delta.Content
		if deltaText == "" {
			// 跳过上游空增量/思考链占位块，减少无用网络刷新
			continue
		}
		if ttft == 0 {
			ttft = time.Since(startTime)
		}
		contentBuilder.WriteString(deltaText)

		if err = stream.Send(app.buildStreamChunk(resultID, deltaText, "")); err != nil {
			return err
		}
	}

	if resultID == "" {
		resultID = uuid.New().String()
	}
	completionContent := contentBuilder.String()
	totalDur := time.Since(startTime)
	if ttft == 0 {
		ttft = totalDur
	}

	if strings.TrimSpace(completionContent) == "" {
		_ = stream.Send(app.buildStreamChunk(resultID, "上游大模型本次未返回有效正文，请重试或换个问题。", "stop"))
		return nil
	}

	replyTokens, _ := tokenizer.GetTokens(&openai.ChatCompletionMessage{
		Role:    openai.ChatMessageRoleAssistant,
		Content: completionContent,
	}, app.openaiConf.Model)
	consumed := reqTokens + replyTokens
	kvstore.RecordLLMUsage(ctx, consumed)
	s.busMetrics.TokensConsumedTotalCounter.Add(float64(consumed))

	snap, _ := kvstore.GetStats(ctx)
	badge := formatLLMBadge(app.openaiConf.Model, ttft, totalDur, consumed, snap)
	if err = stream.Send(app.buildStreamChunk(resultID, badge, "stop")); err != nil {
		return err
	}

	s.saveTurnContextAsync(in, resultID, currMessage, currTokens, completionContent, app.openaiConf.Model, app.openaiConf.ContextTTL)
	s.persistQAAsync(app, in.Message, completionContent, currTokens, reqTokens, replyTokens, queryVec, app.openaiConf.Model, "llm", !in.EnableContext)
	return nil
}
