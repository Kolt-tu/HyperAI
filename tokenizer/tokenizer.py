import json
import os
import socket
import socketserver
import struct
import traceback
import zlib

import tiktoken

# 编码器缓存：避免每次请求重复加载词表，毫秒级响应
encoding_cache = {}

HDR = struct.Struct("<IH")  # 对齐 Go zRPC 帧头: [CRC32 u32_le][Length u16_le]
EXT = struct.Struct("<I")   # payload >= 0xFFFF 时追加 4 字节扩展长度
EXT_SENTINEL = 0xFFFF
MAX_FRAME = 32 * 1024 * 1024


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


def _read_exact(rfile, n: int) -> bytes:
    buf = rfile.read(n)
    if buf is None or len(buf) < n:
        raise ConnectionError("peer closed")
    return buf


def read_frame(rfile) -> bytes:
    crc, n = HDR.unpack(_read_exact(rfile, HDR.size))
    if n == EXT_SENTINEL:
        (n,) = EXT.unpack(_read_exact(rfile, EXT.size))
    if n > MAX_FRAME:
        raise ValueError(f"invalid frame length {n}")
    payload = _read_exact(rfile, n) if n else b""
    if (zlib.crc32(payload) & 0xFFFFFFFF) != crc:
        raise ValueError("crc32 mismatch")
    return payload


def write_frame(wfile, payload: bytes):
    n = len(payload)
    crc = zlib.crc32(payload) & 0xFFFFFFFF
    hdr = HDR.pack(crc, n) if n < EXT_SENTINEL else HDR.pack(crc, EXT_SENTINEL) + EXT.pack(n)
    wfile.write(hdr + payload)
    wfile.flush()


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
