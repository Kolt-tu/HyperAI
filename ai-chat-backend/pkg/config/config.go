package config

import (
	"log"

	"github.com/spf13/viper"
)

type Config struct {
	Http struct {
		IP   string `mapstructure:"ip"`
		Port int    `mapstructure:"port"`
	} `mapstructure:"http"`
	Log struct {
		Level   string `mapstructure:"level"`
		LogPath string `mapstructure:"logPath"`
	} `mapstructure:"log"`
	Chat struct {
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
	} `mapstructure:"chat"`
	DependOn struct {
		AiChatService struct {
			Address     string `mapstructure:"address"`
			AccessToken string `mapstructure:"accessToken"`
		} `mapstructure:"ai-chat-service"`
	} `mapstructure:"dependOn"`
}

var conf *Config

func InitConfig(filePath string) {
	v := viper.New()
	v.SetConfigFile(filePath)
	if err := v.ReadInConfig(); err != nil {
		log.Fatal("读取网关配置失败: ", err)
	}
	conf = &Config{}
	if err := v.Unmarshal(conf); err != nil {
		log.Fatal("解析网关配置失败: ", err)
	}
}

func GetConfig() *Config {
	return conf
}
