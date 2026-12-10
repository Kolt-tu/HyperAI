package llm

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"github.com/sashabaranov/go-openai"
)

// Config 封装 cache-system 对接公有大模型的连接与默认参数配置
type Config struct {
	APIKey                   string
	BaseURL                  string
	ProxyURL                 string
	DefaultModel             string
	DefaultReasoningEffort   string
	DefaultStreamIdleTimeout int
}

// Message 表示一条兼容 OpenAI ChatML 格式的对话消息
type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
	Name    string `json:"name,omitempty"`
}

// ChatRequest 为 ai-chat-service 向 hyperkv-api 发起的标准化公有大模型调用请求
type ChatRequest struct {
	Model               string    `json:"model"`
	Messages            []Message `json:"messages"`
	Temperature         float32   `json:"temperature"`
	TopP                float32   `json:"top_p"`
	PresencePenalty     float32   `json:"presence_penalty"`
	FrequencyPenalty    float32   `json:"frequency_penalty"`
	MaxTokens           int       `json:"max_tokens,omitempty"`
	MaxCompletionTokens int       `json:"max_completion_tokens,omitempty"`
	ReasoningEffort     string    `json:"reasoning_effort,omitempty"`
}

// Usage 记录上游大模型返回的 Token 用量
type Usage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

// ChatResponse 为非流式公有大模型响应
type ChatResponse struct {
	ID           string `json:"id"`
	Model        string `json:"model"`
	Content      string `json:"content"`
	FinishReason string `json:"finish_reason"`
	Usage        Usage  `json:"usage"`
}

// StreamChunk 为 NDJSON 流式公有大模型响应分片
type StreamChunk struct {
	ID           string `json:"id,omitempty"`
	Model        string `json:"model,omitempty"`
	Delta        string `json:"delta,omitempty"`
	Reasoning    string `json:"reasoning,omitempty"`
	FinishReason string `json:"finish_reason,omitempty"`
	Usage        *Usage `json:"usage,omitempty"`
	Error        string `json:"error,omitempty"`
}

// Client 复用全局 HTTP/2 Keep-Alive 连接池，统一代理公有大模型调用
type Client struct {
	cfg          Config
	openaiClient *openai.Client
}

// NewClient 初始化公有大模型客户端（复用 HTTP/2 连接池，支持可选代理）
func NewClient(cfg Config) (*Client, error) {
	if strings.TrimSpace(cfg.BaseURL) == "" {
		cfg.BaseURL = "https://api.deepseek.com/v1"
	}
	if strings.TrimSpace(cfg.DefaultModel) == "" {
		cfg.DefaultModel = "deepseek-chat"
	}
	if cfg.DefaultStreamIdleTimeout <= 0 {
		cfg.DefaultStreamIdleTimeout = 90
	}

	transport := &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   10 * time.Second,
			KeepAlive: 60 * time.Second,
		}).DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          100,
		MaxIdleConnsPerHost:   20,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}
	if proxyRaw := strings.TrimSpace(cfg.ProxyURL); proxyRaw != "" {
		proxyURL, err := url.Parse(proxyRaw)
		if err != nil {
			return nil, fmt.Errorf("invalid LLM_PROXY_URL (%s): %w", proxyRaw, err)
		}
		transport.Proxy = http.ProxyURL(proxyURL)
	}

	oaCfg := openai.DefaultConfig(cfg.APIKey)
	oaCfg.BaseURL = strings.TrimRight(cfg.BaseURL, "/")
	oaCfg.HTTPClient = &http.Client{Transport: transport}

	return &Client{
		cfg:          cfg,
		openaiClient: openai.NewClientWithConfig(oaCfg),
	}, nil
}

func (c *Client) Config() Config {
	return c.cfg
}

func (c *Client) buildOpenAIRequest(req *ChatRequest, stream bool) openai.ChatCompletionRequest {
	model := strings.TrimSpace(req.Model)
	if model == "" {
		model = c.cfg.DefaultModel
	}
	reasoningEffort := strings.TrimSpace(req.ReasoningEffort)
	if reasoningEffort == "" {
		reasoningEffort = strings.TrimSpace(c.cfg.DefaultReasoningEffort)
	}

	msgs := make([]openai.ChatCompletionMessage, 0, len(req.Messages))
	for _, m := range req.Messages {
		msgs = append(msgs, openai.ChatCompletionMessage{
			Role:    m.Role,
			Content: m.Content,
			Name:    m.Name,
		})
	}

	oaReq := openai.ChatCompletionRequest{
		Model:            model,
		Messages:         msgs,
		Temperature:      req.Temperature,
		TopP:             req.TopP,
		PresencePenalty:  req.PresencePenalty,
		FrequencyPenalty: req.FrequencyPenalty,
		Stream:           stream,
	}

	// GPT-5/6 与 o1/o3/o4 系列在 go-openai 中受 beta-limitations 校验约束：
	// 仅使用 MaxCompletionTokens，且 temperature/top_p/penalties 须置零
	lowerModel := strings.ToLower(model)
	if strings.HasPrefix(lowerModel, "gpt-5") || strings.HasPrefix(lowerModel, "gpt-6") ||
		strings.HasPrefix(lowerModel, "o1") || strings.HasPrefix(lowerModel, "o3") || strings.HasPrefix(lowerModel, "o4") {
		maxComp := req.MaxCompletionTokens
		if maxComp <= 0 {
			maxComp = req.MaxTokens
		}
		oaReq.MaxCompletionTokens = maxComp
		oaReq.MaxTokens = 0
		oaReq.Temperature = 0
		oaReq.TopP = 0
		oaReq.PresencePenalty = 0
		oaReq.FrequencyPenalty = 0
	} else {
		oaReq.MaxTokens = req.MaxTokens
	}

	if stream {
		oaReq.StreamOptions = &openai.StreamOptions{IncludeUsage: true}
	}
	if reasoningEffort != "" {
		oaReq.ReasoningEffort = reasoningEffort
	}
	return oaReq
}

// Chat 执行非流式公有大模型补全调用
func (c *Client) Chat(ctx context.Context, req *ChatRequest) (*ChatResponse, error) {
	if req == nil || len(req.Messages) == 0 {
		return nil, fmt.Errorf("llm chat request messages cannot be empty")
	}
	if strings.TrimSpace(c.cfg.APIKey) == "" {
		return nil, fmt.Errorf("LLM_API_KEY not configured in hyperkv-api")
	}
	oaReq := c.buildOpenAIRequest(req, false)
	resp, err := c.openaiClient.CreateChatCompletion(ctx, oaReq)
	if err != nil {
		return nil, err
	}
	out := &ChatResponse{
		ID:    resp.ID,
		Model: resp.Model,
		Usage: Usage{
			PromptTokens:     resp.Usage.PromptTokens,
			CompletionTokens: resp.Usage.CompletionTokens,
			TotalTokens:      resp.Usage.TotalTokens,
		},
	}
	if out.Model == "" {
		out.Model = oaReq.Model
	}
	if len(resp.Choices) > 0 {
		out.Content = resp.Choices[0].Message.Content
		out.FinishReason = string(resp.Choices[0].FinishReason)
	}
	return out, nil
}

// ChatStream 执行流式公有大模型补全调用，并通过回调逐分片输出
func (c *Client) ChatStream(ctx context.Context, req *ChatRequest, onChunk func(StreamChunk) error) error {
	if req == nil || len(req.Messages) == 0 {
		return fmt.Errorf("llm chat request messages cannot be empty")
	}
	if strings.TrimSpace(c.cfg.APIKey) == "" {
		return fmt.Errorf("LLM_API_KEY not configured in hyperkv-api")
	}
	idleTimeout := time.Duration(c.cfg.DefaultStreamIdleTimeout) * time.Second
	if idleTimeout <= 0 {
		idleTimeout = 90 * time.Second
	}
	streamCtx, streamCancel := context.WithCancel(ctx)
	defer streamCancel()

	var timedOut atomic.Bool
	timer := time.AfterFunc(idleTimeout, func() {
		timedOut.Store(true)
		streamCancel()
	})
	defer timer.Stop()

	oaReq := c.buildOpenAIRequest(req, true)
	stream, err := c.openaiClient.CreateChatCompletionStream(streamCtx, oaReq)
	if err != nil {
		if timedOut.Load() {
			return fmt.Errorf("llm stream idle timeout (%s)", idleTimeout)
		}
		return err
	}
	defer stream.Close()

	for {
		resp, err := stream.Recv()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			if timedOut.Load() {
				return fmt.Errorf("llm stream idle timeout (%s)", idleTimeout)
			}
			return err
		}
		timer.Reset(idleTimeout)
		chunk := StreamChunk{
			ID:    resp.ID,
			Model: resp.Model,
		}
		if resp.Usage != nil && resp.Usage.TotalTokens > 0 {
			chunk.Usage = &Usage{
				PromptTokens:     resp.Usage.PromptTokens,
				CompletionTokens: resp.Usage.CompletionTokens,
				TotalTokens:      resp.Usage.TotalTokens,
			}
		}
		if len(resp.Choices) > 0 {
			ch := resp.Choices[0]
			chunk.Delta = ch.Delta.Content
			chunk.Reasoning = ch.Delta.ReasoningContent
			chunk.FinishReason = string(ch.FinishReason)
		}
		if chunk.Delta == "" && chunk.Reasoning == "" && chunk.FinishReason == "" && chunk.Usage == nil && chunk.ID == "" {
			continue
		}
		if err := onChunk(chunk); err != nil {
			return err
		}
	}
}
