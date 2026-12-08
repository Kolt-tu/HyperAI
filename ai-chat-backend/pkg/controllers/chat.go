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
	"strings"
	"time"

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

// streamDetail 仅保留前端需要的 choices[0].finish_reason，避免每帧重复序列化整个 proto 响应
type streamDetail struct {
	Choices []streamDetailChoice `json:"choices"`
}

type streamDetailChoice struct {
	FinishReason string `json:"finish_reason"`
}

type ChatController struct {
	config *config.Config
}

func NewChatController(cnf *config.Config) *ChatController {
	return &ChatController{config: cnf}
}

// flushInterval 自适应刷新节奏：
// 前端每收到一帧都会用「全量 text」重新渲染 Markdown + 代码高亮并写入 localStorage，
// 帧数 × 文本长度 是 O(n²) 开销。长代码（如红黑树）若逐 token 推送会产生数千帧直接卡死浏览器，
// 因此文本越长，合帧间隔越大，保证整体渲染量近似线性。
func flushInterval(textLen int, inThinking bool) time.Duration {
	if inThinking {
		return 300 * time.Millisecond
	}
	switch {
	case textLen < 2000:
		return 80 * time.Millisecond
	case textLen < 8000:
		return 150 * time.Millisecond
	case textLen < 20000:
		return 250 * time.Millisecond
	default:
		return 400 * time.Millisecond
	}
}

// thinkingPreview 推理阶段的占位提示：让用户看到模型正在思考，而不是空白等待
func thinkingPreview(reasoning string, elapsed time.Duration) string {
	runes := []rune(reasoning)
	tail := ""
	if len(runes) > 0 {
		start := len(runes) - 80
		if start < 0 {
			start = 0
		}
		tail = strings.Join(strings.Fields(string(runes[start:])), " ")
	}
	text := fmt.Sprintf("> 💭 **深度思考中…** 已思考 %d 字 · %.0fs", len(runes), elapsed.Seconds())
	if tail != "" {
		text += "\n>\n> …" + tail
	}
	return text
}

type streamEvent struct {
	rsp *chat_proto.ChatCompletionStreamResponse
	err error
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

	// 浏览器断开（关闭页面/点停止）时级联取消 gRPC 流，及时释放上游大模型连接
	baseCtx, cancel := context.WithCancel(ctx.Request.Context())
	defer cancel()
	grpcCtx := services.AppendBearerTokenToContext(baseCtx, c.config.DependOn.AiChatService.AccessToken)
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

	ctx.Header("Content-Type", "application/octet-stream")
	ctx.Header("Cache-Control", "no-cache")
	ctx.Header("X-Accel-Buffering", "no")

	events := make(chan streamEvent, 256)
	go func() {
		defer close(events)
		for {
			rsp, err := stream.Recv()
			select {
			case events <- streamEvent{rsp: rsp, err: err}:
			case <-baseCtx.Done():
				return
			}
			if err != nil {
				return
			}
		}
	}()

	var (
		content      strings.Builder
		reasoning    strings.Builder
		finishReason string
		firstFrame   = true
		dirty        bool
		lastFlush    time.Time
		start        = time.Now()
	)

	writeFrame := func(text string) bool {
		result.Text = text
		result.Detail = streamDetail{Choices: []streamDetailChoice{{FinishReason: finishReason}}}
		bts, err := json.Marshal(result)
		if err != nil {
			log.Error("序列化流响应失败: ", err)
			return false
		}
		if !firstFrame {
			if _, err := ctx.Writer.Write([]byte("\n")); err != nil {
				return false
			}
		}
		firstFrame = false
		if _, err := ctx.Writer.Write(bts); err != nil {
			return false
		}
		ctx.Writer.Flush()
		lastFlush = time.Now()
		dirty = false
		return true
	}

	currentText := func() string {
		if content.Len() > 0 {
			return content.String()
		}
		if reasoning.Len() > 0 {
			return thinkingPreview(reasoning.String(), time.Since(start))
		}
		return ""
	}

	ticker := time.NewTicker(80 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-baseCtx.Done():
			return
		case <-ticker.C:
			if dirty && time.Since(lastFlush) >= flushInterval(content.Len(), content.Len() == 0 && reasoning.Len() > 0) {
				if !writeFrame(currentText()) {
					return
				}
			}
		case ev, ok := <-events:
			if !ok {
				return
			}
			if errors.Is(ev.err, io.EOF) {
				if dirty || firstFrame {
					writeFrame(currentText())
				}
				return
			}
			if ev.err != nil {
				log.Error("接收下游流出错: ", ev.err)
				// 以前端可解析的帧格式回传错误，保留已生成内容，避免出现 “undefined”
				note := fmt.Sprintf("\n\n> ⚠️ 生成中断：%v", ev.err)
				if content.Len() == 0 {
					note = fmt.Sprintf("> ⚠️ 服务暂时不可用，请稍后重试（%v）", ev.err)
				}
				finishReason = "error"
				writeFrame(content.String() + note)
				return
			}
			rsp := ev.rsp
			if rsp.Id != "" {
				result.ID = rsp.Id
			}
			if len(rsp.Choices) == 0 || rsp.Choices[0].Delta == nil {
				continue
			}
			choice := rsp.Choices[0]
			if choice.Delta.ReasoningContent != "" {
				reasoning.WriteString(choice.Delta.ReasoningContent)
				dirty = true
			}
			if choice.Delta.Content != "" {
				content.WriteString(choice.Delta.Content)
				result.Delta = choice.Delta.Content
				dirty = true
			}
			if choice.FinishReason != "" {
				finishReason = choice.FinishReason
				if !writeFrame(currentText()) {
					return
				}
				continue
			}
			// 首个正文 / 首个思考帧立即推送，保证首字延迟不被合帧拖慢
			if dirty && (lastFlush.IsZero() || (content.Len() > 0 && content.Len() == len(choice.Delta.Content))) {
				if !writeFrame(currentText()) {
					return
				}
			}
		}
	}
}
