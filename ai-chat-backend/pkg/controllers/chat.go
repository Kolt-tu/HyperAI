package controllers

import (
	"ai-chat-backend/pkg/config"
	"ai-chat-backend/pkg/log"
	"ai-chat-backend/services"
	ai_chat_service "ai-chat-backend/services/ai-chat-service"
	chat_proto "ai-chat-backend/services/ai-chat-service/proto"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

type ChatMessageRequest struct {
	Prompt  string                    `json:"prompt"`
	Options ChatMessageRequestOptions `json:"options"`
}

type ChatMessageRequestOptions struct {
	Name            string `json:"name"`
	ParentMessageId string `json:"parentMessageId"`
}

type ChatMessage struct {
	ID              string      `json:"id"`
	Text            string      `json:"text"`
	Role            string      `json:"role"`
	Name            string      `json:"name"`
	Delta           string      `json:"delta"`
	Detail          interface{} `json:"detail"`
	ParentMessageId string      `json:"parentMessageId"`
}

type ChatController struct {
	config *config.Config
}

func NewChatController(cnf *config.Config) *ChatController {
	return &ChatController{config: cnf}
}

func (c *ChatController) ChatProcess(ctx *gin.Context) {
	var payload ChatMessageRequest
	if err := ctx.ShouldBindJSON(&payload); err != nil {
		log.Error("解析前端请求失败: ", err)
		ctx.JSON(200, gin.H{"status": "Fail", "message": err.Error(), "data": nil})
		return
	}

	messageID := uuid.New().String()
	result := ChatMessage{
		ID:              uuid.New().String(),
		Role:            "assistant",
		Text:            "",
		ParentMessageId: messageID,
	}

	pool := ai_chat_service.GetAiChatServiceClientPool()
	conn := pool.Get()
	defer pool.Put(conn)

	grpcCtx := services.AppendBearerTokenToContext(context.Background(), c.config.DependOn.AiChatService.AccessToken)
	in := &chat_proto.ChatCompletionRequest{
		Id:            messageID,
		Message:       payload.Prompt,
		Pid:           payload.Options.ParentMessageId,
		EnableContext: payload.Options.ParentMessageId != "",
		ChatParam: &chat_proto.ChatParam{
			Model:             c.config.Chat.Model,
			MaxTokens:         int32(c.config.Chat.MaxTokens),
			Temperature:       c.config.Chat.Temperature,
			TopP:              c.config.Chat.TopP,
			PresencePenalty:   c.config.Chat.PresencePenalty,
			FrequencyPenalty:  c.config.Chat.FrequencyPenalty,
			BotDesc:           c.config.Chat.BotDesc,
			ContextTTL:        int32(c.config.Chat.ContextTTL),
			ContextLen:        int32(c.config.Chat.ContextLen),
			MinResponseTokens: int32(c.config.Chat.MinResponseTokens),
		},
	}

	stream, err := chat_proto.NewChatClient(conn).ChatCompletionStream(grpcCtx, in)
	if err != nil {
		log.Error("调用 ai-chat-service 失败: ", err)
		ctx.JSON(200, gin.H{"status": "Fail", "message": fmt.Sprintf("%v", err), "data": nil})
		return
	}
	defer stream.CloseSend()

	firstChunk := true
	ctx.Header("Content-Type", "application/octet-stream")
	ctx.Header("Cache-Control", "no-cache")

	for {
		rsp, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			return
		}
		if err != nil {
			log.Error("接收下游流出错: ", err)
			ctx.JSON(200, gin.H{"status": "Fail", "message": fmt.Sprintf("Chat Stream Error: %v", err), "data": nil})
			return
		}

		if rsp.Id != "" {
			result.ID = rsp.Id
		}
		if len(rsp.Choices) > 0 && rsp.Choices[0].Delta != nil {
			content := rsp.Choices[0].Delta.Content
			if content == "" && rsp.Choices[0].FinishReason == "" {
				continue
			}
			result.Delta = content
			if content != "" {
				result.Text += content
			}
			result.Detail = rsp
		}

		bts, err := json.Marshal(result)
		if err != nil {
			log.Error("序列化流响应失败: ", err)
			return
		}
		if !firstChunk {
			_, _ = ctx.Writer.Write([]byte("\n"))
		} else {
			firstChunk = false
		}
		if _, err := ctx.Writer.Write(bts); err != nil {
			return
		}
		ctx.Writer.Flush()
	}
}
