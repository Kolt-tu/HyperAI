package keywords_filter

import (
	"ai-chat-service/pkg/config"
	grpc_client "ai-chat-service/services/grpc-client"
	"sync"
)

var (
	sensitivePool grpc_client.ClientPool
	sensitiveOnce sync.Once

	keywordsPool grpc_client.ClientPool
	keywordsOnce sync.Once
)

func GetSensitiveClientPool() grpc_client.ClientPool {
	sensitiveOnce.Do(func() {
		sensitivePool = grpc_client.NewPool(config.GetConfig().DependOn.Sensitive.Address)
	})
	return sensitivePool
}

func GetKeywordsClientPool() grpc_client.ClientPool {
	keywordsOnce.Do(func() {
		keywordsPool = grpc_client.NewPool(config.GetConfig().DependOn.Keywords.Address)
	})
	return keywordsPool
}
