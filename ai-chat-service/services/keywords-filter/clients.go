package keywords_filter

import (
	"ai-chat-service/pkg/config"
	keywords_proto "ai-chat-service/services/keywords-filter/proto"
	"context"
	"sync"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
)

var (
	sensitiveConn *grpc.ClientConn
	sensitiveOnce sync.Once
	sensitiveErr  error

	keywordsConn *grpc.ClientConn
	keywordsOnce sync.Once
	keywordsErr  error
)

func getSensitiveClient() (keywords_proto.FilterClient, error) {
	sensitiveOnce.Do(func() {
		sensitiveConn, sensitiveErr = grpc.NewClient(
			config.GetConfig().DependOn.Sensitive.Address,
			grpc.WithTransportCredentials(insecure.NewCredentials()),
		)
	})
	if sensitiveErr != nil {
		return nil, sensitiveErr
	}
	return keywords_proto.NewFilterClient(sensitiveConn), nil
}

func getKeywordsClient() (keywords_proto.FilterClient, error) {
	keywordsOnce.Do(func() {
		keywordsConn, keywordsErr = grpc.NewClient(
			config.GetConfig().DependOn.Keywords.Address,
			grpc.WithTransportCredentials(insecure.NewCredentials()),
		)
	})
	if keywordsErr != nil {
		return nil, keywordsErr
	}
	return keywords_proto.NewFilterClient(keywordsConn), nil
}

func withBearer(ctx context.Context, token string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+token)
}

// Validate 通过 gRPC 调用敏感词服务校验文本合法性
func Validate(ctx context.Context, text string) (*keywords_proto.ValidateRes, error) {
	client, err := getSensitiveClient()
	if err != nil {
		return nil, err
	}
	outCtx := withBearer(ctx, config.GetConfig().DependOn.Sensitive.AccessToken)
	return client.Validate(outCtx, &keywords_proto.FilterReq{Text: text})
}

// FindAll 通过 gRPC 调用关键词提取服务匹配全部命中词
func FindAll(ctx context.Context, text string) (*keywords_proto.FindAllRes, error) {
	client, err := getKeywordsClient()
	if err != nil {
		return nil, err
	}
	outCtx := withBearer(ctx, config.GetConfig().DependOn.Keywords.AccessToken)
	return client.FindAll(outCtx, &keywords_proto.FilterReq{Text: text})
}
