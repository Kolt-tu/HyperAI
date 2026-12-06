package kvstore

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"time"
)

// ErrNil 表示自研 kvstore 中不存在对应 Key（对应 RESP2 空响应 $-1\r\n）
var ErrNil = errors.New("kvstore: nil")

const defaultOpTimeout = 5 * time.Second

// Client 是面向自研 C 语言 kvstore 的零第三方依赖纯标准库 RESP2 长连接客户端
type Client struct {
	addr string
	conn net.Conn
	r    *bufio.Reader
}

// Dial 建立到自研 kvstore 的 TCP 长连接
func Dial(addr string) (*Client, error) {
	conn, err := net.DialTimeout("tcp", addr, defaultOpTimeout)
	if err != nil {
		return nil, err
	}
	return &Client{
		addr: addr,
		conn: conn,
		r:    bufio.NewReaderSize(conn, 16*1024),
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

// do 发送一条二进制安全的 RESP2 Array 命令并解析返回值
func (c *Client) do(ctx context.Context, args ...string) (string, error) {
	if c == nil || c.conn == nil {
		return "", errors.New("kvstore: connection closed")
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
	if _, err := c.conn.Write(buf.Bytes()); err != nil {
		return "", err
	}
	return c.readReply()
}

func (c *Client) readReply() (string, error) {
	line, err := c.r.ReadString('\n')
	if err != nil {
		return "", err
	}
	if len(line) < 3 || !strings.HasSuffix(line, "\r\n") {
		return "", fmt.Errorf("kvstore: invalid RESP line: %q", line)
	}
	prefix := line[0]
	payload := line[1 : len(line)-2]

	switch prefix {
	case '+': // Simple String: +OK / +PONG
		return payload, nil
	case '-': // Error: -ERR ...
		return "", errors.New("kvstore: " + payload)
	case ':': // Integer: :1 / :-1
		return payload, nil
	case '$': // Bulk String: $<len>\r\n<data>\r\n 或 $-1\r\n
		n, err := strconv.Atoi(payload)
		if err != nil {
			return "", fmt.Errorf("kvstore: invalid bulk length %q: %w", payload, err)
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
		return "", fmt.Errorf("kvstore: unsupported RESP prefix %q", prefix)
	}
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
