// Package config carrega e valida a configuração da aplicação.
//
// Regra: falhar na startup, com todos os erros juntos. Nada de os.Getenv espalhado.
package config

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config é a configuração tipada da aplicação.
type Config struct {
	Environment string
	Port        string
	LogLevel    string

	SchoolTimezone *time.Location

	DatabaseURL string

	ChannelProvider string
	ChannelToken    string
	PhoneNumberID   string
	WABAID          string
	WebhookSecret   string

	WorkerEnabled bool
	WorkerBatch   int

	LLMModel   string
	LLMTimeout time.Duration
	LLMAPIKey  string

	SessionIdleTTL     time.Duration
	SessionAbsoluteTTL time.Duration
	CORSOrigin         string
}

// ValidationErrors agrega os problemas encontrados na validação.
type ValidationErrors []string

func (e ValidationErrors) Error() string {
	return "configuração inválida:\n- " + strings.Join(e, "\n- ")
}

// Carregar lê o ambiente, valida e devolve a configuração.
func Load() (*Config, error) {
	var problems ValidationErrors

	env := get("ENVIRONMENT", "development")
	if env != "development" && env != "staging" && env != "production" {
		problems = append(problems, fmt.Sprintf("ENVIRONMENT=%q: use development, staging ou production", env))
	}

	cfg := &Config{
		Environment:     env,
		Port:            get("PORT", "8080"),
		LogLevel:        get("LOG_LEVEL", "info"),
		DatabaseURL:     get("DATABASE_URL", ""),
		ChannelProvider: get("WA_PROVIDER", ""),
		ChannelToken:    get("WA_TOKEN", ""),
		PhoneNumberID:   get("WA_PHONE_NUMBER_ID", ""),
		WABAID:          get("WA_WABA_ID", ""),
		WebhookSecret:   get("WA_HMAC_SECRET", ""),
	}

	if cfg.DatabaseURL == "" {
		problems = append(problems, "DATABASE_URL: obrigatória")
	}

	// Fuso da escola: todo cálculo de horário depende dele.
	fuso, err := time.LoadLocation(get("SCHOOL_TIMEZONE", "America/Sao_Paulo"))
	if err != nil {
		problems = append(problems, fmt.Sprintf("SCHOOL_TIMEZONE=%q: esperado identificador IANA, ex. America/Sao_Paulo", get("SCHOOL_TIMEZONE", "")))
	}
	cfg.SchoolTimezone = fuso

	if v := get("LOG_LEVEL", "info"); !oneOf(v, "debug", "info", "warn", "error") {
		problems = append(problems, fmt.Sprintf("LOG_LEVEL=%q: use debug, info, warn ou error", v))
	}

	cfg.WorkerEnabled, err = getBool("FOLLOWUP_WORKER_ENABLED", true)
	if err != nil {
		problems = append(problems, err.Error())
	}
	cfg.WorkerBatch, err = getInt("FOLLOWUP_BATCH_SIZE", 10)
	if err != nil {
		problems = append(problems, err.Error())
	}

	// Canal só é obrigatório quando há provedor configurado.
	if cfg.ChannelProvider != "" {
		if cfg.ChannelToken == "" {
			problems = append(problems, "WA_TOKEN: obrigatória quando WA_PROVIDER está definido")
		}
		if cfg.WebhookSecret == "" {
			problems = append(problems, "WA_HMAC_SECRET: obrigatória quando WA_PROVIDER está definido")
		}
	}

	cfg.LLMAPIKey = get("LLM_API_KEY", "")
	cfg.LLMModel = get("LLM_MODEL", "")
	cfg.LLMTimeout, err = getDuration("LLM_TIMEOUT_MS", 3*time.Second)
	if err != nil {
		problems = append(problems, err.Error())
	}
	if cfg.LLMAPIKey != "" && cfg.LLMModel == "" {
		problems = append(problems, "LLM_MODEL: obrigatória quando LLM_API_KEY está definida")
	}

	cfg.SessionIdleTTL, err = getDuration("SESSION_TTL_IDLE", 30*time.Minute)
	if err != nil {
		problems = append(problems, err.Error())
	}
	cfg.SessionAbsoluteTTL, err = getDuration("SESSION_TTL_ABSOLUTE", 168*time.Hour)
	if err != nil {
		problems = append(problems, err.Error())
	}
	cfg.CORSOrigin = get("ALLOWED_ORIGIN", "http://localhost:5173")

	if len(problems) > 0 {
		return nil, errors.Join(problems)
	}
	return cfg, nil
}

func get(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func getBool(key string, fallback bool) (bool, error) {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback, nil
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return fallback, fmt.Errorf("%s=%q: esperado booleano (true/false)", key, v)
	}
	return b, nil
}

func getInt(key string, fallback int) (int, error) {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return fallback, fmt.Errorf("%s=%q: esperado inteiro", key, v)
	}
	return n, nil
}

func getDuration(key string, fallback time.Duration) (time.Duration, error) {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback, nil
	}
	// Aceita "3000" (milissegundos) ou duração Go ("3s", "30m").
	if n, err := strconv.Atoi(v); err == nil {
		return time.Duration(n) * time.Millisecond, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return fallback, fmt.Errorf("%s=%q: esperado duração (ex. 30m) ou número em ms", key, v)
	}
	return d, nil
}

func oneOf(value string, accepted ...string) bool {
	for _, item := range accepted {
		if value == item {
			return true
		}
	}
	return false
}
