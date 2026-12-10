package config

import (
	"testing"
	"time"
)

func TestLoadDefaults(t *testing.T) {
	t.Setenv("APP_ENV", "development")
	c, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.LLMModel != "llama3.1:8b" || c.LLMBaseURL != "http://localhost:11434/v1" {
		t.Errorf("unexpected LLM defaults: %+v", c)
	}
	if c.AgentMaxSteps != 8 || c.TriageWorkers != 2 {
		t.Errorf("unexpected agent defaults: %+v", c)
	}
	if c.JWTSecret == "" {
		t.Error("dev JWT secret should fall back to a default")
	}
}

func TestLoadOverrides(t *testing.T) {
	t.Setenv("LLM_BASE_URL", "http://ollama:11434/v1/")
	t.Setenv("LLM_API_KEY", "k")
	t.Setenv("LLM_MODEL", "qwen2.5:7b")
	t.Setenv("ACCESS_TOKEN_TTL", "5m")
	t.Setenv("TRIAGE_ENABLED", "false")
	t.Setenv("RATE_LIMIT_RPS", "2.5")
	t.Setenv("CORS_ORIGINS", "http://a.test, http://b.test ,")
	c, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.LLMBaseURL != "http://ollama:11434/v1" {
		t.Errorf("trailing slash not trimmed: %q", c.LLMBaseURL)
	}
	if c.LLMAPIKey != "k" || c.LLMModel != "qwen2.5:7b" {
		t.Errorf("LLM overrides not applied: %+v", c)
	}
	if c.AccessTokenTTL != 5*time.Minute || c.TriageEnabled || c.RateLimitRPS != 2.5 {
		t.Errorf("overrides not applied: %+v", c)
	}
	if len(c.CORSOrigins) != 2 || c.CORSOrigins[1] != "http://b.test" {
		t.Errorf("CORS origins: %v", c.CORSOrigins)
	}
}

func TestLoadInvalid(t *testing.T) {
	t.Setenv("AGENT_MAX_STEPS", "abc")
	t.Setenv("ACCESS_TOKEN_TTL", "forever")
	t.Setenv("TRIAGE_ENABLED", "maybe")
	t.Setenv("RATE_LIMIT_RPS", "fast")
	t.Setenv("TRIAGE_WORKERS", "0")
	if _, err := Load(); err == nil {
		t.Fatal("expected validation errors")
	}
}

func TestProductionRequiresSecret(t *testing.T) {
	t.Setenv("APP_ENV", "production")
	t.Setenv("JWT_SECRET", "")
	if _, err := Load(); err == nil {
		t.Fatal("expected error for missing JWT_SECRET in production")
	}
	t.Setenv("JWT_SECRET", "short")
	if _, err := Load(); err == nil {
		t.Fatal("expected error for short JWT_SECRET in production")
	}
	t.Setenv("JWT_SECRET", "0123456789abcdef0123456789abcdef")
	if _, err := Load(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}
