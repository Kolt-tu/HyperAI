package main

import (
	"context"
	"encoding/json"
	"fmt"
	"hyperkv-api/cache"
	"hyperkv-api/llm"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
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

func handleJSON[Req, Resp any](mux *http.ServeMux, pattern string, fn func(context.Context, Req) (Resp, error)) {
	mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
			return
		}
		var req Req
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		resp, err := fn(r.Context(), req)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, resp)
	})
}

func main() {
	listenAddr := envOr("LISTEN_ADDR", ":8090")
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

	type lookupReq struct {
		Query             string  `json:"query"`
		EnableCache       bool    `json:"enable_cache"`
		EnableSemantic    bool    `json:"enable_semantic"`
		SemanticThreshold float32 `json:"semantic_threshold"`
	}
	handleJSON(mux, "/v1/cache/lookup", func(ctx context.Context, req lookupReq) (*cache.LookupResult, error) {
		return store.LookupCache(ctx, req.Query, req.EnableCache, req.EnableSemantic, req.SemanticThreshold)
	})

	type saveReq struct {
		QA             *cache.CachedQA `json:"qa"`
		Vector         []float32       `json:"vector"`
		EnableSemantic bool            `json:"enable_semantic"`
	}
	handleJSON(mux, "/v1/cache/save", func(ctx context.Context, req saveReq) (map[string]bool, error) {
		if err := store.SaveQAWithVector(ctx, req.QA, req.Vector, req.EnableSemantic); err != nil {
			return nil, err
		}
		return map[string]bool{"ok": true}, nil
	})

	type tokensReq struct {
		Role    string `json:"role"`
		Content string `json:"content"`
		Name    string `json:"name"`
		Model   string `json:"model"`
	}
	handleJSON(mux, "/v1/tokens", func(ctx context.Context, req tokensReq) (map[string]int, error) {
		n, err := store.GetTokens(ctx, req.Role, req.Content, req.Name, req.Model)
		if err != nil {
			return nil, err
		}
		return map[string]int{"num_tokens": n}, nil
	})

	// GET /v1/context?key=... （Slave 读） | POST /v1/context （Master 写 SETEX）
	handleContext := func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			key := r.URL.Query().Get("key")
			if key == "" {
				key = strings.TrimPrefix(r.URL.Path, "/v1/context/")
			}
			if strings.TrimSpace(key) == "" {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "missing key"})
				return
			}
			val, found, err := store.GetContext(r.Context(), key)
			if err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"found": found, "value": val})
		case http.MethodPost:
			var req struct {
				Key        string `json:"key"`
				Value      string `json:"value"`
				TTLSeconds int    `json:"ttl_seconds"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
				return
			}
			if err := store.SetContext(r.Context(), req.Key, req.Value, req.TTLSeconds); err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
				return
			}
			writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		default:
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		}
	}
	mux.HandleFunc("/v1/context", handleContext)
	mux.HandleFunc("/v1/context/", handleContext)

	handleJSON(mux, "/v1/records", func(ctx context.Context, rec cache.ChatRecord) (map[string]int64, error) {
		id, err := store.SaveChatRecord(ctx, &rec)
		if err != nil {
			return nil, err
		}
		return map[string]int64{"id": id}, nil
	})

	type hitReq struct {
		IsSemantic  bool `json:"is_semantic"`
		SavedTokens int  `json:"saved_tokens"`
	}
	handleJSON(mux, "/v1/stats/hit", func(ctx context.Context, req hitReq) (map[string]bool, error) {
		if err := store.RecordCacheHit(ctx, req.IsSemantic, req.SavedTokens); err != nil {
			return nil, err
		}
		return map[string]bool{"ok": true}, nil
	})

	type llmUsageReq struct {
		ConsumedTokens int `json:"consumed_tokens"`
	}
	handleJSON(mux, "/v1/stats/llm", func(ctx context.Context, req llmUsageReq) (map[string]bool, error) {
		if err := store.RecordLLMUsage(ctx, req.ConsumedTokens); err != nil {
			return nil, err
		}
		return map[string]bool{"ok": true}, nil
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

	handleJSON(mux, "/v1/llm/chat", func(ctx context.Context, req llm.ChatRequest) (*llm.ChatResponse, error) {
		return llmClient.Chat(ctx, &req)
	})

	mux.HandleFunc("/v1/llm/chat/stream", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
			return
		}
		var req llm.ChatRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("X-Accel-Buffering", "no")
		flusher, _ := w.(http.Flusher)

		writeChunk := func(chunk llm.StreamChunk) error {
			bts, err := json.Marshal(chunk)
			if err != nil {
				return err
			}
			if _, err := w.Write(append(bts, '\n')); err != nil {
				return err
			}
			if flusher != nil {
				flusher.Flush()
			}
			return nil
		}

		if err := llmClient.ChatStream(r.Context(), &req, writeChunk); err != nil && r.Context().Err() == nil {
			_ = writeChunk(llm.StreamChunk{Error: err.Error()})
		}
	})

	fmt.Printf("HyperKV-API (cache-system) 已启动: %s (写Master=%s, 读Slave=%s, ONNX-zRPC=%s, Tokenizer-zRPC=%s, LLM=%s [%s])\n",
		listenAddr, cfg.MasterAddr, cfg.SlaveAddr, cfg.EmbeddingAddr, cfg.TokenizerAddr, llmCfg.BaseURL, llmCfg.DefaultModel)
	srv := &http.Server{
		Addr:              listenAddr,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("hyperkv-api 异常退出: %v", err)
	}
}
