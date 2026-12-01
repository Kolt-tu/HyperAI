package redis

import (
	"ai-chat-service/pkg/config"
	"context"
	"fmt"
	"sync"

	goredis "github.com/redis/go-redis/v9"
)

type RedisPool interface {
	Get() *goredis.Client
	Put(client *goredis.Client)
}

var pool RedisPool

type redisPool struct {
	pool sync.Pool
}

func (p *redisPool) Get() *goredis.Client {
	client := p.pool.Get().(*goredis.Client)
	if client.Ping(context.Background()).Err() != nil {
		_ = client.Close()
		client = p.pool.New().(*goredis.Client)
	}
	return client
}

func (p *redisPool) Put(client *goredis.Client) {
	if client == nil {
		return
	}
	if client.Ping(context.Background()).Err() != nil {
		_ = client.Close()
		return
	}
	p.pool.Put(client)
}

func InitRedisPool(cnf *config.Config) {
	pool = &redisPool{
		pool: sync.Pool{
			New: func() any {
				return goredis.NewClient(&goredis.Options{
					Addr:     fmt.Sprintf("%s:%d", cnf.Redis.Host, cnf.Redis.Port),
					Password: cnf.Redis.Pwd,
				})
			},
		},
	}
}

func GetPool() RedisPool {
	return pool
}
