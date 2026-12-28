// Package config carrega e valida a configuração da aplicação.
//
// Regra: falhar na startup, com todos os erros juntos, e sem default no código. O valor de
// desenvolvimento vive no .env.example (ADR-022); o contrato de cada variável vive em
// spec.go.
package config

import (
	"errors"
	"fmt"
	"os"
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
	// ChannelBaseURL é o endereço do provedor: o valor de produção vive no `.env`, e o e2e e o
	// desenvolvimento apontam para o provedor falso.
	ChannelBaseURL string
	ChannelToken   string
	PhoneNumberID  string
	WABAID         string
	// WebhookSecrets é um por webhook: o provedor emite o segredo na criação de cada um, e o
	// produto cria dois (conversas e monitoramento).
	WebhookSecrets []string
	// TemplateCosts é o custo estimado de cada categoria de template, em centavos de real
	// (ADR-001): o provedor não informa preço, e a tabela da Meta muda — o valor é configuração.
	// Categoria que não está aqui não tem preço conhecido, e o catálogo a devolve sem custo.
	TemplateCosts map[string]int

	WorkerEnabled bool
	WorkerBatch   int

	LLMModel      string
	LLMTimeout    time.Duration
	LLMAPIKey     string
	MediaBucket   string
	MediaMaxBytes int64

	SessionIdleTTL     time.Duration
	SessionAbsoluteTTL time.Duration
	CORSOrigin         string

	// PosseTTL é quanto a posse da conversa vale sem heartbeat, e PosseVarreduraIntervalo é de
	// quanto em quanto a vencida volta à fila (ADR-005).
	PosseTTL                time.Duration
	PosseVarreduraIntervalo time.Duration

	// EventoRetencao é por quanto tempo os eventos de tempo real são guardados para a reconexão
	// do SSE (ADR-006). Mais que isso, a varredura os apaga: a tabela não cresce sem limite.
	EventoRetencao time.Duration
}

// ValidationErrors agrega os problemas encontrados na validação.
type ValidationErrors []string

func (e ValidationErrors) Error() string {
	return "configuração inválida:\n- " + strings.Join(e, "\n- ")
}

// Load lê o ambiente, valida contra o Spec e devolve a configuração.
//
// Não existe valor padrão: variável ausente é erro, listado junto com os demais. Default
// silencioso não gera erro — gera diagnóstico errado em produção.
func Load() (*Config, error) {
	cfg := &Config{}
	var problems ValidationErrors

	for _, v := range Spec {
		raw := strings.TrimSpace(os.Getenv(v.Name))
		if raw == "" {
			if v.Required(cfg) {
				problems = append(problems, fmt.Sprintf("%s: obrigatória (%s)", v.Name, v.Accepts))
			}
			continue
		}
		if err := v.Set(cfg, raw); err != nil {
			problems = append(problems, fmt.Sprintf("%s: %v", v.Name, err))
		}
	}

	problems = append(problems, checksEntreCampos(cfg)...)

	if len(problems) > 0 {
		return nil, problems
	}
	return cfg, nil
}

// checksEntreCampos cobre o que o Spec não sabe expressar: par obrigatório e coerência
// entre valores.
func checksEntreCampos(cfg *Config) ValidationErrors {
	var problems ValidationErrors

	if (cfg.LLMAPIKey == "") != (cfg.LLMModel == "") {
		problems = append(problems, "LLM_API_KEY e LLM_MODEL: as duas ou nenhuma")
	}

	return problems
}

// Validate lê o ambiente atual sem devolver a configuração, para o alvo config-check.
func Validate() error {
	_, err := Load()
	if err != nil {
		var problems ValidationErrors
		if errors.As(err, &problems) {
			return problems
		}
		return err
	}
	return nil
}
