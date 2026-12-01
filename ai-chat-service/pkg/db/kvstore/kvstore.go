package kvstore

import (
	"ai-chat-service/pkg/config"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/redis/go-redis/v9"
)

var client *redis.Client

func InitKVStore(cnf *config.Config) {
	if cnf.KVStore.Host == "" || cnf.KVStore.Port == 0 {
		return
	}
	client = redis.NewClient(&redis.Options{
		Addr:            fmt.Sprintf("%s:%d", cnf.KVStore.Host, cnf.KVStore.Port),
		Protocol:        2,
		DisableIdentity: true,
	})
	if err := client.Ping(context.Background()).Err(); err != nil {
		panic(fmt.Errorf("kvstore connect failed (%s:%d): %w", cnf.KVStore.Host, cnf.KVStore.Port, err))
	}
}

func BuildKey(question string) string {
	norm := strings.TrimSpace(question)
	if len(norm) <= 512 {
		return "qa:" + norm
	}
	sum := sha256.Sum256([]byte(norm))
	return "qa:sha256:" + hex.EncodeToString(sum[:])
}

func GetAnswer(ctx context.Context, question string) (string, bool, error) {
	if client == nil {
		return "", false, nil
	}
	val, err := client.Get(ctx, BuildKey(question)).Result()
	if err == redis.Nil {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return val, true, nil
}

func SaveQA(ctx context.Context, question, answer string) error {
	if client == nil {
		return nil
	}
	return client.Set(ctx, BuildKey(question), answer, 0).Err()
}
