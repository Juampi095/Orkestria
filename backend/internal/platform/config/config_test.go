package config

import (
	"log/slog"
	"maps"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"
)

// envFrom simula variables de entorno a partir de un mapa.
func envFrom(vars map[string]string) func(string) string {
	return func(key string) string { return vars[key] }
}

// required son las variables mínimas para que Load funcione.
func required(extra map[string]string) map[string]string {
	env := map[string]string{
		"DATABASE_URL":    "postgres://localhost/db",
		"JWT_SIGNING_KEY": "0123456789abcdef0123456789abcdef",
	}
	maps.Copy(env, extra)
	return env
}

func TestLoadAppliesDefaults(t *testing.T) {
	cfg, err := Load(envFrom(required(nil)))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if cfg.HTTPAddr != ":8080" {
		t.Errorf("HTTPAddr = %q, want :8080", cfg.HTTPAddr)
	}
	if cfg.LogLevel != slog.LevelInfo {
		t.Errorf("LogLevel = %v, want INFO", cfg.LogLevel)
	}
	if cfg.ShutdownTimeout != 10*time.Second {
		t.Errorf("ShutdownTimeout = %v, want 10s", cfg.ShutdownTimeout)
	}
	if cfg.TokenTTL != 30*time.Minute || cfg.MaxSession != 8*time.Hour {
		t.Errorf("TokenTTL, MaxSession = %v, %v; want 30m, 8h", cfg.TokenTTL, cfg.MaxSession)
	}
	if cfg.WorkerConcurrency != 2 {
		t.Errorf("WorkerConcurrency = %d, want 2", cfg.WorkerConcurrency)
	}
	if cfg.HTTPEgressAllowedCIDRs != nil {
		t.Errorf("HTTPEgressAllowedCIDRs = %v, want none", cfg.HTTPEgressAllowedCIDRs)
	}
	if string(cfg.JWTSigningKey) != "0123456789abcdef0123456789abcdef" {
		t.Error("JWTSigningKey not loaded")
	}
}

func TestLoadReadsOverrides(t *testing.T) {
	cfg, err := Load(envFrom(required(map[string]string{
		"HTTP_ADDR":          "127.0.0.1:9000",
		"LOG_LEVEL":          "DEBUG",
		"SHUTDOWN_TIMEOUT":   "3s",
		"AUTH_TOKEN_TTL":     "15m",
		"AUTH_MAX_SESSION":   "2h",
		"WORKER_CONCURRENCY": "0",
	})))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if cfg.HTTPAddr != "127.0.0.1:9000" {
		t.Errorf("HTTPAddr = %q", cfg.HTTPAddr)
	}
	if cfg.LogLevel != slog.LevelDebug {
		t.Errorf("LogLevel = %v, want DEBUG", cfg.LogLevel)
	}
	if cfg.ShutdownTimeout != 3*time.Second {
		t.Errorf("ShutdownTimeout = %v, want 3s", cfg.ShutdownTimeout)
	}
	if cfg.TokenTTL != 15*time.Minute || cfg.MaxSession != 2*time.Hour {
		t.Errorf("TokenTTL, MaxSession = %v, %v; want 15m, 2h", cfg.TokenTTL, cfg.MaxSession)
	}
	if cfg.WorkerConcurrency != 0 {
		t.Errorf("WorkerConcurrency = %d, want 0 (workers off)", cfg.WorkerConcurrency)
	}
}

func TestLoadRejectsInvalidValues(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		wantErr string
	}{
		{"missing database url", map[string]string{"JWT_SIGNING_KEY": "k"}, "DATABASE_URL is required"},
		{"missing signing key", map[string]string{"DATABASE_URL": "x"}, "JWT_SIGNING_KEY is required"},
		{"unknown log level", required(map[string]string{"LOG_LEVEL": "verbose"}), "LOG_LEVEL"},
		{"unparsable shutdown timeout", required(map[string]string{"SHUTDOWN_TIMEOUT": "ten"}), "SHUTDOWN_TIMEOUT"},
		{"non positive shutdown timeout", required(map[string]string{"SHUTDOWN_TIMEOUT": "0s"}), "must be positive"},
		{"unparsable token ttl", required(map[string]string{"AUTH_TOKEN_TTL": "soon"}), "AUTH_TOKEN_TTL"},
		{"worker concurrency not a number", required(map[string]string{"WORKER_CONCURRENCY": "two"}), "WORKER_CONCURRENCY must be an integer between 0 and 8"},
		{"negative worker concurrency", required(map[string]string{"WORKER_CONCURRENCY": "-1"}), "WORKER_CONCURRENCY"},
		{"too many workers", required(map[string]string{"WORKER_CONCURRENCY": "9"}), "WORKER_CONCURRENCY"},
		{"unknown AI provider", required(map[string]string{"AI_PROVIDER": "openai"}), "AI_PROVIDER"},
		{"gemini without a key", required(map[string]string{"AI_PROVIDER": "gemini", "GEMINI_API_KEY": " "}), "GEMINI_API_KEY is required"},
		{"negative max session", required(map[string]string{"AUTH_MAX_SESSION": "-1h"}), "AUTH_MAX_SESSION must be positive"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Load(envFrom(tt.env))
			if err == nil {
				t.Fatal("expected error, got nil")
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("error %q does not contain %q", err, tt.wantErr)
			}
		})
	}
}

func TestLoadReportsAllErrorsAtOnce(t *testing.T) {
	_, err := Load(envFrom(map[string]string{"LOG_LEVEL": "verbose", "SHUTDOWN_TIMEOUT": "ten"}))
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	for _, want := range []string{"DATABASE_URL", "JWT_SIGNING_KEY", "LOG_LEVEL", "SHUTDOWN_TIMEOUT"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %s", err, want)
		}
	}
}

func TestLoadBaseDoesNotRequireAPISecrets(t *testing.T) {
	base, err := LoadBase(envFrom(map[string]string{"DATABASE_URL": "postgres://localhost/db", "LOG_LEVEL": "warn"}))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if base.DatabaseURL != "postgres://localhost/db" || base.LogLevel != slog.LevelWarn {
		t.Errorf("base = %+v", base)
	}
	if _, err := LoadBase(envFrom(nil)); err == nil || !strings.Contains(err.Error(), "DATABASE_URL") {
		t.Errorf("error = %v, want missing DATABASE_URL", err)
	}
}

func TestLoadAIProvider(t *testing.T) {
	const key = "test-key-not-real"
	tests := map[string]struct {
		env                  map[string]string
		provider, key, model string
	}{
		"mock by default, even with a key": {map[string]string{"GEMINI_API_KEY": key}, AIProviderMock, "", ""},
		"explicit mock":                    {map[string]string{"AI_PROVIDER": "mock"}, AIProviderMock, "", ""},
		"gemini": {map[string]string{"AI_PROVIDER": "gemini", "GEMINI_API_KEY": " " + key + "\r"},
			AIProviderGemini, key, "gemini-3.5-flash-lite"},
		"gemini with another model": {map[string]string{"AI_PROVIDER": "gemini", "GEMINI_API_KEY": key, "GEMINI_MODEL": "other"},
			AIProviderGemini, key, "other"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			cfg, err := Load(envFrom(required(tt.env)))
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if cfg.AIProvider != tt.provider || cfg.GeminiAPIKey != tt.key || cfg.GeminiModel != tt.model {
				t.Errorf("provider, key, model = %q, %q, %q", cfg.AIProvider, cfg.GeminiAPIKey, cfg.GeminiModel)
			}
		})
	}
}

func TestLoadReadsEgressExceptions(t *testing.T) {
	cfg, err := Load(envFrom(required(map[string]string{
		"HTTP_EGRESS_ALLOWED_CIDRS": " 172.18.0.5/16 , fd00::1/8,10.0.0.0/8",
	})))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := []netip.Prefix{
		netip.MustParsePrefix("172.18.0.0/16"),
		netip.MustParsePrefix("fd00::/8"),
		netip.MustParsePrefix("10.0.0.0/8"),
	}
	if !slices.Equal(cfg.HTTPEgressAllowedCIDRs, want) {
		t.Errorf("HTTPEgressAllowedCIDRs = %v, want %v", cfg.HTTPEgressAllowedCIDRs, want)
	}
	if cfg, err := Load(envFrom(required(map[string]string{"HTTP_EGRESS_ALLOWED_CIDRS": "  "}))); err != nil || cfg.HTTPEgressAllowedCIDRs != nil {
		t.Errorf("blank list = %v, %v; want no exceptions", cfg.HTTPEgressAllowedCIDRs, err)
	}
}

func TestLoadRejectsInvalidEgressExceptions(t *testing.T) {
	tests := map[string]string{
		"not a range":    "10.0.0.1",
		"garbage":        "localhost",
		"empty item":     "10.0.0.0/8,",
		"all IPv4":       "0.0.0.0/0",
		"all IPv6":       "::/0",
		"zone":           "fe80::1%eth0/64",
		"bits too large": "10.0.0.0/33",
	}
	for name, value := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := Load(envFrom(required(map[string]string{"HTTP_EGRESS_ALLOWED_CIDRS": value})))
			if err == nil || !strings.Contains(err.Error(), "HTTP_EGRESS_ALLOWED_CIDRS") {
				t.Errorf("err = %v, want an error naming the variable", err)
			}
		})
	}
}
