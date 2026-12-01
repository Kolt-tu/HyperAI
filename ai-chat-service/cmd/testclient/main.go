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

func streamAsk(client proto.ChatClient, req *proto.ChatCompletionRequest) (replyID, fullText string) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	ctx = metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+chatToken)

	stream, err := client.ChatCompletionStream(ctx, req)
	if err != nil {
		log.Fatalf("调用流式接口失败: %v", err)
	}
	fmt.Print("AI流式回复: ")
	for {
		chunk, err := stream.Recv()
		if err == io.EOF {
			break
		}
		if err != nil {
			log.Fatalf("\n流接收中断: %v", err)
		}
		if chunk.Id != "" {
			replyID = chunk.Id
		}
		if len(chunk.Choices) > 0 && chunk.Choices[0].Delta != nil {
			delta := chunk.Choices[0].Delta.Content
			fmt.Print(delta)
			fullText += delta
		}
	}
	fmt.Printf("\n[本轮 AI 消息 ID = %s]\n\n", replyID)
	return replyID, fullText
}

func main() {
	conn, err := grpc.NewClient("127.0.0.1:50055", grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		log.Fatal(err)
	}
	defer conn.Close()
	client := proto.NewChatClient(conn)

	fmt.Println("=== 实验 1：敏感词流式拦截验证 ===")
	streamAsk(client, &proto.ChatCompletionRequest{
		Id:      uuid.New().String(),
		Message: "请帮我查一下 AV 敏感词测试",
	})

	fmt.Println("=== 实验 2：第 1 轮正常对话（建立上下文起点） ===")
	turn1ID, _ := streamAsk(client, &proto.ChatCompletionRequest{
		Id:            uuid.New().String(),
		Message:       "你好，我叫小涂，我正在学习 Go 微服务。请只用一句话跟我打招呼并记住我的名字。",
		EnableContext: true,
	})

	time.Sleep(500 * time.Millisecond)

	fmt.Println("=== 实验 3：第 2 轮多轮追问（携带 Pid = 第 1 轮 AI 消息 ID） ===")
	streamAsk(client, &proto.ChatCompletionRequest{
		Id:            uuid.New().String(),
		Pid:           turn1ID,
		Message:       "请问我刚才说我叫什么名字、在学什么？",
		EnableContext: true,
	})
}
