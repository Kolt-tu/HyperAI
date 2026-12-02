package main

import (
	"ai-chat-backend/pkg/config"
	"ai-chat-backend/pkg/controllers"
	"ai-chat-backend/pkg/log"
	"ai-chat-backend/pkg/middlewares"
	"context"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/time/rate"
)

var configFile = flag.String("config", "dev.config.yaml", "配置文件路径")

func main() {
	flag.Parse()

	config.InitConfig(*configFile)
	cnf := config.GetConfig()
	log.SetLevel(cnf.Log.Level)
	log.SetOutput(log.GetRotateWriter(cnf.Log.LogPath))
	log.SetPrintCaller(true)

	chatCtrl := controllers.NewChatController(cnf)

	entry := gin.Default()
	entry.Use(middlewares.Cors())

	api := entry.Group("/api")
	api.POST("/chat-process", middlewares.RateLimitMiddleware(rate.Limit(10), 20), chatCtrl.ChatProcess)
	api.POST("/config", func(ctx *gin.Context) {
		ctx.JSON(200, gin.H{
			"status": "Success",
			"data": map[string]string{
				"apiModel":   "ChatGPTAPI",
				"socksProxy": "",
			},
		})
	})
	api.POST("/session", func(ctx *gin.Context) {
		ctx.JSON(200, gin.H{
			"status":  "Success",
			"message": "",
			"data":    gin.H{"auth": false},
		})
	})
	api.GET("/health", func(ctx *gin.Context) {
		ctx.JSON(200, gin.H{"status": "ok"})
	})

	fs := http.FileServer(http.Dir("www"))
	entry.GET("/", func(ctx *gin.Context) {
		http.ServeFile(ctx.Writer, ctx.Request, "www/index.html")
	})
	entry.NoRoute(func(ctx *gin.Context) {
		fs.ServeHTTP(ctx.Writer, ctx.Request)
	})

	addr := fmt.Sprintf("%s:%d", cnf.Http.IP, cnf.Http.Port)
	srv := &http.Server{Addr: addr, Handler: entry}

	go func() {
		fmt.Printf("ai-chat-backend Web 网关已启动: http://127.0.0.1:%d\n", cnf.Http.Port)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatal("HTTP 服务异常退出: ", err)
		}
	}()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, os.Interrupt, syscall.SIGTERM)
	<-quit
	fmt.Println("\n正在优雅关闭 Web 网关...")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		log.Error("优雅关闭出错: ", err)
	}
}
