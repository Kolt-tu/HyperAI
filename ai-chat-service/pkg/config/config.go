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
	}
	Mysql struct {
		DSN         string
		MaxLifeTime int
		MaxOpenConn int
		MaxIdleConn int
	}
	Redis struct {
		Host string
		Port int
		Pwd  string `mapstructure:"pwd"`
	}
	KVStore struct {
		Host        string `mapstructure:"host"`
		Port        int    `mapstructure:"port"`
		EnableCache bool   `mapstructure:"enable_cache"`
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
	}
	VectorDB struct {
		Url        string `mapstructure:"url"`
		Token      string `mapstructure:"token"`
		Username   string `mapstructure:"username"`
		Pwd        string `mapstructure:"pwd"`
		Collection string `mapstructure:"collection"`
		Timeout    int    `mapstructure:"timeout"`
	} `mapstructure:"vectorDB"`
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
}

func GetConfig() *Config {
	return conf
}
