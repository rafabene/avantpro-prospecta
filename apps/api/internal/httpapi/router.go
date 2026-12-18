// Package httpapi monta o roteador HTTP e os handlers de infraestrutura.
package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/labstack/echo/v4/middleware"

	"github.com/rafabene/avantpro-prospecta/apps/api/internal/config"
	"github.com/rafabene/avantpro-prospecta/apps/api/internal/store"
	"github.com/rafabene/avantpro-prospecta/apps/api/internal/webui"
)

// Verificador é o que o /health/ready precisa checar.
type Verificador interface {
	Ping(ctx context.Context) error
}

// NovoRoteador devolve o Echo configurado.
func NovoRoteador(cfg *config.Config, log *slog.Logger, banco Verificador) *echo.Echo {
	e := echo.New()
	e.HideBanner = true
	e.HidePort = true

	e.Use(middleware.Recover())
	e.Use(middleware.RequestID())
	e.Use(registroEstruturado(log))
	e.Use(middleware.CORSWithConfig(middleware.CORSConfig{
		AllowOrigins:     []string{cfg.OrigemCORS},
		AllowMethods:     []string{http.MethodGet, http.MethodPost, http.MethodPatch, http.MethodDelete},
		AllowHeaders:     []string{"Content-Type", "X-CSRF-Token", "X-Request-Id"},
		AllowCredentials: true,
	}))
	e.Use(cabecalhosSeguranca)

	e.GET("/health/live", func(c echo.Context) error {
		return c.String(http.StatusOK, "ok")
	})

	e.GET("/health/ready", func(c echo.Context) error {
		ctx, cancel := context.WithTimeout(c.Request().Context(), 2*time.Second)
		defer cancel()
		if err := banco.Ping(ctx); err != nil {
			log.WarnContext(ctx, "prontidão falhou", "dependencia", "banco")
			return c.String(http.StatusServiceUnavailable, "banco indisponível")
		}
		return c.String(http.StatusOK, "ok")
	})

	// Rotas de negócio entram nos handlers gerados a partir do contrato.
	grupo := e.Group("/api/v1")
	grupo.GET("/ping", func(c echo.Context) error {
		return c.JSON(http.StatusOK, map[string]string{"status": "ok"})
	})

	// Front embutido (ADR-020). Vem por último: rota de API tem precedência e o
	// fallback da SPA não pode engolir /api, /health nem /webhooks.
	front := webui.NovoHandler()
	e.GET("/*", front)
	e.HEAD("/*", front)

	return e
}

func cabecalhosSeguranca(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c echo.Context) error {
		h := c.Response().Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Frame-Options", "DENY")
		return next(c)
	}
}

func registroEstruturado(log *slog.Logger) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			ini := time.Now()
			err := next(c)
			status := c.Response().Status
			nivel := slog.LevelInfo
			if status >= 500 {
				nivel = slog.LevelError
			} else if status >= 400 {
				nivel = slog.LevelWarn
			}
			log.Log(c.Request().Context(), nivel, "requisição concluída",
				"method", c.Request().Method,
				"path", c.Request().URL.Path,
				"http_status", status,
				"duracao_ms", time.Since(ini).Milliseconds(),
				"request_id", c.Response().Header().Get(echo.HeaderXRequestID),
			)
			return err
		}
	}
}

var _ Verificador = (*store.Postgres)(nil)
