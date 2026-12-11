module hyperkv-api

go 1.26.0

require (
	aichat/zrpc v0.0.0
	github.com/sashabaranov/go-openai v1.44.0
	google.golang.org/grpc v1.85.0
	google.golang.org/protobuf v1.36.12
)

require (
	golang.org/x/net v0.60.0 // indirect
	golang.org/x/sys v0.48.0 // indirect
	golang.org/x/text v0.42.0 // indirect
	google.golang.org/genproto/googleapis/rpc v0.0.0-20260817212433-ac3dfec99bb1 // indirect
)

replace aichat/zrpc => ../zrpc
