package middleware

import (
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"
	"mock-openai-api/pkg/config"
)

func Auth() gin.HandlerFunc {
	return func(ctx *gin.Context) {
		cnf := config.GetConfig()
		authorization := ctx.Request.Header.Get("Authorization")
		expected := fmt.Sprintf("Bearer %s", cnf.Http.AccessToken)
		if authorization != expected {
			ctx.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
				"error": map[string]string{"message": "Invalid API key"},
			})
			return
		}
		ctx.Next()
	}
}
