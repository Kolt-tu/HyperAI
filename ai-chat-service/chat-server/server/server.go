package server

import (
	chat_context "ai-chat-service/chat-server/chat-context"
	"ai-chat-service/pkg/config"
	"ai-chat-service/pkg/log"
	"ai-chat-service/proto"
	"ai-chat-service/services/tokenizer"
	"context"
	"encoding/json"
	"errors"
	"io"

	"github.com/google/uuid"
	"github.com/sashabaranov/go-openai"
	"google.golang.org/protobuf/encoding/protojson"
)

var protoUnmarshaler = protojson.UnmarshalOptions{DiscardUnknown: true}

type chatService struct {
	proto.UnimplementedChatServer
	config *config.Config
}

func NewChatService(cnf *config.Config) proto.ChatServer {
	return &chatService{config: cnf}
}

func (s *chatService) saveTurnContextAsync(in *proto.ChatCompletionRequest, resultID string, currMsg openai.ChatCompletionMessage, currTokens int, replyContent, model string, ttl int) {
	go func() {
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

func (s *chatService) ChatCompletion(ctx context.Context, in *proto.ChatCompletionRequest) (*proto.ChatCompletionResponse, error) {
	redisCache := chat_context.NewRedisCache()
	defer redisCache.Close()

	app := s.newApp(in, redisCache)

	ok, tip, err := app.sensitive(in)
	if err != nil {
		return nil, err
	}
	if !ok {
		return app.buildChatCompletionResponse(tip), nil
	}

	keywords := app.keywords(in)
	log.InfoF("提取关键词: %v", keywords)

	req, _, currTokens, currMessage, err := app.buildChatCompletionRequest(in, false)
	if err != nil {
		return nil, err
	}

	resp, err := app.getOpenaiClient().CreateChatCompletion(ctx, req)
	if err != nil {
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
		s.saveTurnContextAsync(in, resultID, currMessage, currTokens, resp.Choices[0].Message.Content, app.openaiConf.Model, app.openaiConf.ContextTTL)
	}
	return res, nil
}

func (s *chatService) ChatCompletionStream(in *proto.ChatCompletionRequest, stream proto.Chat_ChatCompletionStreamServer) error {
	redisCache := chat_context.NewRedisCache()
	defer redisCache.Close()

	app := s.newApp(in, redisCache)

	ok, tip, err := app.sensitive(in)
	if err != nil {
		return err
	}
	if !ok {
		id := uuid.New().String()
		for _, chunk := range app.buildChatCompletionStreamResponseList(id, tip) {
			if err := stream.Send(chunk); err != nil {
				return err
			}
		}
		return nil
	}

	keywords := app.keywords(in)
	log.InfoF("流式请求提取关键词: %v", keywords)

	req, reqTokens, currTokens, currMessage, err := app.buildChatCompletionRequest(in, true)
	if err != nil {
		return err
	}
	log.InfoF("上下文拼装完成: 消息条数=%d, 输入总Token=%d", len(req.Messages), reqTokens)

	chatStream, err := app.getOpenaiClient().CreateChatCompletionStream(context.Background(), req)
	if err != nil {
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
	return nil
}
