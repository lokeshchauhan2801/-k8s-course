// Package config loads application settings from environment variables.
package config

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config holds every setting the application needs. Values come from the
// environment so the same binary runs locally, in tests and in Compose.
type Config struct {
	Env      string // development | production
	HTTPAddr string
	LogLevel string

	DatabaseURL string

	JWTSecret       string
	AccessTokenTTL  time.Duration
	RefreshTokenTTL time.Duration

	AdminEmail    string
	AdminPassword string
	AdminName     string

	// LLM settings. LLM_BASE_URL points at any OpenAI-compatible API
	// (Ollama: http://localhost:11434/v1, inside Compose: http://ollama:11434/v1).
	LLMBaseURL string
	LLMAPIKey  string
	LLMModel   string
	LLMTimeout time.Duration

	AgentMaxSteps    int
	TriageEnabled    bool
	TriageWorkers    int
	TriageQueueSize  int
	TriageTimeout    time.Duration
	TriageSweepEvery time.Duration

	CORSOrigins    []string
	RateLimitRPS   float64
	RateLimitBurst int
	AuthRateRPM    int // requests per minute per IP on /auth/*
	TrustProxy     bool

	ShutdownTimeout time.Duration
}

// Load reads the configuration from the environment and validates it.
func Load() (Config, error) {
	var errs []error
	c := Config{
		Env:      str("APP_ENV", "development"),
		HTTPAddr: str("HTTP_ADDR", ":8080"),
		LogLevel: str("LOG_LEVEL", "info"),

		DatabaseURL: str("DATABASE_URL", "postgres://helpdesk:helpdesk@localhost:5432/helpdesk?sslmode=disable"),

		JWTSecret:       str("JWT_SECRET", ""),
		AccessTokenTTL:  dur("ACCESS_TOKEN_TTL", 15*time.Minute, &errs),
		RefreshTokenTTL: dur("REFRESH_TOKEN_TTL", 7*24*time.Hour, &errs),

		AdminEmail:    str("ADMIN_EMAIL", "admin@helpdesk.local"),
		AdminPassword: str("ADMIN_PASSWORD", ""),
		AdminName:     str("ADMIN_NAME", "Admin"),

		LLMBaseURL: strings.TrimRight(str("LLM_BASE_URL", "http://localhost:11434/v1"), "/"),
		LLMAPIKey:  str("LLM_API_KEY", ""),
		LLMModel:   str("LLM_MODEL", "llama3.1:8b"),
		LLMTimeout: dur("LLM_TIMEOUT", 120*time.Second, &errs),

		AgentMaxSteps:    num("AGENT_MAX_STEPS", 8, &errs),
		TriageEnabled:    boolean("TRIAGE_ENABLED", true, &errs),
		TriageWorkers:    num("TRIAGE_WORKERS", 2, &errs),
		TriageQueueSize:  num("TRIAGE_QUEUE_SIZE", 100, &errs),
		TriageTimeout:    dur("TRIAGE_TIMEOUT", 5*time.Minute, &errs),
		TriageSweepEvery: dur("TRIAGE_SWEEP_INTERVAL", 30*time.Second, &errs),

		CORSOrigins:    list("CORS_ORIGINS", []string{"http://localhost:3000"}),
		RateLimitRPS:   float("RATE_LIMIT_RPS", 10, &errs),
		RateLimitBurst: num("RATE_LIMIT_BURST", 20, &errs),
		AuthRateRPM:    num("AUTH_RATE_LIMIT_PER_MIN", 20, &errs),
		TrustProxy:     boolean("TRUST_PROXY", false, &errs),

		ShutdownTimeout: dur("SHUTDOWN_TIMEOUT", 20*time.Second, &errs),
	}

	if c.JWTSecret == "" {
		if c.Env == "production" {
			errs = append(errs, errors.New("JWT_SECRET is required in production"))
		}
		c.JWTSecret = "dev-only-insecure-secret-change-me"
	}
	if c.Env == "production" && len(c.JWTSecret) < 32 {
		errs = append(errs, errors.New("JWT_SECRET must be at least 32 characters in production"))
	}
	if c.DatabaseURL == "" {
		errs = append(errs, errors.New("DATABASE_URL is required"))
	}
	if c.LLMModel == "" {
		errs = append(errs, errors.New("LLM_MODEL is required"))
	}
	if c.AgentMaxSteps < 1 {
		errs = append(errs, errors.New("AGENT_MAX_STEPS must be >= 1"))
	}
	if c.TriageWorkers < 1 {
		errs = append(errs, errors.New("TRIAGE_WORKERS must be >= 1"))
	}
	if c.TriageQueueSize < 1 {
		errs = append(errs, errors.New("TRIAGE_QUEUE_SIZE must be >= 1"))
	}
	return c, errors.Join(errs...)
}

func str(key, def string) string {
	if v, ok := os.LookupEnv(key); ok {
		return strings.TrimSpace(v)
	}
	return def
}

func num(key string, def int, errs *[]error) int {
	v := str(key, "")
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		*errs = append(*errs, fmt.Errorf("%s: %q is not an integer", key, v))
		return def
	}
	return n
}

func float(key string, def float64, errs *[]error) float64 {
	v := str(key, "")
	if v == "" {
		return def
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil {
		*errs = append(*errs, fmt.Errorf("%s: %q is not a number", key, v))
		return def
	}
	return f
}

func dur(key string, def time.Duration, errs *[]error) time.Duration {
	v := str(key, "")
	if v == "" {
		return def
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		*errs = append(*errs, fmt.Errorf("%s: %q is not a duration", key, v))
		return def
	}
	return d
}

func boolean(key string, def bool, errs *[]error) bool {
	v := str(key, "")
	if v == "" {
		return def
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		*errs = append(*errs, fmt.Errorf("%s: %q is not a boolean", key, v))
		return def
	}
	return b
}

func list(key string, def []string) []string {
	v := str(key, "")
	if v == "" {
		return def
	}
	var out []string
	for _, p := range strings.Split(v, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
