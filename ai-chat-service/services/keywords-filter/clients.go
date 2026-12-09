package keywords_filter

import (
	"ai-chat-service/pkg/config"
	"ai-chat-service/pkg/zrpc"
	keywords_proto "ai-chat-service/services/keywords-filter/proto"
	"context"
	"sync"
)

var (
	sensitivePool *zrpc.Pool
	sensitiveOnce sync.Once

	keywordsPool *zrpc.Pool
	keywordsOnce sync.Once
)

func getSensitivePool() *zrpc.Pool {
	sensitiveOnce.Do(func() {
		sensitivePool = zrpc.NewPool(config.GetConfig().DependOn.Sensitive.Address)
	})
	return sensitivePool
}

func getKeywordsPool() *zrpc.Pool {
	keywordsOnce.Do(func() {
		keywordsPool = zrpc.NewPool(config.GetConfig().DependOn.Keywords.Address)
	})
	return keywordsPool
}

// Validate 通过自研 zRPC 调用敏感词服务校验文本合法性
func Validate(ctx context.Context, text string) (*keywords_proto.ValidateRes, error) {
	token := "Bearer " + config.GetConfig().DependOn.Sensitive.AccessToken
	res := &keywords_proto.ValidateRes{}
	if err := getSensitivePool().Call(ctx, "Validate", token, &keywords_proto.FilterReq{Text: text}, res); err != nil {
		return nil, err
	}
	return res, nil
}

// FindAll 通过自研 zRPC 调用关键词提取服务匹配全部命中词
func FindAll(ctx context.Context, text string) (*keywords_proto.FindAllRes, error) {
	token := "Bearer " + config.GetConfig().DependOn.Keywords.AccessToken
	res := &keywords_proto.FindAllRes{}
	if err := getKeywordsPool().Call(ctx, "FindAll", token, &keywords_proto.FilterReq{Text: text}, res); err != nil {
		return nil, err
	}
	return res, nil
}
