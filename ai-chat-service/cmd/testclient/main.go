package main

import (
	"ai-chat-service/pkg/zrpc"
	"ai-chat-service/proto"
	"context"
	"fmt"
	"io"
	"log"
	"time"

	"github.com/google/uuid"
)

const chatToken = "aichat-service-dev-token-2026"

func streamAsk(addr string, req *proto.ChatCompletionRequest) (replyID, fullText string, elapsed time.Duration) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	start := time.Now()
	stream, err := zrpc.OpenStream(ctx, addr, "ChatCompletionStream", "Bearer "+chatToken, req)
	if err != nil {
		log.Fatalf("调用 zRPC 流式接口失败: %v", err)
	}
	defer stream.Close()

	for {
		chunk := &proto.ChatCompletionStreamResponse{}
		err := stream.Recv(chunk)
		if err == io.EOF {
			break
		}
		if err != nil {
			log.Fatalf("流接收中断: %v", err)
		}
		if chunk.Id != "" {
			replyID = chunk.Id
		}
		if len(chunk.Choices) > 0 && chunk.Choices[0].Delta != nil {
			fullText += chunk.Choices[0].Delta.Content
		}
	}
	elapsed = time.Since(start)
	preview := []rune(fullText)
	if len(preview) > 80 {
		preview = append(preview[:80], []rune("...")...)
	}
	fmt.Printf("耗时: %v | ID=%s\n回复预览: %s\n\n", elapsed.Round(time.Millisecond), replyID, string(preview))
	return replyID, fullText, elapsed
}

func main() {
	addr := "127.0.0.1:50055"

	fmt.Println("=== 实验 1：敏感词拦截 ===")
	streamAsk(addr, &proto.ChatCompletionRequest{
		Id:      uuid.New().String(),
		Message: "请帮我查一下 AV 敏感词测试",
	})

	question := "请用两句话解释 golang 的 Goroutine 和 gin 框架。"
	fmt.Println("=== 实验 2：首次独立提问 ===")
	streamAsk(addr, &proto.ChatCompletionRequest{
		Id:            uuid.New().String(),
		Message:       question,
		EnableContext: false,
	})

	time.Sleep(2 * time.Second)

	fmt.Println("=== 实验 3：相同独立提问二次请求（命中 HyperKV 缓存） ===")
	cachedReplyID, _, _ := streamAsk(addr, &proto.ChatCompletionRequest{
		Id:            uuid.New().String(),
		Message:       question,
		EnableContext: false,
	})

	time.Sleep(600 * time.Millisecond)

	fmt.Println("=== 实验 4：命中缓存后紧接着多轮追问 ===")
	streamAsk(addr, &proto.ChatCompletionRequest{
		Id:            uuid.New().String(),
		Pid:           cachedReplyID,
		Message:       "那你刚才提到的第一个概念和操作系统线程最核心的区别是什么？用一句话答。",
		EnableContext: true,
	})
}
