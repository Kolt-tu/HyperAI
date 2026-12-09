package config

import (
	"log"

	"github.com/spf13/viper"
)

type Config struct {
	Server struct {
		IP          string
		Port        int
		AccessToken string
	}
	Log struct {
		Level   string
		LogPath string `mapstructure:"logPath"`
	} `mapstructure:"log"`
	Chat struct {
		ApiKey            string  `mapstructure:"api_key"`
		BaseUrl           string  `mapstructure:"base_url"`
		ProxyUrl          string  `mapstructure:"proxy_url"`
		Model             string  `mapstructure:"model"`
		MaxTokens         int     `mapstructure:"max_tokens"`
		Temperature       float32 `mapstructure:"temperature"`
		TopP              float32 `mapstructure:"top_p"`
		PresencePenalty   float32 `mapstructure:"presence_penalty"`
		FrequencyPenalty  float32 `mapstructure:"frequency_penalty"`
		BotDesc           string  `mapstructure:"bot_desc"`
		MinResponseTokens int     `mapstructure:"min_response_tokens"`
		ContextTTL        int     `mapstructure:"context_ttl"`
		ContextLen        int     `mapstructure:"context_len"`
		// ReasoningEffort 推理强度（low/medium/high），留空则走上游默认；降低可显著缩短思考链耗时
		ReasoningEffort string `mapstructure:"reasoning_effort"`
		// StreamIdleTimeout 上游流式响应的空闲超时（秒），超过该时长无任何增量即中断并提示，默认 90
		StreamIdleTimeout int `mapstructure:"stream_idle_timeout"`
	}
	KVStore struct {
		Host              string  `mapstructure:"host"`
		Port              int     `mapstructure:"port"`
		EnableCache       bool    `mapstructure:"enable_cache"`
		EnableSemantic    bool    `mapstructure:"enable_semantic"`
		SemanticThreshold float64 `mapstructure:"semantic_threshold"`
	} `mapstructure:"kvstore"`
	DependOn struct {
		Sensitive struct {
			Address     string
			AccessToken string
		}
		Keywords struct {
			Address     string
			AccessToken string
		}
		Tokenizer struct {
			Address string
		}
		Embedding struct {
			Address string
		}
		HyperKVAPI struct {
			Address string
		} `mapstructure:"hyperkvApi"`
	}
}

var conf *Config

func InitConfig(filePath string) {
	v := viper.New()
	v.SetConfigFile(filePath)
	if err := v.ReadInConfig(); err != nil {
		log.Fatal("读取配置失败: ", err)
	}
	conf = &Config{}
	if err := v.Unmarshal(conf); err != nil {
		log.Fatal("解析配置失败: ", err)
	}
	// 默认开启语义缓存，余弦相似度阈值默认 0.85
	if conf.KVStore.SemanticThreshold <= 0 || conf.KVStore.SemanticThreshold > 1 {
		conf.KVStore.SemanticThreshold = 0.85
	}
}

func GetConfig() *Config {
	return conf
}
