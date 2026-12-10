// Package config loads application settings from environment variables.
package config

import (
	"errors"
	"os"
	"time"
)

// Config holds runtime settings. Secrets come from the environment, never from code.
type Config struct {
	HTTPAddr        string
	DatabaseURL     string
	ShutdownTimeout time.Duration

	// Development-only: when DevMerchantToken is set, a demo merchant with this
	// API token is created at startup so the API can be used immediately.
	DevMerchantID    string
	DevMerchantName  string
	DevMerchantToken string
}

// Load reads configuration from the environment and validates required values.
func Load() (Config, error) {
	cfg := Config{
		HTTPAddr:         getenv("HTTP_ADDR", ":8080"),
		DatabaseURL:      os.Getenv("DATABASE_URL"),
		ShutdownTimeout:  10 * time.Second,
		DevMerchantID:    getenv("DEV_MERCHANT_ID", "00000000-0000-0000-0000-000000000001"),
		DevMerchantName:  getenv("DEV_MERCHANT_NAME", "Demo Kitchen"),
		DevMerchantToken: os.Getenv("DEV_MERCHANT_TOKEN"),
	}
	if cfg.DatabaseURL == "" {
		return Config{}, errors.New("DATABASE_URL is required")
	}
	return cfg, nil
}

func getenv(key, fallback string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return fallback
}
