import traceback
from flask import Flask, jsonify, request
import tiktoken

app = Flask(__name__)

# 编码器缓存：避免每次请求重复加载词表，毫秒级响应
encoding_cache = {}


def num_tokens_from_messages(messages, model="gpt-3.5-turbo"):
    """计算 ChatML 格式消息列表占用的总 Token 数，兼容所有主流大模型。"""
    if model in encoding_cache:
        encoding = encoding_cache[model]
    else:
        try:
            encoding = tiktoken.encoding_for_model(model)
        except KeyError:
            # 对 deepseek-flash / gemini-flash-latest 等新模型降级使用通用 cl100k_base 编码
            encoding = tiktoken.get_encoding("cl100k_base")
        encoding_cache[model] = encoding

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


@app.route("/health", methods=["GET"])
def health():
    return jsonify({"code": 200, "status": "ok"})


@app.route("/tokenizer/<path:model_name>", methods=["POST"])
def get_num_tokens(model_name: str):
    """
    与上游 Go ai-chat-service 约定的 HTTP 契约：
    - 请求 JSON: {"role": "user", "content": "问题内容", "name": "(可选)"}
    - 响应 JSON: {"code": 200, "num_tokens": 12}
    """
    try:
        data = request.get_json(silent=True)
        if not isinstance(data, dict):
            return jsonify({"code": 400, "msg": "invalid JSON body"}), 400

        role = data.get("role")
        content = data.get("content")
        if not role or content is None:
            return jsonify({"code": 400, "msg": "missing required fields: role or content"}), 400

        # 只提取标准消息字段，兼容 go-openai 可能附带的额外空字段
        message = {"role": role, "content": content}
        if data.get("name"):
            message["name"] = data["name"]

        tokens = num_tokens_from_messages([message], model=model_name)
        return jsonify({"code": 200, "num_tokens": tokens})
    except Exception as e:
        traceback.print_exc()
        return jsonify({"code": 500, "msg": str(e)}), 500


if __name__ == "__main__":
    # 仅监听 127.0.0.1:3002，仅供内部微服务调用
    app.run(host="127.0.0.1", port=3002, threaded=True)
