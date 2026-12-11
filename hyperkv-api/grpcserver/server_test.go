package grpcserver

import (
	"context"
	"hyperkv-api/cache"
	"hyperkv-api/llm"
	pb "hyperkv-api/proto"
	"io"
	"net"
	"strings"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/health"
	"google.golang.org/grpc/health/grpc_health_v1"
)

type mockCache struct{}

func (m *mockCache) LookupCache(_ context.Context, query string, _, _ bool, _ float32) (*cache.LookupResult, error) {
	return &cache.LookupResult{
		Hit:        true,
		Similarity: 1.0,
		QA:         &cache.CachedQA{Question: query, Answer: "cached-ok", TotalTokens: 42},
	}, nil
}
func (m *mockCache) SaveQAWithVector(_ context.Context, _ *cache.CachedQA, _ []float32, _ bool) error {
	return nil
}
func (m *mockCache) GetTokens(_ context.Context, _, _, _, _ string) (int, error) {
	return 19, nil
}
func (m *mockCache) GetContext(_ context.Context, key string) (string, bool, error) {
	return "ctx:" + key, true, nil
}
func (m *mockCache) SetContext(_ context.Context, _, _ string, _ int) error { return nil }
func (m *mockCache) SaveChatRecord(_ context.Context, _ *cache.ChatRecord) (int64, error) {
	return 7, nil
}
func (m *mockCache) RecordCacheHit(_ context.Context, _ bool, _ int) error { return nil }
func (m *mockCache) RecordLLMUsage(_ context.Context, _ int) error         { return nil }
func (m *mockCache) GetStats(_ context.Context) (*cache.StatsSnapshot, error) {
	return &cache.StatsSnapshot{Product: "HyperAI", Engine: "HyperKV (Master-Slave)", TokensSaved: 100}, nil
}

type mockLLM struct{}

func (m *mockLLM) Chat(_ context.Context, req *llm.ChatRequest) (*llm.ChatResponse, error) {
	return &llm.ChatResponse{ID: "id-1", Model: req.Model, Content: "hello", FinishReason: "stop"}, nil
}
func (m *mockLLM) ChatStream(_ context.Context, _ *llm.ChatRequest, onChunk func(llm.StreamChunk) error) error {
	for _, s := range []string{"A", "B", "C"} {
		if err := onChunk(llm.StreamChunk{ID: "s1", Delta: s}); err != nil {
			return err
		}
	}
	return onChunk(llm.StreamChunk{ID: "s1", FinishReason: "stop", Usage: &llm.Usage{TotalTokens: 12}})
}

func TestGRPCServerUnaryStreamAndHealth(t *testing.T) {
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer lis.Close()

	srv := grpc.NewServer()
	pb.RegisterHyperKVServiceServer(srv, NewServer(&mockCache{}, &mockLLM{}))
	hs := health.NewServer()
	hs.SetServingStatus("", grpc_health_v1.HealthCheckResponse_SERVING)
	grpc_health_v1.RegisterHealthServer(srv, hs)
	go func() { _ = srv.Serve(lis) }()
	defer srv.Stop()

	conn, err := grpc.NewClient(lis.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	hc := grpc_health_v1.NewHealthClient(conn)
	hr, err := hc.Check(context.Background(), &grpc_health_v1.HealthCheckRequest{})
	if err != nil || hr.GetStatus() != grpc_health_v1.HealthCheckResponse_SERVING {
		t.Fatalf("health check failed: %v, %v", hr, err)
	}

	client := pb.NewHyperKVServiceClient(conn)
	tokRes, err := client.GetTokens(context.Background(), &pb.GetTokensRequest{Role: "user", Content: "hi"})
	if err != nil || tokRes.GetNumTokens() != 19 {
		t.Fatalf("GetTokens failed: %v, %v", tokRes, err)
	}

	lookRes, err := client.LookupCache(context.Background(), &pb.LookupCacheRequest{Query: "q", EnableCache: true})
	if err != nil || !lookRes.GetHit() || lookRes.GetQa().GetAnswer() != "cached-ok" {
		t.Fatalf("LookupCache failed: %v, %v", lookRes, err)
	}

	stream, err := client.ChatCompletionStream(context.Background(), &pb.LLMChatRequest{
		Model:    "deepseek-chat",
		Messages: []*pb.LLMMessage{{Role: "user", Content: "hi"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	var got strings.Builder
	var totalTok int32
	for {
		chunk, err := stream.Recv()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("Recv failed: %v", err)
		}
		got.WriteString(chunk.GetDelta())
		if chunk.GetUsage() != nil {
			totalTok = chunk.GetUsage().GetTotalTokens()
		}
	}
	if got.String() != "ABC" || totalTok != 12 {
		t.Fatalf("unexpected stream output: got=%q totalTok=%d", got.String(), totalTok)
	}
}
