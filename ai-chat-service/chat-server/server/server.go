package server

import (
	chat_context "ai-chat-service/chat-server/chat-context"
	"ai-chat-service/chat-server/data"
	metrics_bus "ai-chat-service/chat-server/metrics-bus"
	"ai-chat-service/pkg/config"
	"ai-chat-service/pkg/db/kvstore"
	"ai-chat-service/pkg/db/vector"
	"ai-chat-service/pkg/log"
	"ai-chat-service/proto"
	"ai-chat-service/services/tokenizer"
	"context"
	"encoding/json"
	"errors"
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
	config       *config.Config
	data         data.IChatRecordsData
	vectorClient *vector.ZillizClient
	busMetrics   *metrics_bus.BusMetrics
}

func NewChatService(cnf *config.Config, recordsData data.IChatRecordsData, vClient *vector.ZillizClient, busMetrics *metrics_bus.BusMetrics) proto.ChatServer {
	return &chatService{
		config:       cnf,
		data:         recordsData,
		vectorClient: vClient,
		busMetrics:   busMetrics,
	}
}

func (s *chatService) saveTurnContextAsync(in *proto.ChatCompletionRequest, resultID string, currMsg openai.ChatCompletionMessage, currTokens int, replyContent, model string, ttl int) {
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

		cache := chat_context.NewRedisCache()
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

func (s *chatService) persistQAAsync(question, answer string, currTokens, reqTokens int, keywords []string, model string) {
	go func() {
		s.busMetrics.QuestionsTotalCounter.Inc()

		if err := kvstore.SaveQA(context.Background(), question, answer); err != nil {
			log.Error("写入 kvstore 失败: ", err)
		}

		replyTokens, _ := tokenizer.GetTokens(&openai.ChatCompletionMessage{
			Role:    openai.ChatMessageRoleAssistant,
			Content: answer,
		}, model)

		record := &data.ChatRecord{
			UserMsg:         question,
			UserMsgTokens:   currTokens,
			UserMsgKeywords: keywords,
			AIMsg:           answer,
			AIMsgTokens:     replyTokens,
			ReqTokens:       reqTokens,
			CreateAt:        time.Now().Unix(),
		}
		if s.data != nil {
			if err := s.data.Add(record); err != nil {
				log.Error("写入 MySQL 失败: ", err)
				return
			}
		}

		if s.vectorClient != nil && record.ID > 0 {
			err := s.vectorClient.Upsert(context.Background(), []vector.VectorDoc{
				{
					ID:       record.ID,
					UserMsg:  question,
					Keywords: strings.Join(keywords, ","),
				},
			})
			if err != nil {
				log.Error("写入 Zilliz 云向量库失败: ", err)
			}
		}
	}()
}

func (s *chatService) ChatCompletion(ctx context.Context, in *proto.ChatCompletionRequest) (*proto.ChatCompletionResponse, error) {
	redisCache := chat_context.NewRedisCache()
	defer redisCache.Close()

	app := s.newApp(in, redisCache)

	ok, tip, err := app.sensitive(in)
	if err != nil {
		s.busMetrics.ErrQuestionsTotalCounter.Inc()
		return nil, err
	}
	if !ok {
		s.busMetrics.SensitiveQuestionsTotalCounter.Inc()
		return app.buildChatCompletionResponse(tip), nil
	}

	if s.config.KVStore.EnableCache && !in.EnableContext {
		if cached, hit, err := kvstore.GetAnswer(ctx, in.Message); err != nil {
			log.Error("查询 kvstore 失败: ", err)
		} else if hit {
			s.busMetrics.KVStoreCacheHitsTotalCounter.Inc()
			res := app.buildChatCompletionResponse(cached)
			currMsg := openai.ChatCompletionMessage{Role: openai.ChatMessageRoleUser, Content: in.Message}
			s.saveTurnContextAsync(in, res.Id, currMsg, 0, cached, app.openaiConf.Model, app.openaiConf.ContextTTL)
			return res, nil
		}
	}

	keywords := app.keywords(in)
	if len(keywords) > 0 {
		s.busMetrics.KeywordsQuestionsTotalCounter.Inc()
	}

	req, reqTokens, currTokens, currMessage, err := app.buildChatCompletionRequest(in, false)
	if err != nil {
		s.busMetrics.ErrQuestionsTotalCounter.Inc()
		return nil, err
	}

	resp, err := app.getOpenaiClient().CreateChatCompletion(ctx, req)
	if err != nil {
		s.busMetrics.ErrQuestionsTotalCounter.Inc()
		log.Error("调用大模型失败: ", err)
		return nil, err
	}

	res := &proto.ChatCompletionResponse{}
	rawBytes, err := json.Marshal(resp)
	if err != nil {
		return nil, err
	}
	if err = protoUnmarshaler.Unmarshal(rawBytes, res); err != nil {
		return nil, err
	}

	if len(resp.Choices) > 0 {
		resultID := resp.ID
		if resultID == "" {
			resultID = uuid.New().String()
		}
		answer := resp.Choices[0].Message.Content
		s.saveTurnContextAsync(in, resultID, currMessage, currTokens, answer, app.openaiConf.Model, app.openaiConf.ContextTTL)
		s.persistQAAsync(in.Message, answer, currTokens, reqTokens, keywords, app.openaiConf.Model)
	}
	return res, nil
}

func (s *chatService) ChatCompletionStream(in *proto.ChatCompletionRequest, stream proto.Chat_ChatCompletionStreamServer) error {
	redisCache := chat_context.NewRedisCache()
	defer redisCache.Close()

	app := s.newApp(in, redisCache)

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

	if s.config.KVStore.EnableCache && !in.EnableContext {
		if cached, hit, err := kvstore.GetAnswer(context.Background(), in.Message); err != nil {
			log.Error("查询 kvstore 失败: ", err)
		} else if hit {
			s.busMetrics.KVStoreCacheHitsTotalCounter.Inc()
			resultID := uuid.New().String()
			for _, chunk := range app.buildChatCompletionStreamResponseList(resultID, cached) {
				if err := stream.Send(chunk); err != nil {
					return err
				}
			}
			currMsg := openai.ChatCompletionMessage{Role: openai.ChatMessageRoleUser, Content: in.Message}
			s.saveTurnContextAsync(in, resultID, currMsg, 0, cached, app.openaiConf.Model, app.openaiConf.ContextTTL)
			return nil
		}
	}

	keywords := app.keywords(in)
	if len(keywords) > 0 {
		s.busMetrics.KeywordsQuestionsTotalCounter.Inc()
	}

	req, reqTokens, currTokens, currMessage, err := app.buildChatCompletionRequest(in, true)
	if err != nil {
		s.busMetrics.ErrQuestionsTotalCounter.Inc()
		return err
	}

	chatStream, err := app.getOpenaiClient().CreateChatCompletionStream(context.Background(), req)
	if err != nil {
		s.busMetrics.ErrQuestionsTotalCounter.Inc()
		log.Error("创建大模型流失败: ", err)
		return err
	}
	defer chatStream.Close()

	var resultID string
	var completionContent string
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
		completionContent += resp.Choices[0].Delta.Content

		res := &proto.ChatCompletionStreamResponse{}
		rawBytes, err := json.Marshal(resp)
		if err != nil {
			return err
		}
		if err = protoUnmarshaler.Unmarshal(rawBytes, res); err != nil {
			log.Error("protojson 解析流块失败: ", err)
			return err
		}
		if err = stream.Send(res); err != nil {
			return err
		}
	}

	if resultID == "" {
		resultID = uuid.New().String()
	}

	s.saveTurnContextAsync(in, resultID, currMessage, currTokens, completionContent, app.openaiConf.Model, app.openaiConf.ContextTTL)
	s.persistQAAsync(in.Message, completionContent, currTokens, reqTokens, keywords, app.openaiConf.Model)
	return nil
}
