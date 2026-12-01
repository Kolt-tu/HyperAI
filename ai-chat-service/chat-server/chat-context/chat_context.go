package chat_context

import "github.com/sashabaranov/go-openai"

type ChatMessage struct {
	ID      string                       `json:"id,omitempty"`
	PID     string                       `json:"pid,omitempty"`
	Message openai.ChatCompletionMessage `json:"message"`
	Tokens  int                          `json:"tokens,omitempty"`
}

type ContextCache interface {
	Get(key string) (*ChatMessage, error)
	Set(key string, value *ChatMessage, ttl int) error
	Close()
}
