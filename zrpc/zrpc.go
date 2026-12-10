package zrpc

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// HeaderSize 对齐 C 版 9.2-zrpc：4 字节 IEEE CRC32 + 2 字节长度（小端序）
	HeaderSize        = 6
	extLengthSentinel = uint16(0xFFFF)
	maxFrameSize      = 32 * 1024 * 1024
	defaultDialTimeout    = 5 * time.Second
	defaultUnaryTimeout   = 10 * time.Second
	idlePingInterval      = 20 * time.Second
	idlePingTimeout       = 300 * time.Millisecond
	defaultMaxIdleConns   = 32
	defaultMaxActiveConns = 64
)

// RequestEnvelope zRPC 请求信封（对齐 9.2-zrpc: method / params / callerid，扩展 token 鉴权）
type RequestEnvelope struct {
	Method   string          `json:"method"`
	Params   json.RawMessage `json:"params,omitempty"`
	CallerID uint64          `json:"callerid"`
	Token    string          `json:"token,omitempty"`
}

// ResponseEnvelope zRPC 响应信封（Unary 与 Server-Streaming 统一复用）
type ResponseEnvelope struct {
	Method   string          `json:"method"`
	Result   json.RawMessage `json:"result,omitempty"`
	Error    string          `json:"error,omitempty"`
	CallerID uint64          `json:"callerid"`
	Stream   bool            `json:"stream,omitempty"`
	EOF      bool            `json:"eof,omitempty"`
}

// WriteFrame 按 9.2-zrpc 帧格式写入数据：
// - payload < 65535B：严格输出 [CRC32(u32_le)][Length(u16_le)][Payload]，与 C 版逐字节兼容；
// - payload >= 65535B：Length 字段填 0xFFFF 并追加 [ExtLength(u32_le)]。
func WriteFrame(w io.Writer, payload []byte) error {
	n := len(payload)
	if n > maxFrameSize {
		return fmt.Errorf("zrpc: payload too large (%d bytes)", n)
	}
	sum := crc32.ChecksumIEEE(payload)
	var hdr [10]byte
	binary.LittleEndian.PutUint32(hdr[0:4], sum)
	hdrLen := HeaderSize
	if n < int(extLengthSentinel) {
		binary.LittleEndian.PutUint16(hdr[4:6], uint16(n))
	} else {
		binary.LittleEndian.PutUint16(hdr[4:6], extLengthSentinel)
		binary.LittleEndian.PutUint32(hdr[6:10], uint32(n))
		hdrLen = 10
	}
	if _, err := w.Write(hdr[:hdrLen]); err != nil {
		return err
	}
	if n > 0 {
		if _, err := w.Write(payload); err != nil {
			return err
		}
	}
	return nil
}

// ReadFrame 读取并校验一帧 zRPC 数据（验证 IEEE CRC32）
func ReadFrame(r io.Reader) ([]byte, error) {
	var hdr [HeaderSize]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return nil, err
	}
	wantCRC := binary.LittleEndian.Uint32(hdr[0:4])
	shortLen := binary.LittleEndian.Uint16(hdr[4:6])

	payloadLen := uint32(shortLen)
	if shortLen == extLengthSentinel {
		var ext [4]byte
		if _, err := io.ReadFull(r, ext[:]); err != nil {
			return nil, err
		}
		payloadLen = binary.LittleEndian.Uint32(ext[:])
	}
	if payloadLen > maxFrameSize {
		return nil, fmt.Errorf("zrpc: invalid frame length %d", payloadLen)
	}

	payload := make([]byte, payloadLen)
	if payloadLen > 0 {
		if _, err := io.ReadFull(r, payload); err != nil {
			return nil, err
		}
	}
	if gotCRC := crc32.ChecksumIEEE(payload); gotCRC != wantCRC {
		return nil, fmt.Errorf("zrpc: crc32 mismatch (want=0x%08x got=0x%08x)", wantCRC, gotCRC)
	}
	return payload, nil
}

// ==============================================================================
// 服务端实现（支持 Unary、Server-Streaming、Bearer Token 鉴权与 Health 检查）
// ==============================================================================

type UnaryHandler func(ctx context.Context, rawParams json.RawMessage) (any, error)
type StreamHandler func(rawParams json.RawMessage, stream *ServerStream) error

// ServerStream 表示一条 zRPC 服务端下行流
type ServerStream struct {
	ctx      context.Context
	conn     net.Conn
	method   string
	callerID uint64
	mu       sync.Mutex
}

func (s *ServerStream) Context() context.Context {
	return s.ctx
}

func (s *ServerStream) sendEnvelope(env *ResponseEnvelope) error {
	bts, err := json.Marshal(env)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return WriteFrame(s.conn, bts)
}

func (s *ServerStream) Send(v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return s.sendEnvelope(&ResponseEnvelope{
		Method:   s.method,
		Result:   raw,
		CallerID: s.callerID,
		Stream:   true,
	})
}

type Server struct {
	authFn  func(token string) error
	unaries map[string]UnaryHandler
	streams map[string]StreamHandler
}

func NewServer(authFn func(token string) error) *Server {
	s := &Server{
		authFn:  authFn,
		unaries: make(map[string]UnaryHandler),
		streams: make(map[string]StreamHandler),
	}
	s.RegisterUnary("Health", func(ctx context.Context, _ json.RawMessage) (any, error) {
		return map[string]string{"status": "SERVING"}, nil
	})
	return s
}

func (s *Server) RegisterUnary(method string, fn UnaryHandler) {
	s.unaries[method] = fn
}

func (s *Server) RegisterStream(method string, fn StreamHandler) {
	s.streams[method] = fn
}

func (s *Server) Serve(lis net.Listener) error {
	for {
		conn, err := lis.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return nil
			}
			return err
		}
		if tc, ok := conn.(*net.TCPConn); ok {
			_ = tc.SetNoDelay(true)
			_ = tc.SetKeepAlive(true)
			_ = tc.SetKeepAlivePeriod(30 * time.Second)
		}
		go s.handleConn(conn)
	}
}

func (s *Server) handleConn(conn net.Conn) {
	defer conn.Close()
	r := bufio.NewReaderSize(conn, 32*1024)

	for {
		payload, err := ReadFrame(r)
		if err != nil {
			return
		}
		var req RequestEnvelope
		if err := json.Unmarshal(payload, &req); err != nil {
			_ = writeErrorFrame(conn, "", 0, "invalid request envelope: "+err.Error(), false)
			return
		}

		if req.Method != "Health" && s.authFn != nil {
			if err := s.authFn(req.Token); err != nil {
				_, isStream := s.streams[req.Method]
				_ = writeErrorFrame(conn, req.Method, req.CallerID, err.Error(), isStream)
				if isStream {
					return
				}
				continue
			}
		}

		if unaryFn, ok := s.unaries[req.Method]; ok {
			res, callErr := unaryFn(context.Background(), req.Params)
			if callErr != nil {
				if err := writeErrorFrame(conn, req.Method, req.CallerID, callErr.Error(), false); err != nil {
					return
				}
				continue
			}
			rawRes, mErr := json.Marshal(res)
			if mErr != nil {
				if err := writeErrorFrame(conn, req.Method, req.CallerID, mErr.Error(), false); err != nil {
					return
				}
				continue
			}
			env := ResponseEnvelope{
				Method:   req.Method,
				Result:   rawRes,
				CallerID: req.CallerID,
			}
			bts, _ := json.Marshal(env)
			if err := WriteFrame(conn, bts); err != nil {
				return
			}
			continue
		}

		if streamFn, ok := s.streams[req.Method]; ok {
			streamCtx, cancel := context.WithCancel(context.Background())
			// 监听客户端连接断开，实现流式级联取消
			watchDone := make(chan struct{})
			go func() {
				defer close(watchDone)
				var buf [1]byte
				_, _ = r.Read(buf[:])
				cancel()
			}()

			ss := &ServerStream{
				ctx:      streamCtx,
				conn:     conn,
				method:   req.Method,
				callerID: req.CallerID,
			}
			callErr := streamFn(req.Params, ss)
			cancel()
			if callErr != nil {
				_ = ss.sendEnvelope(&ResponseEnvelope{
					Method:   req.Method,
					Error:    callErr.Error(),
					CallerID: req.CallerID,
					Stream:   true,
				})
			} else {
				_ = ss.sendEnvelope(&ResponseEnvelope{
					Method:   req.Method,
					CallerID: req.CallerID,
					Stream:   true,
					EOF:      true,
				})
			}
			_ = conn.Close()
			<-watchDone
			return
		}

		_ = writeErrorFrame(conn, req.Method, req.CallerID, "unknown zrpc method: "+req.Method, false)
	}
}

func writeErrorFrame(w io.Writer, method string, callerID uint64, errMsg string, isStream bool) error {
	env := ResponseEnvelope{
		Method:   method,
		Error:    errMsg,
		CallerID: callerID,
		Stream:   isStream,
	}
	bts, _ := json.Marshal(env)
	return WriteFrame(w, bts)
}

// ==============================================================================
// 客户端连接池与流式客户端
// ==============================================================================

var globalCallerSeq atomic.Uint64

type pooledConn struct {
	conn     net.Conn
	r        *bufio.Reader
	lastUsed time.Time
	broken   bool
}

func (c *pooledConn) close() {
	if c != nil && c.conn != nil {
		_ = c.conn.Close()
		c.conn = nil
	}
}

// Pool 基于有界 channel + 信号量复用面向 zRPC 服务端的 TCP 长连接，限制最大空闲与并发连接数
type Pool struct {
	addr   string
	conns  chan *pooledConn
	sem    chan struct{}
	closed atomic.Bool
}

func NewPool(addr string) *Pool {
	return &Pool{
		addr:  strings.TrimSpace(addr),
		conns: make(chan *pooledConn, defaultMaxIdleConns),
		sem:   make(chan struct{}, defaultMaxActiveConns),
	}
}

// Close 关闭连接池并排空释放所有空闲长连接
func (p *Pool) Close() {
	if p == nil || !p.closed.CompareAndSwap(false, true) {
		return
	}
	for {
		select {
		case pc := <-p.conns:
			pc.close()
		default:
			return
		}
	}
}

func (p *Pool) dial(ctx context.Context) (*pooledConn, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	conn, err := (&net.Dialer{Timeout: defaultDialTimeout}).DialContext(ctx, "tcp", p.addr)
	if err != nil {
		return nil, err
	}
	if tc, ok := conn.(*net.TCPConn); ok {
		_ = tc.SetNoDelay(true)
	}
	return &pooledConn{
		conn:     conn,
		r:        bufio.NewReaderSize(conn, 32*1024),
		lastUsed: time.Now(),
	}, nil
}

func (p *Pool) get(ctx context.Context) (*pooledConn, error) {
	if p == nil || p.addr == "" {
		return nil, errors.New("zrpc: pool address is empty")
	}
	if p.closed.Load() {
		return nil, errors.New("zrpc: pool closed")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	select {
	case p.sem <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	for {
		select {
		case pc := <-p.conns:
			if pc == nil || pc.broken || pc.conn == nil {
				pc.close()
				continue
			}
			if time.Since(pc.lastUsed) <= idlePingInterval {
				return pc, nil
			}
			pingCtx, cancel := context.WithTimeout(ctx, idlePingTimeout)
			err := p.callOnConn(pingCtx, pc, "Health", "", nil, nil)
			cancel()
			if err == nil {
				return pc, nil
			}
			pc.close()
		default:
			pc, err := p.dial(ctx)
			if err != nil {
				<-p.sem
				return nil, err
			}
			return pc, nil
		}
	}
}

// put 归还连接（必须与成功的 get 一一配对以释放信号量配额）
func (p *Pool) put(pc *pooledConn) {
	if p == nil {
		return
	}
	defer func() {
		<-p.sem
	}()
	if p.closed.Load() || pc == nil || pc.broken || pc.conn == nil {
		pc.close()
		return
	}
	select {
	case p.conns <- pc:
	default:
		pc.close()
	}
}

func (p *Pool) callOnConn(ctx context.Context, pc *pooledConn, method, token string, params any, resultOut any) error {
	var rawParams json.RawMessage
	if params != nil {
		b, err := json.Marshal(params)
		if err != nil {
			return err
		}
		rawParams = b
	}
	cid := globalCallerSeq.Add(1)
	req := RequestEnvelope{
		Method:   method,
		Params:   rawParams,
		CallerID: cid,
		Token:    token,
	}
	reqBytes, err := json.Marshal(req)
	if err != nil {
		return err
	}

	if dl, ok := ctx.Deadline(); ok {
		_ = pc.conn.SetDeadline(dl)
	} else {
		_ = pc.conn.SetDeadline(time.Now().Add(defaultUnaryTimeout))
	}
	if err := WriteFrame(pc.conn, reqBytes); err != nil {
		pc.broken = true
		return err
	}
	rspBytes, err := ReadFrame(pc.r)
	if err != nil {
		pc.broken = true
		return err
	}
	pc.lastUsed = time.Now()

	var env ResponseEnvelope
	if err := json.Unmarshal(rspBytes, &env); err != nil {
		pc.broken = true
		return err
	}
	if env.Error != "" {
		return errors.New(env.Error)
	}
	if resultOut != nil && len(env.Result) > 0 {
		return json.Unmarshal(env.Result, resultOut)
	}
	return nil
}

// Call 发起一次 Unary zRPC 调用（断链自动重拨重试 1 次）
func (p *Pool) Call(ctx context.Context, method, token string, params any, resultOut any) error {
	if ctx == nil {
		ctx = context.Background()
	}
	pc, err := p.get(ctx)
	if err != nil {
		return err
	}
	active := pc
	defer func() {
		p.put(active)
	}()

	err = p.callOnConn(ctx, pc, method, token, params, resultOut)
	if err != nil && pc.broken {
		pc.close()
		active = nil
		pc2, dialErr := p.dial(ctx)
		if dialErr != nil {
			return dialErr
		}
		active = pc2
		return p.callOnConn(ctx, pc2, method, token, params, resultOut)
	}
	return err
}

// ClientStream 表示一条 zRPC 客户端接收流
type ClientStream struct {
	conn      net.Conn
	r         *bufio.Reader
	cancelCh  chan struct{}
	closeOnce sync.Once
}

// OpenStream 发起 Server-Streaming zRPC 请求；绑定 ctx 实现级联断开取消
func OpenStream(ctx context.Context, addr, method, token string, params any) (*ClientStream, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	conn, err := (&net.Dialer{Timeout: defaultDialTimeout}).DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}
	if tc, ok := conn.(*net.TCPConn); ok {
		_ = tc.SetNoDelay(true)
		_ = tc.SetKeepAlive(true)
	}

	var rawParams json.RawMessage
	if params != nil {
		b, err := json.Marshal(params)
		if err != nil {
			_ = conn.Close()
			return nil, err
		}
		rawParams = b
	}
	req := RequestEnvelope{
		Method:   method,
		Params:   rawParams,
		CallerID: globalCallerSeq.Add(1),
		Token:    token,
	}
	bts, err := json.Marshal(req)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	if err := WriteFrame(conn, bts); err != nil {
		_ = conn.Close()
		return nil, err
	}

	cs := &ClientStream{
		conn:     conn,
		r:        bufio.NewReaderSize(conn, 32*1024),
		cancelCh: make(chan struct{}),
	}
	go func() {
		select {
		case <-ctx.Done():
			_ = cs.Close()
		case <-cs.cancelCh:
		}
	}()
	return cs, nil
}

func (cs *ClientStream) Recv(out any) error {
	payload, err := ReadFrame(cs.r)
	if err != nil {
		return err
	}
	var env ResponseEnvelope
	if err := json.Unmarshal(payload, &env); err != nil {
		return err
	}
	if env.Error != "" {
		return errors.New(env.Error)
	}
	if env.EOF {
		return io.EOF
	}
	if out != nil && len(env.Result) > 0 {
		return json.Unmarshal(env.Result, out)
	}
	return nil
}

func (cs *ClientStream) Close() error {
	var err error
	cs.closeOnce.Do(func() {
		close(cs.cancelCh)
		if cs.conn != nil {
			err = cs.conn.Close()
		}
	})
	return err
}
