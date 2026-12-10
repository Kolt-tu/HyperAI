package llm

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestChatStreamIdleTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		if f, ok := w.(http.Flusher); ok {
			_, _ = fmt.Fprint(w, "data: {\"id\":\"1\",\"model\":\"deepseek-chat\",\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n\n")
			f.Flush()
		}
		// 保持连接挂起直至客户端上下文取消超时
		<-r.Context().Done()
	}))
	defer srv.Close()

	client, err := NewClient(Config{
		APIKey:                   "sk-test",
		BaseURL:                  srv.URL + "/v1",
		DefaultModel:             "deepseek-chat",
		DefaultStreamIdleTimeout: 1,
	})
	if err != nil {
		t.Fatalf("NewClient failed: %v", err)
	}

	var got strings.Builder
	start := time.Now()
	err = client.ChatStream(context.Background(), &ChatRequest{
		Messages: []Message{{Role: "user", Content: "hello"}},
	}, func(chunk StreamChunk) error {
		got.WriteString(chunk.Delta)
		return nil
	})
	elapsed := time.Since(start)

	if err == nil || !strings.Contains(err.Error(), "idle timeout") {
		t.Fatalf("expected idle timeout error, got: %v", err)
	}
	if got.String() != "hi" {
		t.Fatalf("expected initial delta 'hi', got %q", got.String())
	}
	if elapsed < 800*time.Millisecond || elapsed > 3*time.Second {
		t.Fatalf("unexpected idle timeout elapsed: %v", elapsed)
	}
}
