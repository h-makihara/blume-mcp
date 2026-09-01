package config

import (
	"errors"
	"os"
	"strconv"
	"time"
)

// Config holds dispatcher configuration.
type Config struct {
	BackstageBaseURL       string
	BackstageTokenFile     string
	CatalogURL             string
	CatalogToken           string
	Environment            string
	CatalogRefreshInterval time.Duration
	LLMSRefreshInterval    time.Duration
	Timeout                time.Duration
	MaxContentSize         int // in bytes
	AllowedFetchHostSuffix string
}

// DefaultConfig returns a config with sensible defaults.
func DefaultConfig() Config {
	return Config{
		CatalogRefreshInterval: 60 * time.Second,
		LLMSRefreshInterval:    5 * time.Minute,
		Timeout:                5 * time.Second,
		MaxContentSize:         5 * 1024 * 1024, // 5 MiB
	}
}

// LoadFromEnv loads config from environment variables.
func LoadFromEnv() Config {
	cfg := DefaultConfig()

	cfg.BackstageBaseURL = os.Getenv("BACKSTAGE_BASE_URL")
	cfg.BackstageTokenFile = os.Getenv("BACKSTAGE_TOKEN_FILE")

	catalogInterval := os.Getenv("CATALOG_REFRESH_INTERVAL")
	if d, err := time.ParseDuration(catalogInterval); err == nil {
		cfg.CatalogRefreshInterval = d
	}

	llmsInterval := os.Getenv("LLMS_REFRESH_INTERVAL")
	if d, err := time.ParseDuration(llmsInterval); err == nil {
		cfg.LLMSRefreshInterval = d
	}

	timeout := os.Getenv("FETCH_TIMEOUT")
	if d, err := time.ParseDuration(timeout); err == nil {
		cfg.Timeout = d
	}

	maxSize := os.Getenv("MAX_CONTENT_SIZE")
	if n, err := strconv.Atoi(maxSize); err == nil {
		cfg.MaxContentSize = n
	}

	cfg.AllowedFetchHostSuffix = os.Getenv("ALLOWED_FETCH_HOST_SUFFIX")
	cfg.Environment = os.Getenv("ENVIRONMENT")

	return cfg
}

// Validate checks that required config values are positive and valid.
func (c *Config) Validate() error {
	var errs []error
	if c.CatalogRefreshInterval <= 0 {
		errs = append(errs, errors.New("CATALOG_REFRESH_INTERVAL must be positive"))
	}
	if c.LLMSRefreshInterval <= 0 {
		errs = append(errs, errors.New("LLMS_REFRESH_INTERVAL must be positive"))
	}
	if c.Timeout <= 0 {
		errs = append(errs, errors.New("FETCH_TIMEOUT must be positive"))
	}
	if c.MaxContentSize <= 0 {
		errs = append(errs, errors.New("MAX_CONTENT_SIZE must be positive"))
	}
	if len(errs) > 0 {
		return errors.Join(errs...)
	}
	return nil
}
