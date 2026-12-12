package resp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// ErrNil 表示 HyperKV 中不存在对应 Key（RESP2 $-1\r\n）
var ErrNil = errors.New("hyperkv: nil")

const (
	defaultOpTimeout       = 5 * time.Second
	kvIdleCheckInterval    = 20 * time.Second
	kvIdlePingTimeout      = 300 * time.Millisecond
	kvDefaultMaxIdleConns  = 32
	kvDefaultMaxActiveConn = 64
)

// VectorMatch 表示 HyperKV 原生 VSEARCH 返回的单条相似向量结果
type VectorMatch struct {
	Key   string
	Score float32
}

// Client 是面向自研 C 语言 HyperKV 的零依赖标准库 RESP2 长连接客户端
type Client struct {
	addr     string
	conn     net.Conn
	r        *bufio.Reader
	lastUsed time.Time
	broken   bool
}

// Dial 建立到 HyperKV（Master 或 Slave）的 TCP 长连接
func Dial(addr string) (*Client, error) {
	conn, err := net.DialTimeout("tcp", addr, defaultOpTimeout)
	if err != nil {
		return nil, err
	}
	return &Client{
		addr:     addr,
		conn:     conn,
		r:        bufio.NewReaderSize(conn, 32*1024),
		lastUsed: time.Now(),
	}, nil
}

// Close 关闭底层 TCP 连接
func (c *Client) Close() error {
	if c == nil || c.conn == nil {
		return nil
	}
	err := c.conn.Close()
	c.conn = nil
	return err
}

func (c *Client) applyDeadline(ctx context.Context) {
	if ctx != nil {
		if dl, ok := ctx.Deadline(); ok {
			_ = c.conn.SetDeadline(dl)
			return
		}
	}
	_ = c.conn.SetDeadline(time.Now().Add(defaultOpTimeout))
}

func (c *Client) writeCmd(ctx context.Context, args ...string) error {
	if c == nil || c.conn == nil {
		return errors.New("hyperkv: connection closed")
	}
	c.applyDeadline(ctx)

	var buf bytes.Buffer
	buf.WriteString("*")
	buf.WriteString(strconv.Itoa(len(args)))
	buf.WriteString("\r\n")
	for _, arg := range args {
		buf.WriteString("$")
		buf.WriteString(strconv.Itoa(len(arg)))
		buf.WriteString("\r\n")
		buf.WriteString(arg)
		buf.WriteString("\r\n")
	}
	_, err := c.conn.Write(buf.Bytes())
	return err
}

func (c *Client) do(ctx context.Context, args ...string) (string, error) {
	if err := c.writeCmd(ctx, args...); err != nil {
		c.broken = true
		return "", err
	}
	val, err := c.readScalarReply()
	if err != nil {
		if err != ErrNil && !strings.HasPrefix(err.Error(), "hyperkv: ERR") {
			c.broken = true
		}
		return "", err
	}
	c.lastUsed = time.Now()
	return val, nil
}

func (c *Client) readScalarReply() (string, error) {
	line, err := c.r.ReadString('\n')
	if err != nil {
		return "", err
	}
	if len(line) < 3 || !strings.HasSuffix(line, "\r\n") {
		return "", fmt.Errorf("hyperkv: invalid RESP line: %q", line)
	}
	prefix := line[0]
	payload := line[1 : len(line)-2]

	switch prefix {
	case '+':
		return payload, nil
	case '-':
		return "", errors.New("hyperkv: " + payload)
	case ':':
		return payload, nil
	case '$':
		n, err := strconv.Atoi(payload)
		if err != nil {
			return "", fmt.Errorf("hyperkv: invalid bulk length %q: %w", payload, err)
		}
		if n < 0 {
			return "", ErrNil
		}
		data := make([]byte, n+2)
		if _, err := io.ReadFull(c.r, data); err != nil {
			return "", err
		}
		return string(data[:n]), nil
	default:
		return "", fmt.Errorf("hyperkv: unsupported RESP prefix %q", prefix)
	}
}

func (c *Client) doArray(ctx context.Context, args ...string) ([]string, error) {
	if err := c.writeCmd(ctx, args...); err != nil {
		c.broken = true
		return nil, err
	}
	line, err := c.r.ReadString('\n')
	if err != nil {
		c.broken = true
		return nil, err
	}
	if len(line) < 3 || !strings.HasSuffix(line, "\r\n") {
		c.broken = true
		return nil, fmt.Errorf("hyperkv: invalid RESP array line: %q", line)
	}
	prefix := line[0]
	payload := line[1 : len(line)-2]
	if prefix == '-' {
		c.lastUsed = time.Now()
		return nil, errors.New("hyperkv: " + payload)
	}
	if prefix != '*' {
		c.broken = true
		return nil, fmt.Errorf("hyperkv: expected array reply, got %q", prefix)
	}
	count, err := strconv.Atoi(payload)
	if err != nil {
		c.broken = true
		return nil, fmt.Errorf("hyperkv: invalid array count %q: %w", payload, err)
	}
	if count <= 0 {
		c.lastUsed = time.Now()
		return nil, nil
	}
	items := make([]string, 0, count)
	for i := 0; i < count; i++ {
		val, err := c.readScalarReply()
		if err != nil {
			c.broken = true
			return nil, err
		}
		items = append(items, val)
	}
	c.lastUsed = time.Now()
	return items, nil
}

func (c *Client) Ping(ctx context.Context) error {
	_, err := c.do(ctx, "PING")
	return err
}

func (c *Client) Get(ctx context.Context, key string) (string, error) {
	return c.do(ctx, "GET", key)
}

func (c *Client) Set(ctx context.Context, key, value string) error {
	_, err := c.do(ctx, "SET", key, value)
	return err
}

func (c *Client) SetEx(ctx context.Context, key, value string, ttlSeconds int) error {
	if ttlSeconds <= 0 {
		return c.Set(ctx, key, value)
	}
	_, err := c.do(ctx, "SETEX", key, strconv.Itoa(ttlSeconds), value)
	return err
}

func (c *Client) IncrBy(ctx context.Context, key string, delta int64) (int64, error) {
	res, err := c.do(ctx, "INCRBY", key, strconv.FormatInt(delta, 10))
	if err != nil {
		return 0, err
	}
	return strconv.ParseInt(res, 10, 64)
}

// encodeVectorBin 将 float32 向量编码为 "F32\0" + 小端原始字节流（RESP2 二进制安全传输）
func encodeVectorBin(vec []float32) string {
	buf := make([]byte, 4+len(vec)*4)
	buf[0], buf[1], buf[2], buf[3] = 'F', '3', '2', 0
	for i, v := range vec {
		binary.LittleEndian.PutUint32(buf[4+i*4:], math.Float32bits(v))
	}
	return string(buf)
}

func (c *Client) VSet(ctx context.Context, key string, vec []float32) error {
	if len(vec) == 0 {
		return errors.New("hyperkv: empty vector")
	}
	_, err := c.do(ctx, "VSET", key, encodeVectorBin(vec))
	return err
}

func (c *Client) VSearch(ctx context.Context, topK int, minScore float32, vec []float32) ([]VectorMatch, error) {
	if len(vec) == 0 {
		return nil, nil
	}
	items, err := c.doArray(ctx,
		"VSEARCH",
		strconv.Itoa(topK),
		strconv.FormatFloat(float64(minScore), 'f', 4, 32),
		encodeVectorBin(vec),
	)
	if err != nil {
		return nil, err
	}
	matches := make([]VectorMatch, 0, len(items)/2)
	for i := 0; i+1 < len(items); i += 2 {
		sc, err := strconv.ParseFloat(items[i+1], 32)
		if err != nil {
			continue
		}
		matches = append(matches, VectorMatch{
			Key:   items[i],
			Score: float32(sc),
		})
	}
	return matches, nil
}

func (c *Client) VDel(ctx context.Context, key string) (int64, error) {
	res, err := c.do(ctx, "VDEL", key)
	if err != nil {
		return 0, err
	}
	return strconv.ParseInt(res, 10, 64)
}

func (c *Client) VSize(ctx context.Context) (int64, error) {
	res, err := c.do(ctx, "VSIZE")
	if err != nil {
		return 0, err
	}
	return strconv.ParseInt(res, 10, 64)
}

// Pool 基于有界 channel + 信号量复用面向 HyperKV 节点的长连接池，限制最大空闲与并发连接数
type Pool struct {
	addr   string
	conns  chan *Client
	sem    chan struct{}
	closed atomic.Bool
}

// NewPool 创建指定节点地址的 RESP2 长连接池
func NewPool(addr string) *Pool {
	return &Pool{
		addr:  strings.TrimSpace(addr),
		conns: make(chan *Client, kvDefaultMaxIdleConns),
		sem:   make(chan struct{}, kvDefaultMaxActiveConn),
	}
}

// Close 关闭连接池并排空释放所有空闲长连接
func (p *Pool) Close() {
	if p == nil || !p.closed.CompareAndSwap(false, true) {
		return
	}
	for {
		select {
		case c := <-p.conns:
			_ = c.Close()
		default:
			return
		}
	}
}

func (p *Pool) Addr() string {
	return p.addr
}

func (p *Pool) dialOrNil() *Client {
	if p.addr == "" {
		return nil
	}
	c, err := Dial(p.addr)
	if err != nil {
		return nil
	}
	return c
}

func (p *Pool) Get(ctx context.Context) *Client {
	if p == nil || p.addr == "" || p.closed.Load() {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	select {
	case p.sem <- struct{}{}:
	case <-ctx.Done():
		return nil
	}

	for {
		select {
		case client := <-p.conns:
			if client == nil || client.broken || client.conn == nil {
				if client != nil {
					_ = client.Close()
				}
				continue
			}
			if time.Since(client.lastUsed) <= kvIdleCheckInterval {
				return client
			}
			pingCtx, cancel := context.WithTimeout(ctx, kvIdlePingTimeout)
			err := client.Ping(pingCtx)
			cancel()
			if err == nil {
				return client
			}
			_ = client.Close()
		default:
			c := p.dialOrNil()
			if c == nil {
				<-p.sem
				return nil
			}
			return c
		}
	}
}

func (p *Pool) Put(client *Client) {
	if client == nil {
		return
	}
	if p != nil {
		defer func() {
			<-p.sem
		}()
	}
	if p == nil || p.closed.Load() || client.broken || client.conn == nil {
		_ = client.Close()
		return
	}
	select {
	case p.conns <- client:
	default:
		_ = client.Close()
	}
}
