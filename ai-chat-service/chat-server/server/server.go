package server

import (
	chat_context "ai-chat-service/chat-server/chat-context"
	metrics_bus "ai-chat-service/chat-server/metrics-bus"
	"ai-chat-service/pkg/config"
	"ai-chat-service/pkg/db/kvstore"
	"ai-chat-service/pkg/log"
	"ai-chat-service/proto"
	"ai-chat-service/services/embedding"
	"ai-chat-service/services/tokenizer"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync/atomic"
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

func formatLLMBadge(thinkDur, ttft, total time.Duration, consumedNow int, snap *kvstore.StatsSnapshot) string {
	header := "☁️ **来源：公有大模型生成**"
	timing := fmt.Sprintf("首字 **%.2fs** · 总耗时 **%.2fs**", ttft.Seconds(), total.Seconds())
	if thinkDur >= 500*time.Millisecond {
		timing = fmt.Sprintf("思考 **%.1fs** · 首字 **%.2fs** · 总耗时 **%.2fs**", thinkDur.Seconds(), ttft.Seconds(), total.Seconds())
	}
	if snap != nil {
		return fmt.Sprintf("\n\n---\n> %s ｜ %s ｜ 本次消耗 **%d tokens**\n> 📊 累计消耗 **%d** tokens ｜ 累计节省 **%d** tokens（节省率 **%.1f%%**）",
			header, timing, consumedNow, snap.TokensConsumed, snap.TokensSaved, snap.TokenSaveRate)
	}
	return fmt.Sprintf("\n\n---\n> %s ｜ %s ｜ 本次消耗 **%d tokens**",
		header, timing, consumedNow)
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
// cacheQuery 在独立提问时等于 question，在可缓存的多轮追问时为“上一轮主题 -> 当前追问”
func (s *chatService) persistQAAsync(a *app, question, cacheQuery, answer string, currTokens, reqTokens, replyTokens int, queryVec []float32, model, source string, allowCache bool) {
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

		if source == "llm" && allowCache && strings.TrimSpace(cacheQuery) != "" {
			// 若前面尚未生成向量，异步补生成并写入 HyperKV 原生向量索引（统一小写规范化提升召回率）
			vec := queryVec
			if len(vec) == 0 && s.config.KVStore.EnableSemantic {
				if v, err := embedding.GetEmbedding(kvstore.NormalizeQuestion(cacheQuery)); err == nil {
					vec = v
				} else {
					log.Error("异步生成语义向量失败: ", err)
				}
			}
			totalTokens := reqTokens + replyTokens
			qa := &kvstore.CachedQA{
				Question:         cacheQuery,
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

// resolveCacheQuery 根据当前提问与多轮上下文决定是否允许走 HyperKV 缓存以及实际检索/落盘的查询指纹：
//   - 独立问题：直接使用原问题（allowCache=true）
//   - 语境化追问（如“把它改成C++版本”/“加上删除功能”）：从 HyperKV 上下文链回溯上一轮主题，拼装“主题 -> 追问”做精确/语义检索
//   - 强随机/纠错续写类追问（如“继续”/“换一个”/“报错了”）：跳过缓存（allowCache=false）
func (s *chatService) resolveCacheQuery(a *app, in *proto.ChatCompletionRequest) (cacheQuery string, allowCache bool) {
	if !in.EnableContext {
		return in.Message, true
	}
	if !isContextDependentFollowUp(in.Message) {
		return in.Message, true
	}
	if isNonCacheableFollowUp(in.Message) {
		return "", false
	}
	anchor := a.findTopicAnchor(in.Pid)
	if anchor == "" {
		return "", false
	}
	return buildContextualCacheQuery(anchor, in.Message), true
}

// lookupCache 依次执行：L1 HyperKV 精确缓存 -> L2 本地 ONNX 向量生成 + HyperKV 原生余弦相似度检索
func (s *chatService) lookupCache(ctx context.Context, cacheQuery string) (qa *kvstore.CachedQA, isSemantic bool, sim float32, vec []float32, hit bool) {
	if !s.config.KVStore.EnableCache || strings.TrimSpace(cacheQuery) == "" {
		return nil, false, 0, nil, false
	}
	// L1: O(1) 精确命中
	if cached, ok, err := kvstore.GetExactQA(ctx, cacheQuery); err != nil {
		log.Error("查询 HyperKV 精确缓存失败: ", err)
	} else if ok {
		return cached, false, 1.0, nil, true
	}

	// L2: 近似语义向量检索（本地 ONNX bge-small-zh-v1.5 + HyperKV 原生 VSEARCH）
	// 若 HyperKV 中尚无任何向量（例如刚 FLUSHALL 冷启动），短路跳过同步向量推理，交由回答后的异步落盘补齐
	if s.config.KVStore.EnableSemantic && kvstore.GetVectorCount(ctx) != 0 {
		qvec, err := embedding.GetEmbedding(kvstore.NormalizeQuestion(cacheQuery))
		if err != nil {
			log.Error("生成查询向量失败: ", err)
			return nil, false, 0, nil, false
		}
		vec = qvec
		threshold := float32(s.config.KVStore.SemanticThreshold)
		// 语境化追问提高门槛到至少 0.88，避免不同主题间（实测 ~0.76~0.80）串台，同时稳定命中同主题追问（实测 ~0.90~0.94）
		if isContextualCacheQuery(cacheQuery) && threshold < 0.88 {
			threshold = 0.88
		}
		cands, err := kvstore.SearchSemanticQACandidates(ctx, qvec, threshold, 5)
		if err != nil {
			log.Error("HyperKV 向量语义检索失败: ", err)
		} else {
			for _, cand := range cands {
				if !isSemanticCandidateCompatible(cacheQuery, cand.QA.Question) {
					continue
				}
				return cand.QA, true, cand.Score, vec, true
			}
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
	cacheQuery, allowCache := s.resolveCacheQuery(app, in)
	if allowCache {
		if cached, isSem, sim, qvec, hit := s.lookupCache(ctx, cacheQuery); hit {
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
			s.persistQAAsync(app, in.Message, cacheQuery, cached.Answer, 0, 0, cached.CompletionTokens, qvec, app.openaiConf.Model, source, false)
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
	badge := formatLLMBadge(0, totalDur, totalDur, consumed, snap)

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
		s.persistQAAsync(app, in.Message, cacheQuery, answer, currTokens, reqTokens, replyTokens, queryVec, app.openaiConf.Model, "llm", allowCache)
	}
	return res, nil
}

func (s *chatService) ChatCompletionStream(in *proto.ChatCompletionRequest, stream proto.Chat_ChatCompletionStreamServer) error {
	startTime := time.Now()
	// 跟随下游 gRPC 流上下文：浏览器点停止/断开时级联中止上游大模型请求，避免僵尸连接
	reqCtx, cancel := context.WithCancel(stream.Context())
	defer cancel()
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
	cacheQuery, allowCache := s.resolveCacheQuery(app, in)
	if allowCache {
		if cached, isSem, sim, qvec, hit := s.lookupCache(reqCtx, cacheQuery); hit {
			saved := estimateSavedTokens(cached, in.Message, app.openaiConf.Model)
			kvstore.RecordCacheHit(reqCtx, isSem, saved)
			if isSem {
				s.busMetrics.SemanticCacheHitsTotalCounter.Inc()
			} else {
				s.busMetrics.KVStoreCacheHitsTotalCounter.Inc()
			}
			s.busMetrics.TokensSavedTotalCounter.Add(float64(saved))

			snap, _ := kvstore.GetStats(reqCtx)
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
			s.persistQAAsync(app, in.Message, cacheQuery, cached.Answer, 0, 0, cached.CompletionTokens, qvec, app.openaiConf.Model, source, false)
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

	// 空闲看门狗：上游超过 idleTimeout 没有任何增量（既无思考也无正文）时快速失败，防止页面无限死等
	idleSec := app.openaiConf.StreamIdleTimeout
	if idleSec <= 0 {
		idleSec = 90
	}
	idleTimeout := time.Duration(idleSec) * time.Second
	var idleTimedOut atomic.Bool
	idleTimer := time.AfterFunc(idleTimeout, func() {
		idleTimedOut.Store(true)
		cancel()
	})
	defer idleTimer.Stop()

	chatStream, err := app.getOpenaiClient().CreateChatCompletionStream(reqCtx, req)
	if err != nil {
		s.busMetrics.ErrQuestionsTotalCounter.Inc()
		log.Error("创建公有大模型流失败: ", err)
		if idleTimedOut.Load() {
			return fmt.Errorf("上游大模型建连超时（>%ds 无响应），建议重试或切换更快模型", idleSec)
		}
		return err
	}
	defer chatStream.Close()

	var (
		resultID        string
		contentBuilder  strings.Builder
		ttft            time.Duration
		thinkStart      time.Time
		thinkDur        time.Duration
		usageTotal      int
		usageCompletion int
	)
	for {
		resp, err := chatStream.Recv()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			if idleTimedOut.Load() {
				s.busMetrics.ErrQuestionsTotalCounter.Inc()
				log.Error("上游大模型流式空闲超时")
				return fmt.Errorf("上游大模型响应超时（>%ds 无输出），建议重试或切换更快模型", idleSec)
			}
			if errors.Is(reqCtx.Err(), context.Canceled) {
				return nil
			}
			s.busMetrics.ErrQuestionsTotalCounter.Inc()
			log.Error("接收大模型流出错: ", err)
			return err
		}
		idleTimer.Reset(idleTimeout)

		if resp.ID != "" {
			resultID = resp.ID
		}
		if resp.Usage != nil && resp.Usage.TotalTokens > 0 {
			usageTotal = resp.Usage.TotalTokens
			usageCompletion = resp.Usage.CompletionTokens
		}
		if len(resp.Choices) == 0 {
			continue
		}
		delta := resp.Choices[0].Delta
		// 透传推理模型思考链，前端展示「深度思考中…」实时进度，避免黑屏干等
		if delta.ReasoningContent != "" {
			if thinkStart.IsZero() {
				thinkStart = time.Now()
			}
			if err = stream.Send(app.buildReasoningChunk(resultID, delta.ReasoningContent)); err != nil {
				return err
			}
		}
		deltaText := delta.Content
		if deltaText == "" {
			continue
		}
		if ttft == 0 {
			ttft = time.Since(startTime)
			if !thinkStart.IsZero() {
				thinkDur = time.Since(thinkStart)
			}
		}
		contentBuilder.WriteString(deltaText)

		if err = stream.Send(app.buildStreamChunk(resultID, deltaText, "")); err != nil {
			return err
		}
	}
	idleTimer.Stop()

	if resultID == "" {
		resultID = uuid.New().String()
	}
	completionContent := contentBuilder.String()
	totalDur := time.Since(startTime)
	if ttft == 0 {
		ttft = totalDur
	}

	if strings.TrimSpace(completionContent) == "" {
		msg := "上游大模型本次未返回有效正文，请重试或换个问题。"
		if !thinkStart.IsZero() {
			msg = fmt.Sprintf("云端大模型思考耗时 %.1fs 后提前中断未输出正文，请稍后重试。", totalDur.Seconds())
		}
		_ = stream.Send(app.buildStreamChunk(resultID, msg, "stop"))
		return nil
	}

	// 使用本地离线 tokenizer 计算真实问答 Token（仅 ~8-20ms），
	// 避免部分中转站通道在服务端注入数千 token 隐藏系统提示词导致 usage.PromptTokens 虚高失真
	replyTokens, err := tokenizer.GetTokens(&openai.ChatCompletionMessage{
		Role:    openai.ChatMessageRoleAssistant,
		Content: completionContent,
	}, app.openaiConf.Model)
	if err != nil || replyTokens <= 0 {
		if usageCompletion > 0 {
			replyTokens = usageCompletion
		} else {
			replyTokens = len([]rune(completionContent))
		}
	}
	consumed := reqTokens + replyTokens
	_ = usageTotal

	bgCtx, bgCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer bgCancel()
	kvstore.RecordLLMUsage(bgCtx, consumed)
	s.busMetrics.TokensConsumedTotalCounter.Add(float64(consumed))

	snap, _ := kvstore.GetStats(bgCtx)
	badge := formatLLMBadge(thinkDur, ttft, totalDur, consumed, snap)
	if err = stream.Send(app.buildStreamChunk(resultID, badge, "stop")); err != nil {
		return err
	}

	s.saveTurnContextAsync(in, resultID, currMessage, currTokens, completionContent, app.openaiConf.Model, app.openaiConf.ContextTTL)
	s.persistQAAsync(app, in.Message, cacheQuery, completionContent, currTokens, reqTokens, replyTokens, queryVec, app.openaiConf.Model, "llm", allowCache)
	return nil
}
