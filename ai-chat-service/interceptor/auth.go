package interceptor

import (
	"ai-chat-service/pkg/config"
	"context"
	"strings"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

func validateAuth(ctx context.Context) error {
	md, ok := metadata.FromIncomingContext(ctx)
	if !ok {
		return status.Error(codes.Unauthenticated, "元数据获取失败")
	}
	vals := md.Get("authorization")
	if len(vals) == 0 || strings.TrimSpace(vals[0]) == "" {
		return status.Error(codes.Unauthenticated, "元数据获取失败")
	}
	token := strings.TrimPrefix(vals[0], "Bearer ")
	if token != config.GetConfig().Server.AccessToken {
		return status.Error(codes.Unauthenticated, "鉴权失败")
	}
	return nil
}

// UnaryAuth gRPC 一元请求 Bearer Token 鉴权拦截器（放行标准健康检查）
func UnaryAuth(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
	if strings.HasPrefix(info.FullMethod, "/grpc.health.v1.Health/") {
		return handler(ctx, req)
	}
	if err := validateAuth(ctx); err != nil {
		return nil, err
	}
	return handler(ctx, req)
}

// StreamAuth gRPC 流式请求 Bearer Token 鉴权拦截器（放行标准健康检查）
func StreamAuth(srv any, ss grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
	if strings.HasPrefix(info.FullMethod, "/grpc.health.v1.Health/") {
		return handler(srv, ss)
	}
	if err := validateAuth(ss.Context()); err != nil {
		return err
	}
	return handler(srv, ss)
}
