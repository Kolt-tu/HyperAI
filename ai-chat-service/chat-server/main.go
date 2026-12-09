package main

import (
	metrics_app "ai-chat-service/chat-server/metrics-app"
	metrics_bus "ai-chat-service/chat-server/metrics-bus"
	"ai-chat-service/chat-server/server"
	"ai-chat-service/interceptor"
	"ai-chat-service/pkg/config"
	"ai-chat-service/pkg/zrpc"
	"ai-chat-service/proto"
	"ai-chat-service/services/hyperkvapi"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"

	pkglog "ai-chat-service/pkg/log"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

var configFile = flag.String("config", "dev.config.yaml", "配置文件路径")

type zrpcStreamAdapter struct {
	ss *zrpc.ServerStream
}

func (a *zrpcStreamAdapter) Context() context.Context {
	return a.ss.Context()
}

func (a *zrpcStreamAdapter) Send(chunk *proto.ChatCompletionStreamResponse) error {
	return a.ss.Send(chunk)
}

func main() {
	flag.Parse()

	config.InitConfig(*configFile)
	cnf := config.GetConfig()
	pkglog.SetLevel(cnf.Log.Level)
	pkglog.SetOutput(pkglog.GetRotateWriter(cnf.Log.LogPath))
	pkglog.SetPrintCaller(true)

	// cache-system 收口封装：仅与 hyperkv-api 通信（底层自动完成 HyperKV 主从读写分离与 ONNX 语义检索）
	hyperkvapi.Init(cnf)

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
			snap, err := hyperkvapi.GetStats(r.Context())
			if err != nil {
				w.WriteHeader(http.StatusInternalServerError)
				_ = json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
				return
			}
			_ = json.NewEncoder(w).Encode(snap)
		})
		fmt.Println("HyperAI 监控与统计服务已启动: http://0.0.0.0:8080/metrics & /stats")
		if err := http.ListenAndServe(":8080", mux); err != nil {
			pkglog.Error("metrics server error: ", err)
		}
	}()

	addr := fmt.Sprintf("%s:%d", cnf.Server.IP, cnf.Server.Port)
	lis, err := net.Listen("tcp", addr)
	if err != nil {
		log.Fatal(err)
	}

	chatSvc := server.NewChatService(cnf, busMetrics)
	s := zrpc.NewServer(interceptor.ValidateToken)
	s.RegisterUnary("ChatCompletion", func(ctx context.Context, raw json.RawMessage) (any, error) {
		var req proto.ChatCompletionRequest
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, err
		}
		return chatSvc.ChatCompletion(ctx, &req)
	})
	s.RegisterStream("ChatCompletionStream", func(raw json.RawMessage, ss *zrpc.ServerStream) error {
		var req proto.ChatCompletionRequest
		if err := json.Unmarshal(raw, &req); err != nil {
			return err
		}
		return streamMetrics.Record("/Chat/ChatCompletionStream", func() error {
			return chatSvc.ChatCompletionStream(&req, &zrpcStreamAdapter{ss: ss})
		})
	})

	fmt.Printf("HyperAI 核心对话引擎已启动 (zRPC): %s (模型: %s, HyperKV 精确缓存: %v, HyperKV 语义检索: %v 阈值=%.2f)\n",
		addr, cnf.Chat.Model, cnf.KVStore.EnableCache, cnf.KVStore.EnableSemantic, cnf.KVStore.SemanticThreshold)
	if err = s.Serve(lis); err != nil {
		pkglog.Fatal(err)
	}
}
