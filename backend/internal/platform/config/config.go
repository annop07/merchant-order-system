// Package config loads application settings from environment variables.
package config

import (
	"errors"
	"fmt"
	"os"
	"strconv"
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

// Worker holds settings for cmd/worker.
type Worker struct {
	DatabaseURL    string
	BatchSize      int
	PollInterval   time.Duration
	MaxAttempts    int
	BackoffBase    time.Duration
	BackoffMax     time.Duration
	PublishTimeout time.Duration

	// Failure injection for the mock notification sink (demo/testing only).
	SinkFailureRate float64
	SinkDelay       time.Duration
}

// LoadWorker reads worker settings from the environment.
func LoadWorker() (Worker, error) {
	p := parser{}
	w := Worker{
		DatabaseURL:     os.Getenv("DATABASE_URL"),
		BatchSize:       p.int("WORKER_BATCH_SIZE", 50),
		PollInterval:    p.duration("WORKER_POLL_INTERVAL", 500*time.Millisecond),
		MaxAttempts:     p.int("WORKER_MAX_ATTEMPTS", 8),
		BackoffBase:     p.duration("WORKER_BACKOFF_BASE", time.Second),
		BackoffMax:      p.duration("WORKER_BACKOFF_MAX", 5*time.Minute),
		PublishTimeout:  p.duration("WORKER_PUBLISH_TIMEOUT", 5*time.Second),
		SinkFailureRate: p.float("SINK_FAILURE_RATE", 0),
		SinkDelay:       p.duration("SINK_DELAY", 0),
	}
	if w.DatabaseURL == "" {
		p.errs = append(p.errs, errors.New("DATABASE_URL is required"))
	}
	if w.SinkFailureRate < 0 || w.SinkFailureRate > 1 {
		p.errs = append(p.errs, errors.New("SINK_FAILURE_RATE must be between 0 and 1"))
	}
	return w, errors.Join(p.errs...)
}

// parser collects every bad variable instead of stopping at the first one.
type parser struct{ errs []error }

func (p *parser) int(key string, def int) int {
	v, ok := os.LookupEnv(key)
	if !ok || v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 {
		p.errs = append(p.errs, fmt.Errorf("%s must be a positive integer", key))
		return def
	}
	return n
}

func (p *parser) duration(key string, def time.Duration) time.Duration {
	v, ok := os.LookupEnv(key)
	if !ok || v == "" {
		return def
	}
	d, err := time.ParseDuration(v)
	if err != nil || d < 0 {
		p.errs = append(p.errs, fmt.Errorf("%s must be a duration like 500ms or 2s", key))
		return def
	}
	return d
}

func (p *parser) float(key string, def float64) float64 {
	v, ok := os.LookupEnv(key)
	if !ok || v == "" {
		return def
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil {
		p.errs = append(p.errs, fmt.Errorf("%s must be a number", key))
		return def
	}
	return f
}
