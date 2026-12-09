package chat_context

import (
	"ai-chat-service/services/hyperkvapi"
	"context"
	"encoding/json"
)

type kvstoreCache struct{}

// NewKVStoreCache 通过 cache-system (hyperkv-api) 管理多轮对话上下文链表
func NewKVStoreCache() ContextCache {
	return &kvstoreCache{}
}

func (c *kvstoreCache) Get(key string) (*ChatMessage, error) {
	str, found, err := hyperkvapi.GetContext(context.Background(), key)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, nil
	}
	value := &ChatMessage{}
	if err := json.Unmarshal([]byte(str), value); err != nil {
		return nil, err
	}
	return value, nil
}

func (c *kvstoreCache) Set(key string, value *ChatMessage, ttl int) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return hyperkvapi.SetContext(context.Background(), key, string(data), ttl)
}

func (c *kvstoreCache) Close() {}
