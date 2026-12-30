package config

import (
	"errors"
	"math"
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
	MCPCallTimeout         time.Duration
	MaxContentSize         int // in bytes
	AllowedFetchHostSuffix string
	HTTPAddr               string
	RouterTopK             int
	RouterMinScore         float64
	RouterAmbiguityDelta   float64
}

// DefaultConfig returns a config with sensible defaults.
func DefaultConfig() Config {
	return Config{
		CatalogRefreshInterval: 60 * time.Second,
		LLMSRefreshInterval:    5 * time.Minute,
		Timeout:                5 * time.Second,
		MCPCallTimeout:         8 * time.Second,
		MaxContentSize:         5 * 1024 * 1024, // 5 MiB
		HTTPAddr:               ":8080",
		RouterTopK:             3,
		RouterMinScore:         0.20,
		RouterAmbiguityDelta:   0.05,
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
	if value, ok := os.LookupEnv("MCP_CALL_TIMEOUT"); ok {
		cfg.MCPCallTimeout, _ = time.ParseDuration(value)
	}
	if n, err := strconv.Atoi(maxSize); err == nil {
		cfg.MaxContentSize = n
	}

	cfg.AllowedFetchHostSuffix = os.Getenv("ALLOWED_FETCH_HOST_SUFFIX")
	cfg.Environment = os.Getenv("ENVIRONMENT")

	if value, ok := os.LookupEnv("HTTP_ADDR"); ok {
		cfg.HTTPAddr = value
	}
	if value, ok := os.LookupEnv("ROUTER_TOP_K"); ok {
		if n, err := strconv.Atoi(value); err == nil {
			cfg.RouterTopK = n
		} else {
			cfg.RouterTopK = 0
		}
	}
	if value, ok := os.LookupEnv("ROUTER_MIN_SCORE"); ok {
		if score, err := strconv.ParseFloat(value, 64); err == nil {
			cfg.RouterMinScore = score
		} else {
			cfg.RouterMinScore = -1
		}
	}
	if value, ok := os.LookupEnv("ROUTER_AMBIGUITY_DELTA"); ok {
		if delta, err := strconv.ParseFloat(value, 64); err == nil {
			cfg.RouterAmbiguityDelta = delta
		} else {
			cfg.RouterAmbiguityDelta = -1
		}
	}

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
	if c.MCPCallTimeout <= 0 || c.MCPCallTimeout > 10*time.Second {
		errs = append(errs, errors.New("MCP_CALL_TIMEOUT must be positive and at most 10s"))
	}
	if c.MaxContentSize <= 0 {
		errs = append(errs, errors.New("MAX_CONTENT_SIZE must be positive"))
	}
	if c.Environment == "" {
		errs = append(errs, errors.New("ENVIRONMENT is required"))
	}
	if c.BackstageBaseURL == "" {
		errs = append(errs, errors.New("BACKSTAGE_BASE_URL is required"))
	}
	if c.HTTPAddr == "" {
		errs = append(errs, errors.New("HTTP_ADDR must not be empty"))
	}
	if c.RouterTopK < 1 || c.RouterTopK > 10 {
		errs = append(errs, errors.New("ROUTER_TOP_K must be between 1 and 10"))
	}
	if c.RouterMinScore < 0 || math.IsNaN(c.RouterMinScore) || math.IsInf(c.RouterMinScore, 0) {
		errs = append(errs, errors.New("ROUTER_MIN_SCORE must be non-negative"))
	}
	if c.RouterAmbiguityDelta < 0 || math.IsNaN(c.RouterAmbiguityDelta) || math.IsInf(c.RouterAmbiguityDelta, 0) {
		errs = append(errs, errors.New("ROUTER_AMBIGUITY_DELTA must be non-negative"))
	}
	if len(errs) > 0 {
		return errors.Join(errs...)
	}
	return nil
}
