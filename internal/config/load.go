package config

import (
	"io"
	"os"

	"github.com/goccy/go-yaml"
)

func Load(path string) (*Config, error) {
	configFile, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	var configData string
	if data, err := io.ReadAll(configFile); err != nil {
		return nil, err
	} else {
		configData = string(data)
	}
	configData = os.ExpandEnv(configData)
	cfg := Config{}
	if err := yaml.Unmarshal([]byte(configData), &cfg); err != nil {
		return nil, err
	}
	cfg.Source.Normalize()
	cfg.Destination.Normalize()
	return &cfg, nil
}
