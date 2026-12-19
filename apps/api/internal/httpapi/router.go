// Package httpapi monta o roteador HTTP e os handlers de infraestrutura.
package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/labstack/echo/v4/middleware"

	"github.com/rafabene/avantpro-prospecta/apps/api/internal/api"
	"github.com/rafabene/avantpro-prospecta/apps/api/internal/auth"
	"github.com/rafabene/avantpro-prospecta/apps/api/internal/config"
	"github.com/rafabene/avantpro-prospecta/apps/api/internal/docs"
	"github.com/rafabene/avantpro-prospecta/apps/api/internal/store"
	"github.com/rafabene/avantpro-prospecta/apps/api/internal/webui"
)

// HealthChecker é o que o /health/ready precisa checar.
type HealthChecker interface {
	Ping(ctx context.Context) error
}

// Banco é o que a API precisa do PostgreSQL: prontidão, login e sessão.
type Banco interface {
	HealthChecker
	Users
	auth.SessionRepository
}

// NewRouter devolve o Echo configurado.
func NewRouter(cfg *config.Config, log *slog.Logger, db Banco) *echo.Echo {
	e := echo.New()
	e.HideBanner = true
	e.HidePort = true

	e.Use(middleware.Recover())
	e.Use(middleware.RequestID())
	e.Use(structuredLog(log))
	e.Use(middleware.CORSWithConfig(middleware.CORSConfig{
		AllowOrigins:     []string{cfg.CORSOrigin},
		AllowMethods:     []string{http.MethodGet, http.MethodPost, http.MethodPatch, http.MethodPut, http.MethodDelete},
		AllowHeaders:     []string{"Content-Type", "X-CSRF-Token", "X-Request-Id"},
		ExposeHeaders:    []string{"Retry-After"},
		AllowCredentials: true,
	}))
	e.Use(securityHeaders)

	// Vivo é o processo, e só: liveness que depende de banco reinicia o que está saudável.
	e.GET("/health/live", func(c echo.Context) error {
		return c.JSON(http.StatusOK, liveReport{Status: stateOK})
	})

	e.GET("/health/ready", readyHandler(cfg, log, db))

	// A spec embutida é a mesma que gera o código: não tem como divergir do contrato.
	e.GET("/api/openapi.json", func(c echo.Context) error {
		spec, err := api.GetSpecJSON()
		if err != nil {
			return err
		}
		c.Response().Header().Set("Cache-Control", "no-cache")
		return c.Blob(http.StatusOK, "application/json", spec)
	})

	// Visualizador só em desenvolvimento: em produção, schema exposto é mapa para quem
	// procura rota esquecida.
	if cfg.Environment == "development" {
		e.GET("/api/docs", docs.Pagina)
		e.GET("/api/docs/swagger-ui-bundle.js", docs.Bundle)
		e.GET("/api/docs/swagger-ui.css", docs.Estilo)
	}

	// Sessão: login e logout do contrato (ADR-018).
	authn := &authenticator{
		users:    db,
		sessions: auth.NewSessionService(db, cfg.SessionIdleTTL, cfg.SessionAbsoluteTTL, nil),
		throttle: auth.NewLoginThrottle(auth.DefaultLoginPolicy(), nil),
		duration: cfg.SessionAbsoluteTTL,
		logger:   log,
	}
	e.POST("/api/v1/sessions", authn.createSession)
	e.DELETE("/api/v1/sessions", authn.endSession)

	// Troca da própria senha: única rota protegida liberada com senha temporária.
	e.PUT("/api/v1/sessions/password", authn.changePassword, authn.withSession)

	// Gestão de usuário (admin), bloqueada até a senha temporária virar própria. A
	// autorização default-deny e por objeto entra na #24 e troca este requireRole.
	usuarios := e.Group("/api/v1/users", authn.withSession, denyTemporaryPassword, requireRole("admin"))
	usuarios.POST("", authn.createUser)
	usuarios.POST("/:id/password-reset", authn.resetUserPassword)

	// Rotas de negócio entram nos handlers gerados a partir do contrato.
	group := e.Group("/api/v1")
	group.GET("/ping", func(c echo.Context) error {
		return c.JSON(http.StatusOK, map[string]string{"status": "ok"})
	})

	// Front embutido (ADR-020). Vem por último: rota de API tem precedência e o
	// fallback da SPA não pode engolir /api, /health nem /webhooks.
	front := webui.NewHandler()
	e.GET("/*", front)
	e.HEAD("/*", front)

	return e
}

func securityHeaders(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c echo.Context) error {
		h := c.Response().Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Frame-Options", "DENY")
		return next(c)
	}
}

func structuredLog(log *slog.Logger) echo.MiddlewareFunc {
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
				"duration_ms", time.Since(ini).Milliseconds(),
				"request_id", c.Response().Header().Get(echo.HeaderXRequestID),
			)
			return err
		}
	}
}

var _ Banco = (*store.Postgres)(nil)
