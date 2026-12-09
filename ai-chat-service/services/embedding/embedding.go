package embedding

import (
	"ai-chat-service/pkg/config"
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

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

// GetEmbedding 调用独立 ONNX 语义向量微服务（bge-small-zh-v1.5）生成 512 维语义向量
func GetEmbedding(text string) ([]float32, error) {
	cnf := config.GetConfig()
	baseURL := strings.TrimRight(cnf.DependOn.Embedding.Address, "/")
	if baseURL == "" {
		baseURL = "http://embedding:3003"
	}
	url := fmt.Sprintf("%s/embed", baseURL)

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
