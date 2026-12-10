import json
import os
import socket
import socketserver
import struct
import traceback
import zlib

import numpy as np

from canonicalizer import canonicalize_text

# 本地离线 ONNX 中文语义向量引擎（BAAI/bge-small-zh-v1.5 INT8 量化版，512 维）
MODEL_DIR = os.environ.get("EMBED_MODEL_DIR", "/app/models/bge-small-zh-v1.5")
EMBED_DIM = 512
_embed_session = None
_embed_tokenizer = None
_embed_input_names = set()
_embed_backend = ""

HDR = struct.Struct("<IH")  # 对齐 Go zRPC 帧头: [CRC32 u32_le][Length u16_le]
EXT = struct.Struct("<I")   # payload >= 0xFFFF 时追加 4 字节扩展长度
EXT_SENTINEL = 0xFFFF
MAX_FRAME = 32 * 1024 * 1024


def _init_embedder():
    global _embed_session, _embed_tokenizer, _embed_input_names, _embed_backend
    model_path = os.path.join(MODEL_DIR, "model_quantized.onnx")
    tok_path = os.path.join(MODEL_DIR, "tokenizer.json")
    if not (os.path.isfile(model_path) and os.path.isfile(tok_path)):
        raise RuntimeError(f"ONNX 模型或分词器文件不存在: {MODEL_DIR}")

    import onnxruntime as ort
    from tokenizers import Tokenizer

    sess_opts = ort.SessionOptions()
    sess_opts.intra_op_num_threads = int(os.environ.get("OMP_NUM_THREADS", "2"))
    sess_opts.inter_op_num_threads = 1
    sess_opts.graph_optimization_level = ort.GraphOptimizationLevel.ORT_ENABLE_ALL

    _embed_session = ort.InferenceSession(
        model_path, sess_options=sess_opts, providers=["CPUExecutionProvider"]
    )
    _embed_input_names = {inp.name for inp in _embed_session.get_inputs()}
    _embed_tokenizer = Tokenizer.from_file(tok_path)
    _embed_tokenizer.enable_truncation(max_length=512)
    _embed_backend = "onnx-bge-small-zh-v1.5-int8"
    print(f"[HyperAI Embedding] 本地 ONNX 中文语义模型加载成功: {_embed_backend} (dim={EMBED_DIM})")


def embed_text(text: str):
    """将文本规范化并编码为 512 维 L2 归一化语义向量，同时返回规范化后的文本"""
    canonical = canonicalize_text(text)
    if not canonical:
        raise ValueError("empty text after canonicalization")
    if _embed_session is None or _embed_tokenizer is None:
        raise RuntimeError("embedding model not initialized")

    encoded = _embed_tokenizer.encode(canonical)
    input_ids = np.array([encoded.ids], dtype=np.int64)
    attention_mask = np.array([encoded.attention_mask], dtype=np.int64)

    feeds = {}
    if "input_ids" in _embed_input_names:
        feeds["input_ids"] = input_ids
    if "attention_mask" in _embed_input_names:
        feeds["attention_mask"] = attention_mask
    if "token_type_ids" in _embed_input_names:
        feeds["token_type_ids"] = np.zeros_like(input_ids, dtype=np.int64)

    outputs = _embed_session.run(None, feeds)
    # bge-small-zh-v1.5 官方池化方式：取 [CLS] token 隐状态并做 L2 归一化
    hidden = outputs[0]
    cls_vec = hidden[0, 0] if hidden.ndim == 3 else hidden[0]
    norm = float(np.linalg.norm(cls_vec))
    if norm > 1e-12:
        cls_vec = cls_vec / norm
    return [round(float(x), 6) for x in cls_vec.tolist()], canonical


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
                    rsp["result"] = {"status": "SERVING", "backend": _embed_backend}
                elif method == "Embed":
                    text = str((req.get("params") or {}).get("text", "")).strip()
                    if not text:
                        raise ValueError("missing required field: text")
                    vec, canonical = embed_text(text)
                    rsp["result"] = {
                        "dim": len(vec),
                        "backend": _embed_backend,
                        "canonical_text": canonical,
                        "vector": vec,
                    }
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
    _init_embedder()
    host = os.environ.get("EMBED_HOST", "127.0.0.1")
    port = int(os.environ.get("EMBED_PORT", "3003"))
    print(f"[HyperAI Embedding] zRPC 服务启动: {host}:{port}")
    ZRPCServer((host, port), ZRPCHandler).serve_forever()


if __name__ == "__main__":
    main()
