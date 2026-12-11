package main

import (
	"encoding/json"
	"fmt"
	"hyperkv-api/cache"
	"hyperkv-api/grpcserver"
	"hyperkv-api/llm"
	pb "hyperkv-api/proto"
	"log"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/health"
	"google.golang.org/grpc/health/grpc_health_v1"
)

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func envInt(key string, fallback int) int {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return fallback
}

func envFloat(key string, fallback float64) float64 {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			return f
		}
	}
	return fallback
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func main() {
	listenAddr := envOr("LISTEN_ADDR", ":8090")
	grpcListenAddr := envOr("GRPC_LISTEN_ADDR", ":50056")
	cfg := cache.Config{
		MasterAddr:        envOr("MASTER_ADDR", "kvstore:2000"),
		SlaveAddr:         envOr("SLAVE_ADDR", "kvstore-slave:2000"),
		EmbeddingAddr:     envOr("EMBEDDING_ADDR", "embedding:3003"),
		TokenizerAddr:     envOr("TOKENIZER_ADDR", "tokenizer:3002"),
		SemanticThreshold: envFloat("SEMANTIC_THRESHOLD", 0.85),
		CacheTTLSeconds:   envInt("CACHE_TTL_SECONDS", cache.DefaultCacheTTLSeconds),
	}

	store, err := cache.NewStore(cfg)
	if err != nil {
		log.Fatalf("初始化 hyperkv-api 存储编排器失败: %v", err)
	}

	llmCfg := llm.Config{
		APIKey:                   envOr("LLM_API_KEY", ""),
		BaseURL:                  envOr("LLM_BASE_URL", "https://api.deepseek.com/v1"),
		ProxyURL:                 envOr("LLM_PROXY_URL", ""),
		DefaultModel:             envOr("LLM_MODEL", "deepseek-chat"),
		DefaultReasoningEffort:   envOr("LLM_REASONING_EFFORT", ""),
		DefaultStreamIdleTimeout: envInt("LLM_STREAM_IDLE_TIMEOUT", 90),
	}
	llmClient, err := llm.NewClient(llmCfg)
	if err != nil {
		log.Fatalf("初始化 hyperkv-api 公有大模型客户端失败: %v", err)
	}

	// 启动标准 gRPC 服务端（供 ai-chat-service 统一调用缓存、统计、Token 与公有大模型）
	grpcLis, err := net.Listen("tcp", grpcListenAddr)
	if err != nil {
		log.Fatalf("hyperkv-api gRPC 监听失败 (%s): %v", grpcListenAddr, err)
	}
	grpcSrv := grpc.NewServer()
	pb.RegisterHyperKVServiceServer(grpcSrv, grpcserver.NewServer(store, llmClient))
	hs := health.NewServer()
	hs.SetServingStatus("", grpc_health_v1.HealthCheckResponse_SERVING)
	grpc_health_v1.RegisterHealthServer(grpcSrv, hs)

	go func() {
		if err := grpcSrv.Serve(grpcLis); err != nil {
			log.Fatalf("hyperkv-api gRPC 异常退出: %v", err)
		}
	}()

	// 保留 HTTP /health 与 /v1/stats 端点用于容器健康检查与运维查询
	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		masterOK, slaveOK := store.HealthCheck(r.Context())
		nodeStatus := func(ok bool) string {
			if ok {
				return "ok"
			}
			return "down"
		}
		if !masterOK || !slaveOK {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{
				"status": "down",
				"master": nodeStatus(masterOK),
				"slave":  nodeStatus(slaveOK),
			})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"status": "ok",
			"master": "ok",
			"slave":  "ok",
		})
	})

	mux.HandleFunc("/v1/stats", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
			return
		}
		snap, err := store.GetStats(r.Context())
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, snap)
	})

	fmt.Printf("HyperKV-API (cache-system) 已启动: gRPC=%s, HTTP=%s (写Master=%s, 读Slave=%s, ONNX-zRPC=%s, Tokenizer-zRPC=%s, LLM=%s [%s])\n",
		grpcListenAddr, listenAddr, cfg.MasterAddr, cfg.SlaveAddr, cfg.EmbeddingAddr, cfg.TokenizerAddr, llmCfg.BaseURL, llmCfg.DefaultModel)
	srv := &http.Server{
		Addr:              listenAddr,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("hyperkv-api HTTP 异常退出: %v", err)
	}
}
