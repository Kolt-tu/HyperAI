package ai_chat_service

import (
	"ai-chat-backend/pkg/config"
	grpc_client "ai-chat-backend/services/grpc-client"
	"sync"
)

var (
	pool grpc_client.ClientPool
	once sync.Once
)

func GetAiChatServiceClientPool() grpc_client.ClientPool {
	once.Do(func() {
		pool = grpc_client.NewPool(config.GetConfig().DependOn.AiChatService.Address)
	})
	return pool
}
