package ai_chat_service

import (
	"ai-chat-backend/pkg/config"
	"ai-chat-backend/pkg/zrpc"
	chat_proto "ai-chat-backend/services/ai-chat-service/proto"
	"context"
)

// OpenChatStream 通过自研 zRPC 发起向 ai-chat-service 的服务端流式对话请求
func OpenChatStream(ctx context.Context, in *chat_proto.ChatCompletionRequest) (*zrpc.ClientStream, error) {
	cnf := config.GetConfig().DependOn.AiChatService
	return zrpc.OpenStream(ctx, cnf.Address, "ChatCompletionStream", "Bearer "+cnf.AccessToken, in)
}
