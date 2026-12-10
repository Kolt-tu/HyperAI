package zrpc

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"hash/crc32"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestFrameHeaderMatchesCWireFormat(t *testing.T) {
	payload := []byte(`{"method":"sayhello","callerid":1}`)
	var buf bytes.Buffer
	if err := WriteFrame(&buf, payload); err != nil {
		t.Fatalf("WriteFrame error: %v", err)
	}
	raw := buf.Bytes()
	if len(raw) != HeaderSize+len(payload) {
		t.Fatalf("unexpected frame length: %d", len(raw))
	}
	gotCRC := binary.LittleEndian.Uint32(raw[0:4])
	gotLen := binary.LittleEndian.Uint16(raw[4:6])
	if gotCRC != crc32.ChecksumIEEE(payload) {
		t.Fatalf("crc32 mismatch: got=%#x want=%#x", gotCRC, crc32.ChecksumIEEE(payload))
	}
	if int(gotLen) != len(payload) {
		t.Fatalf("length mismatch: got=%d want=%d", gotLen, len(payload))
	}

	decoded, err := ReadFrame(&buf)
	if err != nil {
		t.Fatalf("ReadFrame error: %v", err)
	}
	if !bytes.Equal(decoded, payload) {
		t.Fatalf("payload mismatch: %s", string(decoded))
	}
}

func TestLargeFrameAndCRCTamper(t *testing.T) {
	large := bytes.Repeat([]byte("a"), 70000)
	var buf bytes.Buffer
	if err := WriteFrame(&buf, large); err != nil {
		t.Fatalf("WriteFrame large error: %v", err)
	}
	decoded, err := ReadFrame(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatalf("ReadFrame large error: %v", err)
	}
	if !bytes.Equal(decoded, large) {
		t.Fatal("large payload mismatch")
	}

	corrupted := append([]byte(nil), buf.Bytes()...)
	corrupted[len(corrupted)-1] ^= 0xFF
	if _, err := ReadFrame(bytes.NewReader(corrupted)); err == nil || !strings.Contains(err.Error(), "crc32 mismatch") {
		t.Fatalf("expected crc32 mismatch error, got: %v", err)
	}
}

func TestUnaryStreamAndAuth(t *testing.T) {
	type reqMsg struct {
		Text string `json:"text"`
	}
	type rspMsg struct {
		Echo string `json:"echo"`
	}

	srv := NewServer(func(tok string) error {
		if strings.TrimPrefix(tok, "Bearer ") != "secret-token" {
			return io.ErrUnexpectedEOF
		}
		return nil
	})
	srv.RegisterUnary("Echo", func(ctx context.Context, raw json.RawMessage) (any, error) {
		var in reqMsg
		if err := json.Unmarshal(raw, &in); err != nil {
			return nil, err
		}
		return rspMsg{Echo: in.Text}, nil
	})
	srv.RegisterStream("StreamEcho", func(raw json.RawMessage, stream *ServerStream) error {
		var in reqMsg
		if err := json.Unmarshal(raw, &in); err != nil {
			return err
		}
		for _, ch := range []string{"A", "B", "C"} {
			if err := stream.Send(rspMsg{Echo: in.Text + ":" + ch}); err != nil {
				return err
			}
		}
		return nil
	})

	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer lis.Close()
	go func() { _ = srv.Serve(lis) }()

	pool := NewPool(lis.Addr().String())

	// 1. Health 无需 token
	var h map[string]string
	if err := pool.Call(context.Background(), "Health", "", nil, &h); err != nil || h["status"] != "SERVING" {
		t.Fatalf("Health failed: %v, %v", h, err)
	}

	// 2. 鉴权拒绝
	var out rspMsg
	if err := pool.Call(context.Background(), "Echo", "Bearer wrong", reqMsg{Text: "hi"}, &out); err == nil {
		t.Fatal("expected auth error with wrong token")
	}

	// 3. Unary 成功复用长连接
	for _, msg := range []string{"hello", "zrpc"} {
		if err := pool.Call(context.Background(), "Echo", "Bearer secret-token", reqMsg{Text: msg}, &out); err != nil {
			t.Fatalf("Echo failed: %v", err)
		}
		if out.Echo != msg {
			t.Fatalf("unexpected echo: %q", out.Echo)
		}
	}

	// 4. Server-Streaming 接收与 EOF
	cs, err := OpenStream(context.Background(), lis.Addr().String(), "StreamEcho", "Bearer secret-token", reqMsg{Text: "k"})
	if err != nil {
		t.Fatalf("OpenStream failed: %v", err)
	}
	defer cs.Close()

	var got []string
	for {
		var item rspMsg
		err := cs.Recv(&item)
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("Recv failed: %v", err)
		}
		got = append(got, item.Echo)
	}
	if strings.Join(got, ",") != "k:A,k:B,k:C" {
		t.Fatalf("unexpected stream output: %v", got)
	}
	pool.Close()
}

func TestPoolBoundedConcurrencyAndIdlePingTimeout(t *testing.T) {
	srv := NewServer(nil)
	srv.RegisterUnary("Ping", func(ctx context.Context, raw json.RawMessage) (any, error) {
		return map[string]bool{"ok": true}, nil
	})
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer lis.Close()
	go func() { _ = srv.Serve(lis) }()

	pool := NewPool(lis.Addr().String())
	defer pool.Close()

	// 1. 验证并发复用不超信号量上限（20 协程并发调用）
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var res map[string]bool
			if err := pool.Call(context.Background(), "Ping", "", nil, &res); err != nil || !res["ok"] {
				t.Errorf("concurrent Ping failed: %v, %v", res, err)
			}
		}()
	}
	wg.Wait()
	if len(pool.sem) != 0 {
		t.Fatalf("semaphore leaked: len=%d", len(pool.sem))
	}

	// 2. 验证空闲检测使用调用方 ctx 超时，不会因对端静默卡死
	silentLis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer silentLis.Close()
	go func() {
		conn, acceptErr := silentLis.Accept()
		if acceptErr == nil {
			time.Sleep(2 * time.Second)
			_ = conn.Close()
		}
	}()

	silentConn, err := net.Dial("tcp", silentLis.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer silentConn.Close()

	p2 := NewPool(silentLis.Addr().String())
	defer p2.Close()
	// 注入一条伪造的过期空闲连接，测试 get(ctx) 会在 ctx 取消或超时内快速返回而非永久阻塞
	p2.conns <- &pooledConn{
		conn:     silentConn,
		r:        bufio.NewReaderSize(silentConn, 32*1024),
		lastUsed: time.Now().Add(-idlePingInterval - time.Second),
	}

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err = p2.get(ctx)
	if err == nil {
		t.Fatal("expected get to fail on silent peer timeout")
	}
	if time.Since(start) > 800*time.Millisecond {
		t.Fatalf("get took too long: %v", time.Since(start))
	}
	if len(p2.sem) != 0 {
		t.Fatalf("p2 semaphore leaked: len=%d", len(p2.sem))
	}
}
