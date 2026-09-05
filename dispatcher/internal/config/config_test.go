package config

import (
	"strings"
	"testing"
)

func TestLoadFromEnvDefaultsHTTPAndRouterConfig(t *testing.T) {
	want := Config{
		HTTPAddr:             ":8080",
		RouterTopK:           3,
		RouterMinScore:       0.20,
		RouterAmbiguityDelta: 0.05,
	}
	cfg := LoadFromEnv()
	if cfg.HTTPAddr != want.HTTPAddr || cfg.RouterTopK != want.RouterTopK ||
		cfg.RouterMinScore != want.RouterMinScore || cfg.RouterAmbiguityDelta != want.RouterAmbiguityDelta {
		t.Fatalf("LoadFromEnv() HTTP/router fields = %#v, want %#v", cfg, want)
	}
}

func TestLoadFromEnvHTTPAndRouterConfig(t *testing.T) {
	t.Setenv("HTTP_ADDR", "127.0.0.1:9090")
	t.Setenv("ROUTER_TOP_K", "7")
	t.Setenv("ROUTER_MIN_SCORE", "0.75")
	t.Setenv("ROUTER_AMBIGUITY_DELTA", "0.125")

	cfg := LoadFromEnv()
	if cfg.HTTPAddr != "127.0.0.1:9090" || cfg.RouterTopK != 7 ||
		cfg.RouterMinScore != 0.75 || cfg.RouterAmbiguityDelta != 0.125 {
		t.Fatalf("LoadFromEnv() HTTP/router fields = %#v", cfg)
	}
}

func TestConfigValidateHTTPAndRouterConfig(t *testing.T) {
	tests := []struct {
		name string
		cfg  Config
		want string
	}{
		{name: "blank HTTP address", cfg: Config{HTTPAddr: ""}, want: "HTTP_ADDR must not be empty"},
		{name: "topK below range", cfg: Config{HTTPAddr: ":8080", RouterTopK: 0}, want: "ROUTER_TOP_K must be between 1 and 10"},
		{name: "topK above range", cfg: Config{HTTPAddr: ":8080", RouterTopK: 11}, want: "ROUTER_TOP_K must be between 1 and 10"},
		{name: "negative minimum score", cfg: Config{HTTPAddr: ":8080", RouterTopK: 1, RouterMinScore: -1}, want: "ROUTER_MIN_SCORE must be non-negative"},
		{name: "negative ambiguity delta", cfg: Config{HTTPAddr: ":8080", RouterTopK: 1, RouterAmbiguityDelta: -1}, want: "ROUTER_AMBIGUITY_DELTA must be non-negative"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.cfg.Validate()
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("Validate() error = %v, want %q", err, tt.want)
			}
		})
	}

	for _, topK := range []int{1, 10} {
		t.Run("valid topK", func(t *testing.T) {
			cfg := DefaultConfig()
			cfg.HTTPAddr = ":8080"
			cfg.RouterTopK = topK
			if err := cfg.Validate(); err != nil {
				t.Fatalf("Validate() error = %v for RouterTopK=%d", err, topK)
			}
		})
	}
}
