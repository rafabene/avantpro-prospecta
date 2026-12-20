package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/labstack/echo/v4"

	"github.com/rafabene/avantpro-prospecta/apps/api/internal/config"
	"github.com/rafabene/avantpro-prospecta/apps/api/internal/store"
)

// state é o que /health/ready devolve por dependência: ok ou fail, nada mais.
// Versão, host e erro interno ficam no log, nunca na resposta
// (standards/observabilidade.md).
const (
	stateOK      = "ok"
	stateFailure = "fail"
	// Nunca soubemos de nada do canal: o silencio nao e "conectado".
	stateUnknown = "unknown"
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

// CanalEstado e o que o relatorio do canal precisa: o que a gente sabe da conexao do numero.
type CanalEstado interface {
	EstadoDoCanal(ctx context.Context) (store.EstadoDoCanal, bool, error)
}

// canalReport e o relatorio do canal: o estado da conexao, e o que o disse.
//
// Ele e rota propria, e **nao** uma dependencia do `ready`, de proposito: o padrao manda
// responder `503` quando uma dependencia falha, e o `503` tira a instancia de rotacao — mas um
// canal caido nao impede a API de servir o inbox. Quem olha isto e a operacao, e nao o
// orquestrador.
type canalReport struct {
	State       string `json:"state"`
	Event       string `json:"event,omitempty"`
	Reason      string `json:"reason,omitempty"`
	InitiatedBy string `json:"initiatedBy,omitempty"`
	Since       string `json:"since,omitempty"`
}

func canalHandler(log *slog.Logger, conexao CanalEstado) echo.HandlerFunc {
	return func(c echo.Context) error {
		ctx, cancel := context.WithTimeout(c.Request().Context(), 2*time.Second)
		defer cancel()

		estado, conhecido, err := conexao.EstadoDoCanal(ctx)
		if err != nil {
			log.WarnContext(ctx, "nao foi possivel ler o estado do canal", "error", err)
			return c.JSON(http.StatusServiceUnavailable, canalReport{State: stateUnknown})
		}
		if !conhecido {
			return c.JSON(http.StatusOK, canalReport{State: stateUnknown})
		}
		return c.JSON(http.StatusOK, canalReport{
			State:       estado.State,
			Event:       estado.Event,
			Reason:      estado.Reason,
			InitiatedBy: estado.InitiatedBy,
			Since:       estado.OccurredAt.UTC().Format(time.RFC3339),
		})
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
	if cfg.ChannelToken == "" || len(cfg.WebhookSecrets) == 0 {
		return errors.New("credencial do canal ausente")
	}
	return nil
}
