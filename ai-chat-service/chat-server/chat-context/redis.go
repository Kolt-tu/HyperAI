package chat_context

import (
	predis "ai-chat-service/pkg/db/redis"
	"context"
	"encoding/json"
	"time"

	goredis "github.com/redis/go-redis/v9"
)

type redisCache struct {
	redisClient *goredis.Client
}

func NewRedisCache() ContextCache {
	return &redisCache{
		redisClient: predis.GetPool().Get(),
	}
}

func (c *redisCache) Get(key string) (*ChatMessage, error) {
	fullKey := predis.GetKey(key)
	str, err := c.redisClient.Get(context.Background(), fullKey).Result()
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

func (c *redisCache) Set(key string, value *ChatMessage, ttl int) error {
	fullKey := predis.GetKey(key)
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return c.redisClient.SetEx(context.Background(), fullKey, string(data), time.Duration(ttl)*time.Second).Err()
}

func (c *redisCache) Close() {
	predis.GetPool().Put(c.redisClient)
}
