package main

import (
	"flag"
	"fmt"
	"keywords-filter/filter-server/interceptor"
	"keywords-filter/filter-server/server"
	"keywords-filter/pkg/config"
	"keywords-filter/pkg/filter"
	"keywords-filter/pkg/log"
	"keywords-filter/proto"
	"net"

	"google.golang.org/grpc"
	"google.golang.org/grpc/health"
	"google.golang.org/grpc/health/grpc_health_v1"
)

var (
	configFile = flag.String("config", "dev.config.yaml", "YAML 配置文件路径")
	dictFile   = flag.String("dict", "configs/sensitive-dict.txt", "词库文件路径")
	formatDict = flag.Bool("format", false, "是否执行离线词库去重与英文空格补全")
)

func main() {
	flag.Parse()
	if *formatDict {
		if err := filter.OverwriteDict(*dictFile); err != nil {
			log.Fatal(err)
		}
		fmt.Println("词库格式化完成:", *dictFile)
		return
	}

	// 1. 加载 YAML 配置
	config.InitConfig(*configFile)
	cnf := config.GetConfig()

	// 2. 初始化轮转日志
	log.SetLevel(cnf.Log.Level)
	log.SetOutput(log.GetRotateWriter(cnf.Log.LogPath))
	log.SetPrintCaller(true)

	// 3. 加载 DFA 词库
	filter.InitFilter(*dictFile)
	svc := server.NewFilterService(filter.GetFilter())

	// 4. 监听端口并启动 gRPC 服务端（HTTP/2 + Protobuf + Bearer Metadata 鉴权 + Health v1）
	addr := fmt.Sprintf("%s:%d", cnf.Server.IP, cnf.Server.Port)
	lis, err := net.Listen("tcp", addr)
	if err != nil {
		log.Fatal(err)
	}
	s := grpc.NewServer(grpc.UnaryInterceptor(interceptor.UnaryAuth))
	proto.RegisterFilterServer(s, svc)

	hs := health.NewServer()
	hs.SetServingStatus("", grpc_health_v1.HealthCheckResponse_SERVING)
	grpc_health_v1.RegisterHealthServer(s, hs)

	fmt.Printf("keywords-filter gRPC 服务已启动，监听: %s，加载词库: %s\n", addr, *dictFile)
	if err = s.Serve(lis); err != nil {
		log.Fatal(err)
	}
}
