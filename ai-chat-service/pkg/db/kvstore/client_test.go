package kvstore

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"math"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// 启动进程内微型 HyperKV RESP2 Mock 服务端，验证 PING/GET/SET/SETEX/INCRBY/VSET/VSEARCH/VSIZE
func startMockHyperKVServer(t *testing.T) (string, func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen failed: %v", err)
	}
	var mu sync.Mutex
	store := map[string]string{}
	vecs := map[string][]float64{}

	parseCSV := func(s string) []float64 {
		parts := strings.Split(s, ",")
		out := make([]float64, 0, len(parts))
		var sumSq float64
		for _, p := range parts {
			v, _ := strconv.ParseFloat(strings.TrimSpace(p), 64)
			out = append(out, v)
			sumSq += v * v
		}
		if sumSq > 1e-12 {
			norm := math.Sqrt(sumSq)
			for i := range out {
				out[i] /= norm
			}
		}
		return out
	}

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				r := bufio.NewReader(c)
				for {
					line, err := r.ReadString('\n')
					if err != nil {
						return
					}
					if !strings.HasPrefix(line, "*") {
						return
					}
					n, _ := strconv.Atoi(strings.TrimSpace(line[1:]))
					args := make([]string, 0, n)
					for i := 0; i < n; i++ {
						hdr, err := r.ReadString('\n')
						if err != nil {
							return
						}
						sz, _ := strconv.Atoi(strings.TrimSpace(hdr[1:]))
						buf := make([]byte, sz+2)
						if _, err := io.ReadFull(r, buf); err != nil {
							return
						}
						args = append(args, string(buf[:sz]))
					}
					cmd := strings.ToUpper(args[0])
					switch cmd {
					case "PING":
						_, _ = c.Write([]byte("+PONG\r\n"))
					case "SET":
						mu.Lock()
						store[args[1]] = args[2]
						mu.Unlock()
						_, _ = c.Write([]byte("+OK\r\n"))
					case "SETEX":
						mu.Lock()
						store[args[1]] = args[3]
						mu.Unlock()
						_, _ = c.Write([]byte("+OK\r\n"))
					case "GET":
						mu.Lock()
						val, ok := store[args[1]]
						mu.Unlock()
						if !ok {
							_, _ = c.Write([]byte("$-1\r\n"))
						} else {
							_, _ = fmt.Fprintf(c, "$%d\r\n%s\r\n", len(val), val)
						}
					case "INCRBY":
						delta, _ := strconv.ParseInt(args[2], 10, 64)
						mu.Lock()
						cur, _ := strconv.ParseInt(store[args[1]], 10, 64)
						cur += delta
						store[args[1]] = strconv.FormatInt(cur, 10)
						mu.Unlock()
						_, _ = fmt.Fprintf(c, ":%d\r\n", cur)
					case "VSET":
						mu.Lock()
						vecs[args[1]] = parseCSV(args[2])
						mu.Unlock()
						_, _ = c.Write([]byte("+OK\r\n"))
					case "VSIZE":
						mu.Lock()
						sz := len(vecs)
						mu.Unlock()
						_, _ = fmt.Fprintf(c, ":%d\r\n", sz)
					case "VSEARCH":
						minScore, _ := strconv.ParseFloat(args[2], 64)
						qv := parseCSV(args[3])
						bestK := ""
						bestS := -1.0
						mu.Lock()
						for k, v := range vecs {
							dot := 0.0
							for i := range qv {
								dot += qv[i] * v[i]
							}
							if dot >= minScore && dot > bestS {
								bestS = dot
								bestK = k
							}
						}
						mu.Unlock()
						if bestK == "" {
							_, _ = c.Write([]byte("*0\r\n"))
						} else {
							sc := fmt.Sprintf("%.6f", bestS)
							_, _ = fmt.Fprintf(c, "*2\r\n$%d\r\n%s\r\n$%d\r\n%s\r\n", len(bestK), bestK, len(sc), sc)
						}
					default:
						_, _ = c.Write([]byte("-ERR unknown command\r\n"))
					}
				}
			}(conn)
		}
	}()

	return ln.Addr().String(), func() { _ = ln.Close() }
}

func TestHyperKVRESP2RoundTrip(t *testing.T) {
	addr, stop := startMockHyperKVServer(t)
	defer stop()

	client, err := Dial(addr)
	if err != nil {
		t.Fatalf("Dial failed: %v", err)
	}
	defer client.Close()

	ctx := context.Background()
	if err := client.Ping(ctx); err != nil {
		t.Fatalf("Ping failed: %v", err)
	}
	if _, err := client.Get(ctx, "qa:missing"); err != ErrNil {
		t.Fatalf("expected ErrNil, got %v", err)
	}

	want := "你好！这是包含\r\n换行与中文的回答。"
	if err := client.Set(ctx, "qa:你好", want); err != nil {
		t.Fatalf("Set failed: %v", err)
	}
	got, err := client.Get(ctx, "qa:你好")
	if err != nil || got != want {
		t.Fatalf("Get mismatch: got=%q err=%v", got, err)
	}

	if err := client.SetEx(ctx, "ai_chat_service_ctx1", `{"role":"user","content":"hi"}`, 1800); err != nil {
		t.Fatalf("SetEx failed: %v", err)
	}

	v1, err := client.IncrBy(ctx, "stats:tokens_saved", 320)
	if err != nil || v1 != 320 {
		t.Fatalf("IncrBy1 mismatch: v=%d err=%v", v1, err)
	}
	v2, err := client.IncrBy(ctx, "stats:tokens_saved", 180)
	if err != nil || v2 != 500 {
		t.Fatalf("IncrBy2 mismatch: v=%d err=%v", v2, err)
	}

	if err := client.VSet(ctx, "sem:rbtree", []float32{1, 0, 0, 0}); err != nil {
		t.Fatalf("VSet failed: %v", err)
	}
	if err := client.VSet(ctx, "sem:other", []float32{0, 1, 0, 0}); err != nil {
		t.Fatalf("VSet2 failed: %v", err)
	}
	sz, err := client.VSize(ctx)
	if err != nil || sz != 2 {
		t.Fatalf("VSize mismatch: sz=%d err=%v", sz, err)
	}
	matches, err := client.VSearch(ctx, 1, 0.85, []float32{0.96, 0.28, 0, 0})
	if err != nil || len(matches) != 1 || matches[0].Key != "sem:rbtree" || matches[0].Score < 0.95 {
		t.Fatalf("VSearch unexpected result: matches=%+v err=%v", matches, err)
	}
}
