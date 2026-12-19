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

	// Todo erro que escapa vira Problem; sem isto, o 404 de rota de API sai no JSON do Echo.
	e.HTTPErrorHandler = errorHandler(log)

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

	authn := &authenticator{
		users:    db,
		sessions: auth.NewSessionService(db, cfg.SessionIdleTTL, cfg.SessionAbsoluteTTL, nil),
		throttle: auth.NewLoginThrottle(auth.DefaultLoginPolicy(), nil),
		duration: cfg.SessionAbsoluteTTL,
		logger:   log,
	}

	registrarRotas(e, authn, cfg, tabelaDeRotas(cfg, log, db, authn))

	return e
}

// tabelaDeRotas é a superfície da API em dados: método, caminho, handler e quem alcança.
// Quem não está aqui não responde — por isso rota nova que esqueça a declaração não vira
// porta aberta, e o teste da tabela acusa antes do merge.
func tabelaDeRotas(cfg *config.Config, log *slog.Logger, db Banco, authn *authenticator) []rota {
	front := webui.NewHandler()

	rotas := []rota{
		// Infra: público é decisão, não esquecimento — o motivo vai ao lado.
		{
			metodo: http.MethodGet, caminho: "/health/live", handler: liveness,
			acesso: acessoPublico, motivo: "sonda do orquestrador; não pode depender de banco",
		},
		{
			metodo: http.MethodGet, caminho: "/health/ready", handler: readyHandler(cfg, log, db),
			acesso: acessoPublico, motivo: "sonda do orquestrador; precisa responder sem sessão",
		},
		{
			metodo: http.MethodGet, caminho: "/api/openapi.json", handler: specHandler,
			acesso: acessoPublico, motivo: "a spec é a mesma que gera o código; não revela rota inexistente",
		},
		{
			metodo: http.MethodGet, caminho: "/api/docs", handler: docs.Pagina,
			acesso: acessoPublico, motivo: "visualizador da spec, registrado só em desenvolvimento",
			soDesenvolvimento: true,
		},
		{
			metodo: http.MethodGet, caminho: "/api/docs/swagger-ui-bundle.js", handler: docs.Bundle,
			acesso: acessoPublico, motivo: "asset do visualizador, registrado só em desenvolvimento",
			soDesenvolvimento: true,
		},
		{
			metodo: http.MethodGet, caminho: "/api/docs/swagger-ui.css", handler: docs.Estilo,
			acesso: acessoPublico, motivo: "asset do visualizador, registrado só em desenvolvimento",
			soDesenvolvimento: true,
		},

		// Sessão (ADR-018). Login é pública; a troca de senha e o logout são as únicas
		// liberadas com senha temporária pendente.
		{
			metodo: http.MethodPost, caminho: "/api/v1/sessions", handler: authn.createSession,
			acesso: acessoPublico, motivo: "login: é a rota que cria a sessão",
		},
		{
			metodo: http.MethodDelete, caminho: "/api/v1/sessions", handler: authn.endSession,
			acesso: acessoAutenticado, senhaTemporaria: true,
		},
		{
			metodo: http.MethodPut, caminho: "/api/v1/sessions/password", handler: authn.changePassword,
			acesso: acessoAutenticado, senhaTemporaria: true,
		},

		// Gestão de usuário: só admin (ADR-018).
		{
			metodo: http.MethodPost, caminho: "/api/v1/users", handler: authn.createUser,
			acesso: acessoPorPapel, papeis: []role{roleAdmin},
		},
		{
			metodo: http.MethodPost, caminho: "/api/v1/users/:id/password-reset", handler: authn.resetUserPassword,
			acesso: acessoPorPapel, papeis: []role{roleAdmin},
		},
	}

	// Rota de API inexistente responde 404 no formato de erro **sem** passar pelo front: o
	// 404 da API é nosso, e não pode depender de o bundle estar embutido no binário.
	for _, prefixo := range []string{"/api", "/health", "/webhooks"} {
		for _, caminho := range []string{prefixo, prefixo + "/*"} {
			rotas = append(rotas, rota{
				metodo: http.MethodGet, caminho: caminho, handler: rotaInexistente,
				acesso: acessoPublico,
				motivo: "rota de API inexistente responde 404 no formato de erro",
			})
		}
	}

	// Front embutido (ADR-020), por último: o fallback da SPA atende só o que não é API.
	rotas = append(rotas,
		rota{
			metodo: http.MethodGet, caminho: "/*", handler: front,
			acesso: acessoPublico, motivo: "front embutido no binário (ADR-020)",
		},
		rota{
			metodo: http.MethodHead, caminho: "/*", handler: front,
			acesso: acessoPublico, motivo: "front embutido no binário (ADR-020)",
		},
	)

	return rotas
}

// rotaInexistente responde o 404 de rota de API no formato de erro. Existe para a API não
// depender do fallback da SPA — e para o default-deny ter resposta legível.
func rotaInexistente(c echo.Context) error {
	return problem(c, http.StatusNotFound, "NOT_FOUND", "Não encontrado", "")
}

// liveness responde só "estou vivo": nada de dependência, versão ou uptime, porque campo
// novo aqui vira contrato e motivo para reiniciar processo saudável.
func liveness(c echo.Context) error {
	return c.JSON(http.StatusOK, liveReport{Status: stateOK})
}

// specHandler serve a spec embutida, a mesma que gera o código — não há como divergir.
func specHandler(c echo.Context) error {
	spec, err := api.GetSpecJSON()
	if err != nil {
		return err
	}
	c.Response().Header().Set("Cache-Control", "no-cache")
	return c.Blob(http.StatusOK, "application/json", spec)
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
			// O erro só vira resposta depois que a pilha desenrola: sem isto, o 404 de
			// rota de API entraria no log como 200.
			if err != nil && status < http.StatusBadRequest {
				status, _, _ = classificarErro(err)
			}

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
