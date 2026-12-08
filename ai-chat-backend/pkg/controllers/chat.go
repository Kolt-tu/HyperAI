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
	Status          string      `json:"status,omitempty"`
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

// frameInterval 结合平滑吐字缓冲器（leaky-bucket smooth drip）：
// 既保持 11~25fps 丝滑打字机手感、吸收上游 250~650ms 突发网络卡顿，
// 又控制超长代码时的前端全量 Markdown 重绘频率，避免浏览器掉帧。
func frameInterval(emittedBytes int, inThinking bool) time.Duration {
	if inThinking {
		return 300 * time.Millisecond
	}
	switch {
	case emittedBytes < 4000:
		return 40 * time.Millisecond
	case emittedBytes < 12000:
		return 60 * time.Millisecond
	default:
		return 90 * time.Millisecond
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
		Status:          "Success",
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
		emitted        strings.Builder
		pending        []rune
		reasoning      strings.Builder
		reasoningDirty bool
		finishReason   string
		firstFrame     = true
		lastFlush      time.Time
		start          = time.Now()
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
		return true
	}

	// drainStep 按漏桶平滑算法从 pending 中取出本帧字数，消除上游突发网络抖动带来的“卡一下蹦一段”
	drainStep := func() bool {
		if len(pending) == 0 {
			return true
		}
		step := (len(pending) + 4) / 5
		if step < 3 {
			step = 3
		}
		if step > len(pending) {
			step = len(pending)
		}
		chunk := string(pending[:step])
		emitted.WriteString(chunk)
		result.Delta = chunk
		if step == len(pending) {
			pending = pending[:0]
		} else {
			pending = pending[step:]
		}
		return writeFrame(emitted.String())
	}

	// flushAll 一次性刷出全部缓冲内容（用于 HyperKV 缓存秒出、流结束尾包或异常中断）
	flushAll := func() bool {
		if len(pending) > 0 {
			chunk := string(pending)
			emitted.WriteString(chunk)
			result.Delta = chunk
			pending = pending[:0]
		}
		text := emitted.String()
		if text == "" && reasoning.Len() > 0 {
			text = thinkingPreview(reasoning.String(), time.Since(start))
		}
		return writeFrame(text)
	}

	ticker := time.NewTicker(40 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-baseCtx.Done():
			return
		case <-ticker.C:
			if len(pending) > 0 {
				if time.Since(lastFlush) >= frameInterval(emitted.Len(), false) {
					if !drainStep() {
						return
					}
				}
			} else if emitted.Len() == 0 && reasoningDirty {
				if time.Since(lastFlush) >= frameInterval(0, true) {
					reasoningDirty = false
					if !writeFrame(thinkingPreview(reasoning.String(), time.Since(start))) {
						return
					}
				}
			}
		case ev, ok := <-events:
			if !ok {
				return
			}
			if errors.Is(ev.err, io.EOF) {
				if len(pending) > 0 || firstFrame {
					flushAll()
				}
				return
			}
			if ev.err != nil {
				log.Error("接收下游流出错: ", ev.err)
				if len(pending) > 0 {
					emitted.WriteString(string(pending))
					pending = pending[:0]
				}
				note := fmt.Sprintf("\n\n> ⚠️ 生成中断：%v", ev.err)
				if emitted.Len() == 0 {
					note = fmt.Sprintf("> ⚠️ 服务暂时不可用，请稍后重试（%v）", ev.err)
				}
				finishReason = "error"
				writeFrame(emitted.String() + note)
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
				reasoningDirty = true
				if emitted.Len() == 0 && len(pending) == 0 && lastFlush.IsZero() {
					reasoningDirty = false
					if !writeFrame(thinkingPreview(reasoning.String(), time.Since(start))) {
						return
					}
				}
			}
			if choice.Delta.Content != "" {
				deltaRunes := []rune(choice.Delta.Content)
				wasEmpty := emitted.Len() == 0 && len(pending) == 0
				pending = append(pending, deltaRunes...)
				// 普通流式首个小正文包立即推出，不增加首字延迟；超长整包（如 HyperKV 缓存命中）交由紧随其后的 stop 一帧秒出
				if wasEmpty && choice.FinishReason == "" && len(deltaRunes) <= 64 {
					if !drainStep() {
						return
					}
				}
			}
			if choice.FinishReason != "" {
				finishReason = choice.FinishReason
				if !flushAll() {
					return
				}
			}
		}
	}
}
