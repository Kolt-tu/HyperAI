package main

import (
	"ai-chat-service/chat-server/server"
	"ai-chat-service/interceptor"
	"ai-chat-service/pkg/config"
	"ai-chat-service/pkg/db/redis"
	"ai-chat-service/pkg/log"
	"ai-chat-service/proto"
	"flag"
	"fmt"
	"net"

	"google.golang.org/grpc"
	"google.golang.org/grpc/health"
	"google.golang.org/grpc/health/grpc_health_v1"
)

var configFile = flag.String("config", "dev.config.yaml", "配置文件路径")

func main() {
	flag.Parse()

	config.InitConfig(*configFile)
	cnf := config.GetConfig()
	log.SetLevel(cnf.Log.Level)
	log.SetOutput(log.GetRotateWriter(cnf.Log.LogPath))
	log.SetPrintCaller(true)

	redis.InitRedisPool(cnf)

	addr := fmt.Sprintf("%s:%d", cnf.Server.IP, cnf.Server.Port)
	lis, err := net.Listen("tcp", addr)
	if err != nil {
		log.Fatal(err)
	}
	s := grpc.NewServer(
		grpc.UnaryInterceptor(interceptor.UnaryAuthInterceptor),
		grpc.StreamInterceptor(interceptor.StreamAuthInterceptor),
	)
	proto.RegisterChatServer(s, server.NewChatService(cnf))
	grpc_health_v1.RegisterHealthServer(s, health.NewServer())

	fmt.Printf("ai-chat-service 核心对话服务已启动，监听: %s (模型: %s, 接口: %s)\n",
		addr, cnf.Chat.Model, cnf.Chat.BaseUrl)
	if err = s.Serve(lis); err != nil {
		log.Fatal(err)
	}
}
