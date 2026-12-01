package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"math/rand"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/sashabaranov/go-openai"
	"mock-openai-api/middleware"
	"mock-openai-api/pkg/config"
)

var configFile = flag.String("config", "dev.config.yaml", "配置文件路径")

var msgList = []string{
	"你好！我是本地 Mock 大模型，正在通过 SSE 协议逐字流式回复你的问题。",
	"Go 语言的 Goroutine 是由 runtime 调度的轻量级协程，非常适合高并发微服务网关。",
	"阶段 4 联调成功！接下来你可以无缝对接阶段 5 的核心对话服务 ai-chat-service。",
}

func main() {
	flag.Parse()
	config.InitConfig(*configFile)
	cnf := config.GetConfig()

	gin.SetMode(cnf.Http.Mode)
	r := gin.Default()

	// 1. 健康检查接口注册在 Auth 中间件之前，天然免鉴权
	r.GET("/health", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	})

	// 2. 挂载 Bearer Token 鉴权中间件，仅保护后续业务路由
	r.Use(middleware.Auth())
	v1 := r.Group("/v1")
	v1.POST("/chat/completions", chatCompletion)

	addr := fmt.Sprintf("%s:%d", cnf.Http.Host, cnf.Http.Port)
	log.Printf("mock-openai-api 已启动，监听: http://%s\n", addr)
	if err := r.Run(addr); err != nil {
		log.Fatal(err)
	}
}

func chatCompletion(ctx *gin.Context) {
	var req openai.ChatCompletionRequest
	if err := ctx.ShouldBindJSON(&req); err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	modelName := req.Model
	if modelName == "" {
		modelName = "mock-gpt-model"
	}

	rng := rand.New(rand.NewSource(time.Now().UnixNano()))
	msg := msgList[rng.Intn(len(msgList))]

	// 分支 A：非流式请求，一次性返回完整 JSON
	if !req.Stream {
		ctx.JSON(http.StatusOK, buildChatCompletionResponse(msg, modelName))
		return
	}

	// 分支 B：流式请求（SSE），逐字写入并立刻 Flush 实现打字机效果
	list := buildChatCompletionStreamResponseList(msg, modelName)
	ctx.Header("Content-Type", "text/event-stream; charset=utf-8")
	ctx.Header("Cache-Control", "no-cache")
	ctx.Header("Connection", "keep-alive")

	for _, item := range list {
		data, err := json.Marshal(item)
		if err != nil {
			log.Println("json marshal error:", err)
			break
		}
		var buf bytes.Buffer
		buf.WriteString("data: ")
		buf.Write(data)
		buf.WriteString("\n\n")

		if _, err := ctx.Writer.Write(buf.Bytes()); err != nil {
			break
		}
		ctx.Writer.Flush()
		time.Sleep(80 * time.Millisecond)
	}

	// OpenAI SSE 标准流结束标记
	_, _ = ctx.Writer.Write([]byte("data: [DONE]\n\n"))
	ctx.Writer.Flush()
}

func buildChatCompletionResponse(msg, model string) openai.ChatCompletionResponse {
	return openai.ChatCompletionResponse{
		ID:      "chatcmpl-" + uuid.New().String(),
		Object:  "chat.completion",
		Created: time.Now().Unix(),
		Model:   model,
		Choices: []openai.ChatCompletionChoice{
			{
				Index: 0,
				Message: openai.ChatCompletionMessage{
					Role:    openai.ChatMessageRoleAssistant,
					Content: msg,
				},
				FinishReason: openai.FinishReasonStop,
			},
		},
		Usage: openai.Usage{
			PromptTokens:     10,
			CompletionTokens: 20,
			TotalTokens:      30,
		},
	}
}

func buildChatCompletionStreamResponseList(msg, model string) []openai.ChatCompletionStreamResponse {
	id := "chatcmpl-" + uuid.New().String()
	list := make([]openai.ChatCompletionStreamResponse, 0)

	// 1. 首帧（声明 assistant 角色）
	list = append(list, buildStreamChunk(id, model, "", ""))
	// 2. 正文帧（按 rune 遍历中文，防止把多字节汉字切碎成乱码）
	for _, ch := range msg {
		list = append(list, buildStreamChunk(id, model, string(ch), ""))
	}
	// 3. 尾帧（finish_reason = stop）
	list = append(list, buildStreamChunk(id, model, "", openai.FinishReasonStop))
	return list
}

func buildStreamChunk(id, model, delta string, finishReason openai.FinishReason) openai.ChatCompletionStreamResponse {
	return openai.ChatCompletionStreamResponse{
		ID:      id,
		Object:  "chat.completion.chunk",
		Created: time.Now().Unix(),
		Model:   model,
		Choices: []openai.ChatCompletionStreamChoice{
			{
				Index: 0,
				Delta: openai.ChatCompletionStreamChoiceDelta{
					Role:    openai.ChatMessageRoleAssistant,
					Content: delta,
				},
				FinishReason: finishReason,
			},
		},
	}
}
