import hashlib
import math
import os
import traceback
from flask import Flask, jsonify, request

from canonicalizer import canonicalize_text

app = Flask(__name__)

# 本地离线 ONNX 中文语义向量引擎（BAAI/bge-small-zh-v1.5 INT8 量化版，512 维）
MODEL_DIR = os.environ.get("EMBED_MODEL_DIR", "/app/models/bge-small-zh-v1.5")
EMBED_DIM = 512
_embed_session = None
_embed_tokenizer = None
_embed_input_names = set()
_embed_backend = "fallback-hash"


def _init_embedder():
    global _embed_session, _embed_tokenizer, _embed_input_names, _embed_backend
    model_path = os.path.join(MODEL_DIR, "model_quantized.onnx")
    tok_path = os.path.join(MODEL_DIR, "tokenizer.json")
    if not (os.path.isfile(model_path) and os.path.isfile(tok_path)):
        print(f"[HyperAI Embedding] 未检测到本地 ONNX 模型 ({MODEL_DIR})，降级为轻量哈希向量")
        return
    try:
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
    except Exception as e:
        print(f"[HyperAI Embedding] ONNX 加载失败，降级为轻量哈希向量: {e}")


def _embed_fallback(text: str):
    """零依赖兜底：基于字符与双字 N-gram 的 512 维 L2 归一化特征向量"""
    vec = [0.0] * EMBED_DIM
    s = "".join(ch.lower() for ch in text.strip() if not ch.isspace())
    if not s:
        return vec
    tokens = list(s) + [s[i : i + 2] for i in range(len(s) - 1)]
    for tok in tokens:
        h = hashlib.md5(tok.encode("utf-8")).digest()
        idx = int.from_bytes(h[:2], "little") % EMBED_DIM
        sign = 1.0 if (h[2] & 1) == 0 else -1.0
        vec[idx] += sign
    norm = math.sqrt(sum(v * v for v in vec))
    if norm > 1e-12:
        vec = [round(v / norm, 6) for v in vec]
    return vec


def embed_text(text: str):
    """将文本规范化并编码为 512 维 L2 归一化语义向量，同时返回规范化后的文本"""
    canonical = canonicalize_text(text)
    if not canonical:
        return [0.0] * EMBED_DIM, ""
    if _embed_session is None or _embed_tokenizer is None:
        return _embed_fallback(canonical), canonical

    import numpy as np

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


@app.route("/health", methods=["GET"])
def health():
    return jsonify({"code": 200, "status": "ok", "embed_backend": _embed_backend, "dim": EMBED_DIM})


@app.route("/embed", methods=["POST"])
def get_embedding():
    """
    本地离线语义向量生成接口：
    - 请求 JSON: {"text": "用c语言写一个rbtree"}
    - 响应 JSON: {"code": 200, "dim": 512, "backend": "...", "canonical_text": "...", "vector": [...]}
    """
    try:
        data = request.get_json(silent=True)
        if not isinstance(data, dict) or not data.get("text"):
            return jsonify({"code": 400, "msg": "missing required field: text"}), 400
        vec, canonical = embed_text(str(data["text"]))
        return jsonify({
            "code": 200,
            "dim": len(vec),
            "backend": _embed_backend,
            "canonical_text": canonical,
            "vector": vec,
        })
    except Exception as e:
        traceback.print_exc()
        return jsonify({"code": 500, "msg": str(e)}), 500


_init_embedder()

if __name__ == "__main__":
    # 仅监听 127.0.0.1:3003，仅供内部微服务调用（Dockerfile 内自动切换为 0.0.0.0）
    app.run(host="127.0.0.1", port=3003, threaded=True)
