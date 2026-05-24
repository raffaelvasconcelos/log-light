package config

import (
	"fmt"
	"os"

	"gopkg.in/yaml.v3"
)

type ServerConfig struct {
	Address string `yaml:"address"`
	Port    int    `yaml:"port"`
}

type StorageConfig struct {
	Path             string `yaml:"path"`
	ChunkMaxEntries  int    `yaml:"chunk_max_entries"`
	FlushIntervalSec int    `yaml:"flush_interval_seconds"`
	MaxMemoryMB      int    `yaml:"max_memory_mb"`
}

type TailerConfig struct {
	Path        string            `yaml:"path"`
	ServiceName string            `yaml:"service_name"`
	Format      string            `yaml:"format"`
	Labels      map[string]string `yaml:"labels,omitempty"`
}

type Config struct {
	Server  ServerConfig   `yaml:"server"`
	Storage StorageConfig  `yaml:"storage"`
	Tailers []TailerConfig `yaml:"tailers"`
}

func defaults() *Config {
	return &Config{
		Server: ServerConfig{
			Address: "0.0.0.0",
			Port:    8080,
		},
		Storage: StorageConfig{
			Path:             "./data",
			ChunkMaxEntries:  1000,
			FlushIntervalSec: 30,
			MaxMemoryMB:      50,
		},
	}
}

func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config file: %w", err)
	}

	cfg := defaults()
	if err := yaml.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}

	return cfg, nil
}
