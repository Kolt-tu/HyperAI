package interceptor

import (
	"keywords-filter/pkg/config"
	"keywords-filter/pkg/zerror"
	"strings"
)

// ValidateToken 校验 zRPC 请求携带的 Bearer Token
func ValidateToken(authHeader string) error {
	if strings.TrimSpace(authHeader) == "" {
		return zerror.NewByMsg("元数据获取失败")
	}
	token := strings.TrimPrefix(authHeader, "Bearer ")
	if token != config.GetConfig().Server.AccessToken {
		return zerror.NewByMsg("鉴权失败")
	}
	return nil
}
