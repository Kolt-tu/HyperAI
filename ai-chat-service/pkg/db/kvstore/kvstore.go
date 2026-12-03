package kvstore

import (
	"ai-chat-service/pkg/config"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"sync"

	goredis "github.com/redis/go-redis/v9"
)

const ContextPrefix = "ai_chat_service_"

// KVStorePool 基于 sync.Pool 复用面向自研 C 语言 kvstore 的 RESP2 长连接池
type KVStorePool interface {
	Get() *goredis.Client
	Put(client *goredis.Client)
}

type kvstorePool struct {
	pool sync.Pool
}

func (p *kvstorePool) Get() *goredis.Client {
	client := p.pool.Get().(*goredis.Client)
	if client.Ping(context.Background()).Err() != nil {
		_ = client.Close()
		client = p.pool.New().(*goredis.Client)
	}
	return client
}

func (p *kvstorePool) Put(client *goredis.Client) {
	if client == nil {
		return
	}
	if client.Ping(context.Background()).Err() != nil {
		_ = client.Close()
		return
	}
	p.pool.Put(client)
}

var pool KVStorePool

// InitKVStore 初始化自研 kvstore 连接池（彻底取代外部 Redis，同时承载多轮上下文 SETEX 与永久问答缓存 SET）
func InitKVStore(cnf *config.Config) {
	if cnf.KVStore.Host == "" || cnf.KVStore.Port == 0 {
		panic("kvstore.host 与 kvstore.port 不能为空")
	}
	addr := fmt.Sprintf("%s:%d", cnf.KVStore.Host, cnf.KVStore.Port)
	p := &kvstorePool{
		pool: sync.Pool{
			New: func() any {
				return goredis.NewClient(&goredis.Options{
					Addr:            addr,
					Protocol:        2,    // 强制 RESP2，兼容自研 kvstore
					DisableIdentity: true, // 禁用 CLIENT SETINFO
				})
			},
		},
	}
	// Fail-Fast 启动连通性校验
	c := p.Get()
	if err := c.Ping(context.Background()).Err(); err != nil {
		_ = c.Close()
		panic(fmt.Errorf("kvstore connect failed (%s): %w", addr, err))
	}
	p.Put(c)
	pool = p
}

func GetPool() KVStorePool {
	return pool
}

// ContextKey 为多轮对话上下文节点构造统一 Key 前缀
func ContextKey(key string, parts ...string) string {
	full := ContextPrefix + key
	if len(parts) == 0 {
		return full
	}
	return full + "_" + strings.Join(parts, "_")
}

// BuildKey 将用户输入规范化为精确问答缓存 Key
func BuildKey(question string) string {
	norm := strings.TrimSpace(question)
	if len(norm) <= 512 {
		return "qa:" + norm
	}
	sum := sha256.Sum256([]byte(norm))
	return "qa:sha256:" + hex.EncodeToString(sum[:])
}

// GetAnswer 根据问题从自研 kvstore 中查询精确问答缓存
func GetAnswer(ctx context.Context, question string) (string, bool, error) {
	if pool == nil {
		return "", false, nil
	}
	c := pool.Get()
	defer pool.Put(c)
	val, err := c.Get(ctx, BuildKey(question)).Result()
	if err == goredis.Nil {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return val, true, nil
}

// SaveQA 将“问题 -> 回答”永久写入自研 kvstore（通过 journal.aof 增量持久化）
func SaveQA(ctx context.Context, question, answer string) error {
	if pool == nil {
		return nil
	}
	c := pool.Get()
	defer pool.Put(c)
	return c.Set(ctx, BuildKey(question), answer, 0).Err()
}
