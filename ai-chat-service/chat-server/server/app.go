package server

import (
	chat_context "ai-chat-service/chat-server/chat-context"
	"ai-chat-service/pkg/config"
	"ai-chat-service/pkg/log"
	"ai-chat-service/pkg/zerror"
	"ai-chat-service/proto"
	"ai-chat-service/services"
	keywords_filter "ai-chat-service/services/keywords-filter"
	keywords_proto "ai-chat-service/services/keywords-filter/proto"
	"ai-chat-service/services/hyperkvapi"
	"context"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/sashabaranov/go-openai"
)

const ChatPrimedTokens = 2

// 全局复用 HTTP/2 Keep-Alive 连接池，消除每次请求重复 TCP + TLS 握手耗时（显著降低首字延迟）
var (
	sharedLLMHTTPClient = &http.Client{
		Transport: &http.Transport{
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
		},
	}
	proxyClientsMu    sync.Mutex
	proxyClients      = map[string]*http.Client{}
	botDescTokenCache sync.Map // key: model + "\x00" + botDesc -> int
)

type openaiConf struct {
	ApiKey            string
	BaseUrl           string
	ProxyUrl          string
	Model             string
	MaxTokens         int
	Temperature       float32
	TopP              float32
	PresencePenalty   float32
	FrequencyPenalty  float32
	BotDesc           string
	ContextTTL        int
	ContextLen        int
	MinResponseTokens int
	ReasoningEffort   string
	StreamIdleTimeout int
}

type app struct {
	openaiConf   *openaiConf
	contextCache chat_context.ContextCache
}

func (s *chatService) newApp(in *proto.ChatCompletionRequest, contextCache chat_context.ContextCache) *app {
	conf := &openaiConf{
		ApiKey:            s.config.Chat.ApiKey,
		BaseUrl:           s.config.Chat.BaseUrl,
		ProxyUrl:          s.config.Chat.ProxyUrl,
		Model:             s.config.Chat.Model,
		MaxTokens:         s.config.Chat.MaxTokens,
		Temperature:       s.config.Chat.Temperature,
		TopP:              s.config.Chat.TopP,
		PresencePenalty:   s.config.Chat.PresencePenalty,
		FrequencyPenalty:  s.config.Chat.FrequencyPenalty,
		BotDesc:           s.config.Chat.BotDesc,
		ContextTTL:        s.config.Chat.ContextTTL,
		ContextLen:        s.config.Chat.ContextLen,
		MinResponseTokens: s.config.Chat.MinResponseTokens,
		ReasoningEffort:   s.config.Chat.ReasoningEffort,
		StreamIdleTimeout: s.config.Chat.StreamIdleTimeout,
	}
	if in.ChatParam != nil {
		if in.ChatParam.Model != "" {
			conf.Model = in.ChatParam.Model
		}
		if in.ChatParam.TopP != 0 {
			conf.TopP = in.ChatParam.TopP
		}
		if in.ChatParam.FrequencyPenalty != 0 {
			conf.FrequencyPenalty = in.ChatParam.FrequencyPenalty
		}
		if in.ChatParam.PresencePenalty != 0 {
			conf.PresencePenalty = in.ChatParam.PresencePenalty
		}
		if in.ChatParam.Temperature != 0 {
			conf.Temperature = in.ChatParam.Temperature
		}
		if in.ChatParam.BotDesc != "" {
			conf.BotDesc = in.ChatParam.BotDesc
		}
		if in.ChatParam.MaxTokens != 0 {
			conf.MaxTokens = int(in.ChatParam.MaxTokens)
		}
		if in.ChatParam.ContextTTL != 0 {
			conf.ContextTTL = int(in.ChatParam.ContextTTL)
		}
		if in.ChatParam.ContextLen != 0 {
			conf.ContextLen = int(in.ChatParam.ContextLen)
		}
		if in.ChatParam.MinResponseTokens != 0 {
			conf.MinResponseTokens = int(in.ChatParam.MinResponseTokens)
		}
	}
	return &app{
		openaiConf:   conf,
		contextCache: contextCache,
	}
}

func (a *app) getOpenaiClient() *openai.Client {
	cfg := openai.DefaultConfig(a.openaiConf.ApiKey)
	cfg.BaseURL = a.openaiConf.BaseUrl
	if a.openaiConf.ProxyUrl != "" {
		proxyClientsMu.Lock()
		hc, ok := proxyClients[a.openaiConf.ProxyUrl]
		if !ok {
			if proxyURL, err := url.Parse(a.openaiConf.ProxyUrl); err == nil {
				hc = &http.Client{
					Transport: &http.Transport{
						Proxy:               http.ProxyURL(proxyURL),
						ForceAttemptHTTP2:   true,
						MaxIdleConns:        50,
						MaxIdleConnsPerHost: 10,
						IdleConnTimeout:     90 * time.Second,
					},
				}
				proxyClients[a.openaiConf.ProxyUrl] = hc
			} else {
				log.Error("invalid chat.proxy_url: ", err)
				hc = sharedLLMHTTPClient
			}
		}
		proxyClientsMu.Unlock()
		cfg.HTTPClient = hc
	} else {
		cfg.HTTPClient = sharedLLMHTTPClient
	}
	return openai.NewClientWithConfig(cfg)
}

func (a *app) buildChatCompletionRequest(in *proto.ChatCompletionRequest, stream bool) (req openai.ChatCompletionRequest, tokens, currTokens int, currMessage openai.ChatCompletionMessage, err error) {
	currMessage = openai.ChatCompletionMessage{
		Role:    openai.ChatMessageRoleUser,
		Content: in.Message,
	}
	req = openai.ChatCompletionRequest{
		Model:            a.openaiConf.Model,
		Messages:         []openai.ChatCompletionMessage{currMessage},
		Temperature:      a.openaiConf.Temperature,
		TopP:             a.openaiConf.TopP,
		PresencePenalty:  a.openaiConf.PresencePenalty,
		FrequencyPenalty: a.openaiConf.FrequencyPenalty,
		Stream:           stream,
	}
	contextList := make([]*chat_context.ChatMessage, 0)
	if in.EnableContext && in.Pid != "" {
		contextList = a.getContext(in.Pid)
	}
	tokens, currTokens, req.Messages, err = a.rebuildMessages(contextList, currMessage)
	if err != nil {
		log.Error(err)
		return
	}
	avail := a.openaiConf.MaxTokens - tokens
	if avail < 512 {
		avail = 512
	}
	// GPT-5/6 与 o1/o3/o4 系列在 go-openai 中受 beta-limitations 校验约束：
	// 仅使用 MaxCompletionTokens，且 temperature/top_p/penalties 须置零（走服务端默认）
	lowerModel := strings.ToLower(a.openaiConf.Model)
	if strings.HasPrefix(lowerModel, "gpt-5") || strings.HasPrefix(lowerModel, "gpt-6") ||
		strings.HasPrefix(lowerModel, "o1") || strings.HasPrefix(lowerModel, "o3") || strings.HasPrefix(lowerModel, "o4") {
		req.MaxCompletionTokens = avail
		req.MaxTokens = 0
		req.Temperature = 0
		req.TopP = 0
		req.PresencePenalty = 0
		req.FrequencyPenalty = 0
	} else {
		req.MaxTokens = avail
	}
	if stream {
		// 让上游在尾包直接回传精确 usage，省去流结束后再同步调用 tokenizer 的 HTTP 耗时
		req.StreamOptions = &openai.StreamOptions{IncludeUsage: true}
	}
	if a.openaiConf.ReasoningEffort != "" {
		req.ReasoningEffort = a.openaiConf.ReasoningEffort
	}
	return
}

func (a *app) rebuildMessages(contextList []*chat_context.ChatMessage, currMessage openai.ChatCompletionMessage) (tokens, currTokens int, messages []openai.ChatCompletionMessage, err error) {
	var sysMessage openai.ChatCompletionMessage
	botTokens := 0
	if a.openaiConf.BotDesc != "" {
		sysMessage = openai.ChatCompletionMessage{
			Role:    openai.ChatMessageRoleSystem,
			Content: a.openaiConf.BotDesc,
		}
		cacheKey := a.openaiConf.Model + "\x00" + a.openaiConf.BotDesc
		if cached, ok := botDescTokenCache.Load(cacheKey); ok {
			botTokens = cached.(int)
		} else {
			botTokens, err = hyperkvapi.GetTokens(&sysMessage, a.openaiConf.Model)
			if err != nil {
				log.Error(err)
				return
			}
			botDescTokenCache.Store(cacheKey, botTokens)
		}
	}

	messages = []openai.ChatCompletionMessage{currMessage}
	currTokens, err = hyperkvapi.GetTokens(&currMessage, a.openaiConf.Model)
	if err != nil {
		log.Error(err)
		return
	}

	maxInputBudget := a.openaiConf.MaxTokens - a.openaiConf.MinResponseTokens
	if currTokens > maxInputBudget-botTokens-ChatPrimedTokens {
		err = zerror.NewByMsg("请求消息超限")
		log.Error(err)
		return
	}

	tokens = currTokens + botTokens + ChatPrimedTokens
	for _, item := range contextList {
		if tokens+item.Tokens+ChatPrimedTokens > maxInputBudget {
			break
		}
		messages = append(messages, item.Message)
		tokens += item.Tokens + ChatPrimedTokens
	}

	for i, j := 0, len(messages)-1; i < j; i, j = i+1, j-1 {
		messages[i], messages[j] = messages[j], messages[i]
	}
	if botTokens > 0 {
		messages = append([]openai.ChatCompletionMessage{sysMessage}, messages...)
	}
	return
}

func (a *app) getContext(pid string) []*chat_context.ChatMessage {
	maxLen := a.openaiConf.ContextLen
	list := make([]*chat_context.ChatMessage, 0, maxLen)
	key := pid
	for i := 0; i < maxLen && key != ""; i++ {
		value, err := a.contextCache.Get(key)
		if err != nil {
			log.Error("读取 HyperKV 上下文失败: ", err)
			return list
		}
		if value == nil {
			break
		}
		list = append(list, value)
		key = value.PID
	}
	return list
}

// findTopicAnchor 从 HyperKV 上下文链中回溯当前会话最近一条独立用户提问，作为多轮追问语境化缓存的主题锚点
func (a *app) findTopicAnchor(pid string) string {
	if pid == "" {
		return ""
	}
	list := a.getContext(pid)
	fallback := ""
	for _, item := range list {
		if item == nil || item.Message.Role != openai.ChatMessageRoleUser {
			continue
		}
		content := strings.TrimSpace(item.Message.Content)
		if content == "" {
			continue
		}
		if fallback == "" {
			fallback = content
		}
		if !isContextDependentFollowUp(content) {
			return content
		}
	}
	return fallback
}

func (a *app) sensitive(in *proto.ChatCompletionRequest) (bool, string, error) {
	pool := keywords_filter.GetSensitiveClientPool()
	conn := pool.Get()
	defer pool.Put(conn)

	ctx := services.AppendBearerTokenToContext(context.Background(), config.GetConfig().DependOn.Sensitive.AccessToken)
	res, err := keywords_proto.NewFilterClient(conn).Validate(ctx, &keywords_proto.FilterReq{Text: in.Message})
	if err != nil {
		log.Error("敏感词服务调用失败: ", err)
		return false, "", err
	}
	if !res.Ok {
		return false, "触发到了知识盲区，请换个问题再问", nil
	}
	return true, "", nil
}

func (a *app) keywords(text string) []string {
	pool := keywords_filter.GetKeywordsClientPool()
	conn := pool.Get()
	defer pool.Put(conn)

	ctx := services.AppendBearerTokenToContext(context.Background(), config.GetConfig().DependOn.Keywords.AccessToken)
	res, err := keywords_proto.NewFilterClient(conn).FindAll(ctx, &keywords_proto.FilterReq{Text: text})
	if err != nil {
		log.Error("关键词服务调用失败: ", err)
		return []string{}
	}
	return res.Keywords
}

func (a *app) buildChatCompletionResponse(msg string) *proto.ChatCompletionResponse {
	return &proto.ChatCompletionResponse{
		Id:      uuid.New().String(),
		Object:  "chat.completion",
		Created: time.Now().Unix(),
		Model:   a.openaiConf.Model,
		Choices: []*proto.ChatCompletionChoice{
			{
				Index: 0,
				Message: &proto.ChatCompletionMessage{
					Role:    openai.ChatMessageRoleAssistant,
					Content: msg,
				},
				FinishReason: "stop",
			},
		},
		Usage: &proto.Usage{},
	}
}

func (a *app) buildStreamChunk(id, content, finishReason string) *proto.ChatCompletionStreamResponse {
	return &proto.ChatCompletionStreamResponse{
		Id:      id,
		Object:  "chat.completion.chunk",
		Created: time.Now().Unix(),
		Model:   a.openaiConf.Model,
		Choices: []*proto.ChatCompletionStreamChoice{
			{
				Index: 0,
				Delta: &proto.ChatCompletionStreamChoiceDelta{
					Content: content,
					Role:    openai.ChatMessageRoleAssistant,
				},
				FinishReason: finishReason,
			},
		},
	}
}

func (a *app) buildReasoningChunk(id, reasoning string) *proto.ChatCompletionStreamResponse {
	return &proto.ChatCompletionStreamResponse{
		Id:      id,
		Object:  "chat.completion.chunk",
		Created: time.Now().Unix(),
		Model:   a.openaiConf.Model,
		Choices: []*proto.ChatCompletionStreamChoice{
			{
				Index: 0,
				Delta: &proto.ChatCompletionStreamChoiceDelta{
					ReasoningContent: reasoning,
					Role:             openai.ChatMessageRoleAssistant,
				},
			},
		},
	}
}

func (a *app) buildChatCompletionStreamResponseList(id, msg string) []*proto.ChatCompletionStreamResponse {
	list := make([]*proto.ChatCompletionStreamResponse, 0, 2)
	list = append(list, a.buildStreamChunk(id, msg, ""))
	list = append(list, a.buildStreamChunk(id, "", "stop"))
	return list
}
