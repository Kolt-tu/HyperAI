package main

import (
	"encoding/json"
	"fmt"
	"hyperkv-api/cache"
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
	cfg := cache.Config{
		MasterAddr:        envOr("MASTER_ADDR", "kvstore:2000"),
		SlaveAddr:         envOr("SLAVE_ADDR", "kvstore-slave:2000"),
		EmbeddingAddr:     envOr("EMBEDDING_ADDR", "embedding:3003"),
		TokenizerURL:      envOr("TOKENIZER_URL", "http://tokenizer:3002"),
		SemanticThreshold: envFloat("SEMANTIC_THRESHOLD", 0.85),
	}

	store, err := cache.NewStore(cfg)
	if err != nil {
		log.Fatalf("初始化 hyperkv-api 存储编排器失败: %v", err)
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

	// POST /v1/cache/lookup （Slave L1 GET + ONNX zRPC Embed + Slave L2 VSEARCH）
	mux.HandleFunc("/v1/cache/lookup", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
			return
		}
		var req struct {
			Query             string  `json:"query"`
			EnableCache       bool    `json:"enable_cache"`
			EnableSemantic    bool    `json:"enable_semantic"`
			SemanticThreshold float32 `json:"semantic_threshold"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		res, err := store.LookupCache(r.Context(), req.Query, req.EnableCache, req.EnableSemantic, req.SemanticThreshold)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, res)
	})

	// POST /v1/cache/save （补全向量 -> Master SET + VSET -> 主从同步到 Slave）
	mux.HandleFunc("/v1/cache/save", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
			return
		}
		var req struct {
			SemKey         string          `json:"sem_key"`
			QA             *cache.CachedQA `json:"qa"`
			Vector         []float32       `json:"vector"`
			EnableSemantic bool            `json:"enable_semantic"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if err := store.SaveQAWithVector(r.Context(), req.SemKey, req.QA, req.Vector, req.EnableSemantic); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})

	// POST /v1/tokens （调用内部 tokenizer 服务）
	mux.HandleFunc("/v1/tokens", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
			return
		}
		var req struct {
			Role    string `json:"role"`
			Content string `json:"content"`
			Name    string `json:"name"`
			Model   string `json:"model"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		tokens, err := store.GetTokens(r.Context(), req.Role, req.Content, req.Name, req.Model)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]int{"num_tokens": tokens})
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

	// POST /v1/records （Master 写对话账本）
	mux.HandleFunc("/v1/records", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
			return
		}
		var rec cache.ChatRecord
		if err := json.NewDecoder(r.Body).Decode(&rec); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		id, err := store.SaveChatRecord(r.Context(), &rec)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]int64{"id": id})
	})

	// POST /v1/stats/hit （Master 原子累加缓存命中统计）
	mux.HandleFunc("/v1/stats/hit", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
			return
		}
		var req struct {
			IsSemantic  bool `json:"is_semantic"`
			SavedTokens int  `json:"saved_tokens"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if err := store.RecordCacheHit(r.Context(), req.IsSemantic, req.SavedTokens); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})

	// POST /v1/stats/llm （Master 原子累加 LLM 消耗统计）
	mux.HandleFunc("/v1/stats/llm", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
			return
		}
		var req struct {
			ConsumedTokens int `json:"consumed_tokens"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if err := store.RecordLLMUsage(r.Context(), req.ConsumedTokens); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})

	// GET /v1/stats （Slave 读统计快照）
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

	fmt.Printf("HyperKV-API (cache-system) 已启动: %s (写Master=%s, 读Slave=%s, ONNX-zRPC=%s, Tokenizer=%s)\n",
		listenAddr, cfg.MasterAddr, cfg.SlaveAddr, cfg.EmbeddingAddr, cfg.TokenizerURL)
	srv := &http.Server{
		Addr:              listenAddr,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("hyperkv-api 异常退出: %v", err)
	}
}
