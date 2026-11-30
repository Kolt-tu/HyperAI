package interceptor

import (
	"context"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
	"keywords-filter/pkg/config"
	"keywords-filter/pkg/zerror"
	"strings"
)

func UnaryAuthInterceptor(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
	// 放行 gRPC 标准健康检查接口，避免运维探针因无 Token 失败
	if info.FullMethod != "/grpc.health.v1.Health/Check" {
		if err := oauth2Valid(ctx); err != nil {
			return nil, err
		}
	}
	return handler(ctx, req)
}

func oauth2Valid(ctx context.Context) error {
	md, ok := metadata.FromIncomingContext(ctx)
	if !ok {
		return zerror.NewByMsg("元数据获取失败")
	}
	authorization := md["authorization"]
	if len(authorization) < 1 {
		return zerror.NewByMsg("元数据获取失败")
	}
	token := strings.TrimPrefix(authorization[0], "Bearer ")
	if token != config.GetConfig().Server.AccessToken {
		return zerror.NewByMsg("鉴权失败")
	}
	return nil
}