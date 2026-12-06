package main

import (
	"ai-chat-service/proto"
	"context"
	"fmt"
	"io"
	"log"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
)

const chatToken = "aichat-service-dev-token-2026"

func streamAsk(client proto.ChatClient, req *proto.ChatCompletionRequest) (replyID, fullText string, elapsed time.Duration) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	ctx = metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+chatToken)

	start := time.Now()
	stream, err := client.ChatCompletionStream(ctx, req)
	if err != nil {
		log.Fatalf("调用流式接口失败: %v", err)
	}
	for {
		chunk, err := stream.Recv()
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
	conn, err := grpc.NewClient("127.0.0.1:50055", grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		log.Fatal(err)
	}
	defer conn.Close()
	client := proto.NewChatClient(conn)

	fmt.Println("=== 实验 1：敏感词拦截（同步计入 Prometheus SensitiveCounter） ===")
	streamAsk(client, &proto.ChatCompletionRequest{
		Id:      uuid.New().String(),
		Message: "请帮我查一下 AV 敏感词测试",
	})

	question := "请用两句话解释 golang 的 Goroutine 和 gin 框架。"
	fmt.Println("=== 实验 2：首次独立提问（冷启动走大模型 -> 异步写入 kvstore + MySQL + Zilliz 云向量库） ===")
	streamAsk(client, &proto.ChatCompletionRequest{
		Id:            uuid.New().String(),
		Message:       question,
		EnableContext: false,
	})

	// 等后台异步落盘完成（kvstore + MySQL + Zilliz Cloud）
	time.Sleep(3 * time.Second)

	fmt.Println("=== 实验 3：相同独立提问二次请求（命中自研 kvstore 缓存，见证百倍提速！） ===")
	cachedReplyID, _, _ := streamAsk(client, &proto.ChatCompletionRequest{
		Id:            uuid.New().String(),
		Message:       question,
		EnableContext: false,
	})

	// 等后台异步补写 kvstore 上下文
	time.Sleep(600 * time.Millisecond)

	fmt.Println("=== 实验 4：命中 kvstore 缓存后紧接着多轮追问（验证异步补写 kvstore 不断链！） ===")
	streamAsk(client, &proto.ChatCompletionRequest{
		Id:            uuid.New().String(),
		Pid:           cachedReplyID,
		Message:       "那你刚才提到的第一个概念和操作系统线程最核心的区别是什么？用一句话答。",
		EnableContext: true,
	})
}
