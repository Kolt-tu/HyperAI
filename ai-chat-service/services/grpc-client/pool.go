package grpc_client

import (
	"ai-chat-service/pkg/log"
	"sync"

	"google.golang.org/grpc"
	"google.golang.org/grpc/connectivity"
	"google.golang.org/grpc/credentials/insecure"
)

type ClientPool interface {
	Get() *grpc.ClientConn
	Put(*grpc.ClientConn)
}

type clientPool struct {
	pool sync.Pool
}

func NewPool(target string, opts ...grpc.DialOption) ClientPool {
	if len(opts) == 0 {
		opts = []grpc.DialOption{grpc.WithTransportCredentials(insecure.NewCredentials())}
	}
	return &clientPool{
		pool: sync.Pool{
			New: func() any {
				conn, err := grpc.NewClient(target, opts...)
				if err != nil {
					log.Error("创建 gRPC 连接失败: ", err)
					return nil
				}
				return conn
			},
		},
	}
}

func (c *clientPool) Get() *grpc.ClientConn {
	conn, _ := c.pool.Get().(*grpc.ClientConn)
	if conn == nil || conn.GetState() == connectivity.Shutdown || conn.GetState() == connectivity.TransientFailure {
		if conn != nil {
			_ = conn.Close()
		}
		conn, _ = c.pool.New().(*grpc.ClientConn)
	}
	return conn
}

func (c *clientPool) Put(conn *grpc.ClientConn) {
	if conn == nil {
		return
	}
	if conn.GetState() == connectivity.Shutdown || conn.GetState() == connectivity.TransientFailure {
		_ = conn.Close()
		return
	}
	c.pool.Put(conn)
}
