package config

import (
	"log"

	"github.com/spf13/viper"
)

type Config struct {
	Http struct {
		Host        string `mapstructure:"host"`
		Port        int    `mapstructure:"port"`
		AccessToken string `mapstructure:"access_token"`
		Mode        string `mapstructure:"mode"`
	} `mapstructure:"http"`
}

var conf *Config

func InitConfig(filePath string) {
	v := viper.New()
	v.SetConfigFile(filePath)
	if err := v.ReadInConfig(); err != nil {
		log.Fatal("读取配置文件失败: ", err)
	}
	conf = &Config{}
	if err := v.Unmarshal(conf); err != nil {
		log.Fatal("解析配置文件失败: ", err)
	}
}

func GetConfig() *Config {
	return conf
}
