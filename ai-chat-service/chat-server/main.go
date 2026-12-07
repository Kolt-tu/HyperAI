package main

import (
	metrics_app "ai-chat-service/chat-server/metrics-app"
	metrics_bus "ai-chat-service/chat-server/metrics-bus"
	"ai-chat-service/chat-server/server"
	"ai-chat-service/interceptor"
	"ai-chat-service/pkg/config"
	"ai-chat-service/pkg/db/kvstore"
	"ai-chat-service/pkg/log"
	"ai-chat-service/proto"
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"net/http"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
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

	// 纯自研单引擎架构：FlashKV 统一承接精确缓存、原生语义向量检索、多轮上下文、对话账本与 Token 统计（零 MySQL / 零 Redis / 零外部向量库）
	kvstore.InitKVStore(cnf)

	registry := prometheus.NewRegistry()
	registry.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
	)
	busMetrics := metrics_bus.NewBusMetrics(registry)
	streamMetrics := metrics_app.NewStreamMiddleware(registry)

	go func() {
		mux := http.NewServeMux()
		mux.Handle("/metrics", promhttp.HandlerFor(registry, promhttp.HandlerOpts{}))
		mux.HandleFunc("/stats", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			snap, err := kvstore.GetStats(r.Context())
			if err != nil {
				w.WriteHeader(http.StatusInternalServerError)
				_ = json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
				return
			}
			_ = json.NewEncoder(w).Encode(snap)
		})
		fmt.Println("FlashChat 监控与统计服务已启动: http://0.0.0.0:8080/metrics & /stats")
		if err := http.ListenAndServe(":8080", mux); err != nil {
			log.Error("metrics server error: ", err)
		}
	}()

	addr := fmt.Sprintf("%s:%d", cnf.Server.IP, cnf.Server.Port)
	lis, err := net.Listen("tcp", addr)
	if err != nil {
		log.Fatal(err)
	}
	s := grpc.NewServer(
		grpc.UnaryInterceptor(interceptor.UnaryAuthInterceptor),
		grpc.ChainStreamInterceptor(interceptor.StreamAuthInterceptor, streamMetrics.WrapHandler()),
	)
	proto.RegisterChatServer(s, server.NewChatService(cnf, busMetrics))
	grpc_health_v1.RegisterHealthServer(s, health.NewServer())

	fmt.Printf("FlashChat 核心对话引擎已启动: %s (模型: %s, FlashKV 精确缓存: %v, FlashKV 语义检索: %v 阈值=%.2f)\n",
		addr, cnf.Chat.Model, cnf.KVStore.EnableCache, cnf.KVStore.EnableSemantic, cnf.KVStore.SemanticThreshold)
	if err = s.Serve(lis); err != nil {
		log.Fatal(err)
	}
}
