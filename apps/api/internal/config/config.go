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

	FusoEscola *time.Location

	DatabaseURL string

	ProvedorCanal  string
	TokenCanal     string
	PhoneNumberID  string
	WABAID         string
	SegredoWebhook string

	WorkerLigado bool
	WorkerLote   int

	ModeloIA  string
	TimeoutIA time.Duration
	ChaveIA   string

	SessaoOciosa time.Duration
	SessaoTotal  time.Duration
	OrigemCORS   string
}

// Erros agrega os problemas encontrados na validação.
type Erros []string

func (e Erros) Error() string {
	return "configuração inválida:\n- " + strings.Join(e, "\n- ")
}

// Carregar lê o ambiente, valida e devolve a configuração.
func Carregar() (*Config, error) {
	var errs Erros

	env := ler("ENVIRONMENT", "development")
	if env != "development" && env != "staging" && env != "production" {
		errs = append(errs, fmt.Sprintf("ENVIRONMENT=%q: use development, staging ou production", env))
	}

	cfg := &Config{
		Environment:    env,
		Port:           ler("PORT", "8080"),
		LogLevel:       ler("LOG_LEVEL", "info"),
		DatabaseURL:    ler("DATABASE_URL", ""),
		ProvedorCanal:  ler("WA_PROVIDER", ""),
		TokenCanal:     ler("WA_TOKEN", ""),
		PhoneNumberID:  ler("WA_PHONE_NUMBER_ID", ""),
		WABAID:         ler("WA_WABA_ID", ""),
		SegredoWebhook: ler("WA_HMAC_SECRET", ""),
	}

	if cfg.DatabaseURL == "" {
		errs = append(errs, "DATABASE_URL: obrigatória")
	}

	// Fuso da escola: todo cálculo de horário depende dele.
	fuso, err := time.LoadLocation(ler("SCHOOL_TIMEZONE", "America/Sao_Paulo"))
	if err != nil {
		errs = append(errs, fmt.Sprintf("SCHOOL_TIMEZONE=%q: esperado identificador IANA, ex. America/Sao_Paulo", ler("SCHOOL_TIMEZONE", "")))
	}
	cfg.FusoEscola = fuso

	if v := ler("LOG_LEVEL", "info"); !umDe(v, "debug", "info", "warn", "error") {
		errs = append(errs, fmt.Sprintf("LOG_LEVEL=%q: use debug, info, warn ou error", v))
	}

	cfg.WorkerLigado, err = lerBool("FOLLOWUP_WORKER_ENABLED", true)
	if err != nil {
		errs = append(errs, err.Error())
	}
	cfg.WorkerLote, err = lerInt("FOLLOWUP_BATCH_SIZE", 10)
	if err != nil {
		errs = append(errs, err.Error())
	}

	// Canal só é obrigatório quando há provedor configurado.
	if cfg.ProvedorCanal != "" {
		if cfg.TokenCanal == "" {
			errs = append(errs, "WA_TOKEN: obrigatória quando WA_PROVIDER está definido")
		}
		if cfg.SegredoWebhook == "" {
			errs = append(errs, "WA_HMAC_SECRET: obrigatória quando WA_PROVIDER está definido")
		}
	}

	cfg.ChaveIA = ler("LLM_API_KEY", "")
	cfg.ModeloIA = ler("LLM_MODEL", "")
	cfg.TimeoutIA, err = lerDuracao("LLM_TIMEOUT_MS", 3*time.Second)
	if err != nil {
		errs = append(errs, err.Error())
	}
	if cfg.ChaveIA != "" && cfg.ModeloIA == "" {
		errs = append(errs, "LLM_MODEL: obrigatória quando LLM_API_KEY está definida")
	}

	cfg.SessaoOciosa, err = lerDuracao("SESSION_TTL_IDLE", 30*time.Minute)
	if err != nil {
		errs = append(errs, err.Error())
	}
	cfg.SessaoTotal, err = lerDuracao("SESSION_TTL_ABSOLUTE", 168*time.Hour)
	if err != nil {
		errs = append(errs, err.Error())
	}
	cfg.OrigemCORS = ler("ALLOWED_ORIGIN", "http://localhost:5173")

	if len(errs) > 0 {
		return nil, errors.Join(errs)
	}
	return cfg, nil
}

func ler(chave, padrao string) string {
	if v := strings.TrimSpace(os.Getenv(chave)); v != "" {
		return v
	}
	return padrao
}

func lerBool(chave string, padrao bool) (bool, error) {
	v := strings.TrimSpace(os.Getenv(chave))
	if v == "" {
		return padrao, nil
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return padrao, fmt.Errorf("%s=%q: esperado booleano (true/false)", chave, v)
	}
	return b, nil
}

func lerInt(chave string, padrao int) (int, error) {
	v := strings.TrimSpace(os.Getenv(chave))
	if v == "" {
		return padrao, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return padrao, fmt.Errorf("%s=%q: esperado inteiro", chave, v)
	}
	return n, nil
}

func lerDuracao(chave string, padrao time.Duration) (time.Duration, error) {
	v := strings.TrimSpace(os.Getenv(chave))
	if v == "" {
		return padrao, nil
	}
	// Aceita "3000" (milissegundos) ou duração Go ("3s", "30m").
	if n, err := strconv.Atoi(v); err == nil {
		return time.Duration(n) * time.Millisecond, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return padrao, fmt.Errorf("%s=%q: esperado duração (ex. 30m) ou número em ms", chave, v)
	}
	return d, nil
}

func umDe(v string, opcoes ...string) bool {
	for _, o := range opcoes {
		if v == o {
			return true
		}
	}
	return false
}
