package chat_context

import (
	"ai-chat-service/pkg/db/kvstore"
	"context"
	"encoding/json"
	"time"

	goredis "github.com/redis/go-redis/v9"
)

type kvstoreCache struct {
	client *goredis.Client
}

// NewKVStoreCache 从 kvstore sync.Pool 借出连接，管理带 TTL 的多轮对话上下文链表
func NewKVStoreCache() ContextCache {
	return &kvstoreCache{
		client: kvstore.GetPool().Get(),
	}
}

func (c *kvstoreCache) Get(key string) (*ChatMessage, error) {
	fullKey := kvstore.ContextKey(key)
	str, err := c.client.Get(context.Background(), fullKey).Result()
	if err == goredis.Nil {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	value := &ChatMessage{}
	if err := json.Unmarshal([]byte(str), value); err != nil {
		return nil, err
	}
	return value, nil
}

func (c *kvstoreCache) Set(key string, value *ChatMessage, ttl int) error {
	fullKey := kvstore.ContextKey(key)
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	// 直接调用自研 kvstore 新增的 SETEX 命令（底层通过 PEXPIREAT 落盘 journal.aof，支持惰性+定期淘汰）
	return c.client.SetEx(context.Background(), fullKey, string(data), time.Duration(ttl)*time.Second).Err()
}

func (c *kvstoreCache) Close() {
	kvstore.GetPool().Put(c.client)
}
