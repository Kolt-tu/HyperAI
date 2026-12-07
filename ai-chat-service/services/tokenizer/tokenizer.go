package tokenizer

import (
	"ai-chat-service/pkg/config"
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/sashabaranov/go-openai"
)

type tokensInfo struct {
	Code   int    `json:"code"`
	Tokens int    `json:"num_tokens"`
	Msg    string `json:"msg"`
}

type embedResponse struct {
	Code    int       `json:"code"`
	Dim     int       `json:"dim"`
	Backend string    `json:"backend"`
	Vector  []float32 `json:"vector"`
	Msg     string    `json:"msg"`
}

var httpClient = &http.Client{
	Timeout: 8 * time.Second,
	Transport: &http.Transport{
		MaxIdleConns:        50,
		MaxIdleConnsPerHost: 20,
		IdleConnTimeout:     90 * time.Second,
	},
}

func GetTokens(message *openai.ChatCompletionMessage, model string) (int, error) {
	cnf := config.GetConfig()
	url := fmt.Sprintf("%s/tokenizer/%s", cnf.DependOn.Tokenizer.Address, model)

	body, err := json.Marshal(message)
	if err != nil {
		return 0, err
	}
	resp, err := httpClient.Post(url, "application/json", bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()

	info := &tokensInfo{}
	if err := json.NewDecoder(resp.Body).Decode(info); err != nil {
		return 0, err
	}
	if info.Code != 200 {
		return 0, fmt.Errorf("tokenizer error: %s", info.Msg)
	}
	return info.Tokens, nil
}

// GetEmbedding 调用本地离线 ONNX bge-small-zh-v1.5 服务生成 512 维语义向量
func GetEmbedding(text string) ([]float32, error) {
	cnf := config.GetConfig()
	url := fmt.Sprintf("%s/embed", cnf.DependOn.Tokenizer.Address)

	body, err := json.Marshal(map[string]string{"text": text})
	if err != nil {
		return nil, err
	}
	resp, err := httpClient.Post(url, "application/json", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	info := &embedResponse{}
	if err := json.NewDecoder(resp.Body).Decode(info); err != nil {
		return nil, err
	}
	if info.Code != 200 || len(info.Vector) == 0 {
		return nil, fmt.Errorf("embed error: %s", info.Msg)
	}
	return info.Vector, nil
}
