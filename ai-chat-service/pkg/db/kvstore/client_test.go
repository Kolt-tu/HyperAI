package kvstore

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// 启动进程内微型 RESP2 Mock 服务端，用于验证自研 Client 的 PING / GET / SET / SETEX 协议编解码
func startMockRESPServer(t *testing.T) (string, func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen failed: %v", err)
	}
	var mu sync.Mutex
	store := map[string]string{}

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
					default:
						_, _ = c.Write([]byte("-ERR unknown command\r\n"))
					}
				}
			}(conn)
		}
	}()

	return ln.Addr().String(), func() { _ = ln.Close() }
}

func TestRESP2ClientRoundTrip(t *testing.T) {
	addr, stop := startMockRESPServer(t)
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
	gotCtx, err := client.Get(ctx, "ai_chat_service_ctx1")
	if err != nil || gotCtx != `{"role":"user","content":"hi"}` {
		t.Fatalf("SetEx/Get mismatch: got=%q err=%v", gotCtx, err)
	}
}
