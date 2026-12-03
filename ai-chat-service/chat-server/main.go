package main

import (
	"ai-chat-service/chat-server/data"
	metrics_app "ai-chat-service/chat-server/metrics-app"
	metrics_bus "ai-chat-service/chat-server/metrics-bus"
	"ai-chat-service/chat-server/server"
	"ai-chat-service/interceptor"
	"ai-chat-service/pkg/config"
	"ai-chat-service/pkg/db/kvstore"
	"ai-chat-service/pkg/db/mysql"
	"ai-chat-service/pkg/db/vector"
	"ai-chat-service/pkg/log"
	"ai-chat-service/proto"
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
		fmt.Println("Prometheus 监控指标已启动: http://0.0.0.0:8080/metrics")
		if err := http.ListenAndServe(":8080", mux); err != nil {
			log.Error("metrics server error: ", err)
		}
	}()

	config.InitConfig(*configFile)
	cnf := config.GetConfig()
	log.SetLevel(cnf.Log.Level)
	log.SetOutput(log.GetRotateWriter(cnf.Log.LogPath))
	log.SetPrintCaller(true)

	// 初始化三层存储（自研 kvstore 全面取代 Redis + MySQL 账本 + 可选 Zilliz 云向量库）
	mysql.InitMysql(cnf)
	kvstore.InitKVStore(cnf)
	vector.InitZilliz(cnf)

	recordsData := data.NewChatRecordsData(mysql.GetDB())

	addr := fmt.Sprintf("%s:%d", cnf.Server.IP, cnf.Server.Port)
	lis, err := net.Listen("tcp", addr)
	if err != nil {
		log.Fatal(err)
	}
	s := grpc.NewServer(
		grpc.UnaryInterceptor(interceptor.UnaryAuthInterceptor),
		grpc.ChainStreamInterceptor(interceptor.StreamAuthInterceptor, streamMetrics.WrapHandler()),
	)
	proto.RegisterChatServer(s, server.NewChatService(cnf, recordsData, vector.GetClient(), busMetrics))
	grpc_health_v1.RegisterHealthServer(s, health.NewServer())

	fmt.Printf("ai-chat-service 已启动: %s (模型: %s, 自研kvstore统一上下文与缓存: %v, 云向量库: %v)\n",
		addr, cnf.Chat.Model, cnf.KVStore.EnableCache, vector.GetClient() != nil)
	if err = s.Serve(lis); err != nil {
		log.Fatal(err)
	}
}
