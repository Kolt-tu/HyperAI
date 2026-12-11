package ai_chat_service

import (
	"ai-chat-backend/pkg/config"
	chat_proto "ai-chat-backend/services/ai-chat-service/proto"
	"context"
	"sync"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
)

var (
	chatConn *grpc.ClientConn
	chatOnce sync.Once
	chatErr  error
)

func getChatClient() (chat_proto.ChatClient, string, error) {
	cnf := config.GetConfig().DependOn.AiChatService
	chatOnce.Do(func() {
		chatConn, chatErr = grpc.NewClient(
			cnf.Address,
			grpc.WithTransportCredentials(insecure.NewCredentials()),
		)
	})
	if chatErr != nil {
		return nil, "", chatErr
	}
	return chat_proto.NewChatClient(chatConn), cnf.AccessToken, nil
}

// OpenChatStream 通过 gRPC Server-Streaming 发起向 ai-chat-service 的流式对话请求
func OpenChatStream(ctx context.Context, in *chat_proto.ChatCompletionRequest) (chat_proto.Chat_ChatCompletionStreamClient, error) {
	client, token, err := getChatClient()
	if err != nil {
		return nil, err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	outCtx := metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+token)
	return client.ChatCompletionStream(outCtx, in)
}
