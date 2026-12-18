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

// estado é o que /health/ready devolve por dependência: ok ou falha, nada mais.
// Versão, host e erro interno ficam no log, nunca na resposta
// (standards/observabilidade.md).
const (
	estadoOK    = "ok"
	estadoFalha = "falha"
)

// saude é o relatório de prontidão: estado geral e o de cada dependência.
type saude struct {
	Status       string            `json:"status"`
	Dependencias map[string]string `json:"dependencias"`
}

func prontoParaTrafego(cfg *config.Config, log *slog.Logger, banco Verificador) echo.HandlerFunc {
	return func(c echo.Context) error {
		ctx, cancel := context.WithTimeout(c.Request().Context(), 2*time.Second)
		defer cancel()

		dependencias := map[string]string{
			"banco":      estadoDe(banco.Ping(ctx)),
			"credencial": estadoDe(confereCredencial(cfg)),
		}

		relatorio := saude{Status: estadoOK, Dependencias: dependencias}
		codigo := http.StatusOK
		for nome, estado := range dependencias {
			if estado == estadoFalha {
				relatorio.Status = estadoFalha
				codigo = http.StatusServiceUnavailable
				log.WarnContext(ctx, "prontidão falhou", "dependencia", nome)
			}
		}

		return c.JSON(codigo, relatorio)
	}
}

func estadoDe(err error) string {
	if err != nil {
		return estadoFalha
	}
	return estadoOK
}

// confereCredencial existe para o dia em que o segredo for rotacionado sem reiniciar
// (secret store). Sem canal configurado — desenvolvimento local — não há credencial a
// exigir.
func confereCredencial(cfg *config.Config) error {
	if cfg.ProvedorCanal == "" {
		return nil
	}
	if cfg.TokenCanal == "" || cfg.SegredoWebhook == "" {
		return errors.New("credencial do canal ausente")
	}
	return nil
}
