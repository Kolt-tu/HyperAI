import json
import os
import socket
import socketserver
import sys
import traceback

import tiktoken

try:
    from zrpc_frame import read_frame, write_frame
except ImportError:
    sys.path.insert(0, os.path.abspath(os.path.join(os.path.dirname(__file__), "..", "zrpc")))
    from zrpc_frame import read_frame, write_frame

# 编码器缓存：避免每次请求重复加载词表，毫秒级响应
encoding_cache = {}


def num_tokens_from_messages(messages, model="gpt-3.5-turbo"):
    """计算 ChatML 格式消息列表占用的总 Token 数，直接使用预烘焙离线 cl100k_base 编码，彻底避免运行期外网下载超时。"""
    if "cl100k_base" not in encoding_cache:
        encoding_cache["cl100k_base"] = tiktoken.get_encoding("cl100k_base")
    encoding = encoding_cache["cl100k_base"]

    num_tokens = 0
    for message in messages:
        num_tokens += 4  # 每条消息的 <|start|>{role}\n{content}<|end|>\n 协议开销
        for key, value in message.items():
            if value:
                num_tokens += len(encoding.encode(str(value)))
            if key == "name":
                num_tokens += -1  # 存在 name 字段时替代 role 占位
    num_tokens += 3  # 末尾 <|start|>assistant 引导回复的固定开销
    return num_tokens


class ZRPCHandler(socketserver.StreamRequestHandler):
    def setup(self):
        super().setup()
        self.connection.setsockopt(socket.IPPROTO_TCP, socket.TCP_NODELAY, 1)

    def handle(self):
        while True:
            try:
                req = json.loads(read_frame(self.rfile))
            except (ConnectionError, OSError, ValueError):
                return
            method = req.get("method", "")
            rsp = {"method": method, "callerid": req.get("callerid", 0)}
            try:
                if method == "Health":
                    rsp["result"] = {"status": "SERVING", "service": "tokenizer"}
                elif method == "Tokenize":
                    params = req.get("params") or {}
                    role = params.get("role")
                    content = params.get("content")
                    if not role or content is None:
                        raise ValueError("missing required fields: role or content")
                    message = {"role": role, "content": content}
                    if params.get("name"):
                        message["name"] = params["name"]
                    model = str(params.get("model") or "gpt-3.5-turbo")
                    tokens = num_tokens_from_messages([message], model=model)
                    rsp["result"] = {"num_tokens": tokens}
                else:
                    rsp["error"] = f"unknown zrpc method: {method}"
            except Exception as e:
                traceback.print_exc()
                rsp["error"] = str(e)
            write_frame(self.wfile, json.dumps(rsp, ensure_ascii=False, separators=(",", ":")).encode())


class ZRPCServer(socketserver.ThreadingTCPServer):
    daemon_threads = True
    allow_reuse_address = True


def main():
    encoding_cache["cl100k_base"] = tiktoken.get_encoding("cl100k_base")
    host = os.environ.get("TOKENIZER_HOST", "127.0.0.1")
    port = int(os.environ.get("TOKENIZER_PORT", "3002"))
    print(f"[HyperAI Tokenizer] zRPC 服务启动: {host}:{port}")
    ZRPCServer((host, port), ZRPCHandler).serve_forever()


if __name__ == "__main__":
    main()
