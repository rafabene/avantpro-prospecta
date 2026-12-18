package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/labstack/echo/v4"

	"github.com/rafabene/avantpro-prospecta/apps/api/internal/config"
)

// state é o que /health/ready devolve por dependência: ok ou fail, nada mais.
// Versão, host e erro interno ficam no log, nunca na resposta
// (standards/observabilidade.md).
const (
	stateOK      = "ok"
	stateFailure = "fail"
)

// healthReport é o relatório de prontidão: estado geral e o de cada dependência.
type healthReport struct {
	Status       string            `json:"status"`
	Dependencies map[string]string `json:"dependencies"`
}

// liveReport responde só "estou vivo". Sem versão, uptime ou dependência: campo novo aqui
// vira contrato e, pior, motivo para o orquestrador reiniciar processo saudável.
type liveReport struct {
	Status string `json:"status"`
}

func readyHandler(cfg *config.Config, log *slog.Logger, db HealthChecker) echo.HandlerFunc {
	return func(c echo.Context) error {
		ctx, cancel := context.WithTimeout(c.Request().Context(), 2*time.Second)
		defer cancel()

		dependencies := map[string]string{
			"database":   stateOf(db.Ping(ctx)),
			"credential": stateOf(checkCredential(cfg)),
		}

		report := healthReport{Status: stateOK, Dependencies: dependencies}
		code := http.StatusOK
		for name, state := range dependencies {
			if state == stateFailure {
				report.Status = stateFailure
				code = http.StatusServiceUnavailable
				log.WarnContext(ctx, "prontidão falhou", "dependency", name)
			}
		}

		return c.JSON(code, report)
	}
}

func stateOf(err error) string {
	if err != nil {
		return stateFailure
	}
	return stateOK
}

// checkCredential existe para o dia em que o segredo for rotacionado sem reiniciar
// (secret store). Sem canal configurado — desenvolvimento local — não há credencial a
// exigir.
func checkCredential(cfg *config.Config) error {
	if cfg.ChannelProvider == "" {
		return nil
	}
	if cfg.ChannelToken == "" || cfg.WebhookSecret == "" {
		return errors.New("credencial do canal ausente")
	}
	return nil
}
