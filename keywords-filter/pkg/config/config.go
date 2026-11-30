package config

import (
	"github.com/spf13/viper"
	"log"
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
}

var conf *Config

func InitConfig(filePath string, typ ...string) {
	v := viper.New()
	v.SetConfigFile(filePath)
	if len(typ) > 0 {
		v.SetConfigType(typ[0])
	}
	if err := v.ReadInConfig(); err != nil {
		log.Fatal(err)
	}
	conf = &Config{}
	if err := v.Unmarshal(conf); err != nil {
		log.Fatal(err)
	}
}

func GetConfig() *Config {
	return conf
}