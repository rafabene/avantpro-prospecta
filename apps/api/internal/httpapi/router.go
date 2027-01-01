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

// Banco é o que a API precisa do PostgreSQL: prontidão, login, sessão e auditoria.
type Banco interface {
	HealthChecker
	Users
	Auditoria
	CanalEstado
	Conversas
	Politica
	Playbook
	Leads
	Eventos
	auth.SessionRepository
}

// NewRouter devolve o Echo configurado. `avisos` acorda o tempo real quando há evento novo; sem
// ele, o SSE confere o banco só no pulso.
func NewRouter(cfg *config.Config, log *slog.Logger, db Banco, canal *Canal, avisos *Avisos) *echo.Echo {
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
		AllowHeaders:     []string{"Content-Type", "X-CSRF-Token", "X-Request-Id", "Idempotency-Key"},
		ExposeHeaders:    []string{"Retry-After"},
		AllowCredentials: true,
	}))
	e.Use(securityHeaders)

	authn := &authenticator{
		users:           db,
		audit:           db,
		conversas:       db,
		politica:        db,
		playbook:        db,
		leads:           db,
		eventos:         db,
		avisos:          avisos,
		sessions:        auth.NewSessionService(db, cfg.SessionIdleTTL, cfg.SessionAbsoluteTTL, nil),
		throttle:        auth.NewLoginThrottle(auth.DefaultLoginPolicy(), nil),
		duration:        cfg.SessionAbsoluteTTL,
		ttlDaPosse:      cfg.PosseTTL,
		fuso:            cfg.SchoolTimezone,
		logger:          log,
		origemPermitida: cfg.CORSOrigin,
	}

	if canal != nil && canal.Janela != nil {
		authn.janela = canal.Janela
	}
	if canal != nil && canal.Envio != nil {
		authn.envio = canal.Envio
	}
	if canal != nil && canal.Templates != nil {
		authn.templates = canal.Templates
	}
	authn.custosDoTemplate = cfg.TemplateCosts

	registrarRotas(e, authn, cfg, tabelaDeRotas(cfg, log, db, authn, canal))

	return e
}

// tabelaDeRotas é a superfície da API em dados: método, caminho, handler e quem alcança.
// Quem não está aqui não responde — por isso rota nova que esqueça a declaração não vira
// porta aberta, e o teste da tabela acusa antes do merge.
func tabelaDeRotas(cfg *config.Config, log *slog.Logger, db Banco, authn *authenticator, canal *Canal) []rota {
	front := webui.NewHandler()

	// Cada linha declara o próprio acesso, e o porquê vai **na linha** — quem lê uma só não
	// deve precisar subir para um comentário de bloco. O teste cruza estas declarações com
	// o `security` do contrato.
	rotas := []rota{
		{
			metodo: http.MethodGet, caminho: "/health/live", handler: liveness,
			acesso: acessoPublico, // sonda de liveness do orquestrador: responde sem sessão
		},
		{
			metodo: http.MethodGet, caminho: "/health/ready", handler: readyHandler(cfg, log, db),
			acesso: acessoPublico, // sonda de prontidão do orquestrador: responde sem sessão e com o banco fora
		},
		{
			metodo: http.MethodGet, caminho: "/health/channel", handler: canalHandler(log, db),
			acesso: acessoPublico, // relatorio do canal: quem olha e a operacao, sem sessao, e nao ha dado de pessoa na resposta
		},
		{
			metodo: http.MethodGet, caminho: "/api/openapi.json", handler: specHandler,
			acesso: acessoPublico, soDesenvolvimento: true, // a spec é o inventário da superfície: registrada só fora de produção
		},
		{
			metodo: http.MethodGet, caminho: "/api/docs", handler: docs.Pagina,
			acesso: acessoPublico, soDesenvolvimento: true, // visualizador da spec: registrado só fora de produção
		},
		{
			metodo: http.MethodGet, caminho: "/api/docs/swagger-ui-bundle.js", handler: docs.Bundle,
			acesso: acessoPublico, soDesenvolvimento: true, // asset do visualizador: registrado só fora de produção
		},
		{
			metodo: http.MethodGet, caminho: "/api/docs/swagger-ui.css", handler: docs.Estilo,
			acesso: acessoPublico, soDesenvolvimento: true, // asset do visualizador: registrado só fora de produção
		},

		{
			metodo: http.MethodPost, caminho: "/api/v1/login", handler: authn.createSession,
			acesso: acessoPublico, // login: alcançada por quem ainda não tem sessão
		},
		{
			metodo: http.MethodDelete, caminho: "/api/v1/logout", handler: authn.endSession,
			acesso: acessoAutenticado, liberaTemporaria: true, // logout: sair não é ação de negócio, então vale com senha temporária pendente
		},
		{
			metodo: http.MethodGet, caminho: "/api/v1/users/me", handler: authn.me,
			acesso: acessoAutenticado, liberaTemporaria: true, // a tela precisa saber que a senha e temporaria para mostrar a troca, em vez de descobrir pelo 403 das outras rotas
		},
		{
			metodo: http.MethodPut, caminho: "/api/v1/users/me/password", handler: authn.changePassword,
			acesso: acessoAutenticado, liberaTemporaria: true, // a troca de senha é o que a temporária exige, então vale com ela pendente
		},

		{
			metodo: http.MethodGet, caminho: "/api/v1/users", handler: authn.listUsers,
			acesso: acessoPorPapel, papeis: []role{roleAdmin}, // a lista de usuários é operação do admin (ADR-018)
		},
		{
			metodo: http.MethodPost, caminho: "/api/v1/users", handler: authn.createUser,
			acesso: acessoPorPapel, papeis: []role{roleAdmin}, // gerenciar usuário é do admin (ADR-018)
		},
		{
			metodo: http.MethodPatch, caminho: "/api/v1/users/:id", handler: authn.updateUser,
			acesso: acessoPorPapel, papeis: []role{roleAdmin}, // mudar papel e desativar é gerenciar usuário: só admin (ADR-018)
		},
		{
			metodo: http.MethodPost, caminho: "/api/v1/users/:id/password", handler: authn.resetUserPassword,
			acesso: acessoPorPapel, papeis: []role{roleAdmin}, // resetar a senha de outra pessoa é gerenciar usuário: só admin (ADR-018)
		},
		{
			metodo: http.MethodGet, caminho: "/api/v1/auditoria", handler: authn.listAudit,
			acesso: acessoPorPapel, papeis: []role{roleAdmin}, // a auditoria é leitura do admin (ADR-018)
		},

		{
			metodo: http.MethodGet, caminho: "/api/v1/conversas", handler: authn.listConversations,
			acesso: acessoPorPapel, papeis: []role{roleAdmin, roleAtendente}, // ver inbox é de quem atende (ADR-018)
		},
		{
			metodo: http.MethodGet, caminho: "/api/v1/conversas/:id", handler: authn.getConversation,
			acesso: acessoPorPapel, papeis: []role{roleAdmin, roleAtendente}, // ver conversa é de quem atende (ADR-018)
		},
		{
			metodo: http.MethodGet, caminho: "/api/v1/conversas/:id/mensagens", handler: authn.listConversationMessages,
			acesso: acessoPorPapel, papeis: []role{roleAdmin, roleAtendente}, // a thread é de quem atende (ADR-018)
		},
		{
			metodo: http.MethodPost, caminho: "/api/v1/conversas/:id/mensagens", handler: authn.sendConversationMessage,
			acesso: acessoPorPapel, papeis: []role{roleAdmin, roleAtendente}, // só o dono envia, e dono é quem pode assumir (ADR-018)
		},
		{
			metodo: http.MethodGet, caminho: "/api/v1/templates", handler: authn.listTemplates,
			acesso: acessoPorPapel, papeis: []role{roleAdmin, roleAtendente}, // o catálogo serve ao envio da inbox, que é de quem atende (ADR-018)
		},
		{
			metodo: http.MethodPost, caminho: "/api/v1/conversas/:id/assumir", handler: authn.claimConversation,
			acesso: acessoPorPapel, papeis: []role{roleAdmin, roleAtendente}, // assumir conversa é de quem atende (ADR-018)
		},
		{
			metodo: http.MethodPost, caminho: "/api/v1/conversas/:id/heartbeat", handler: authn.renewConversationClaim,
			acesso: acessoPorPapel, papeis: []role{roleAdmin, roleAtendente}, // só o dono renova, e dono é quem pode assumir (ADR-018)
		},
		{
			metodo: http.MethodPost, caminho: "/api/v1/conversas/:id/liberar", handler: authn.releaseConversation,
			acesso: acessoPorPapel, papeis: []role{roleAdmin, roleAtendente}, // só o dono libera, e dono é quem pode assumir (ADR-018)
		},
		{
			metodo: http.MethodGet, caminho: "/api/v1/eventos", handler: authn.streamEvents,
			acesso: acessoPorPapel, papeis: papeisDoTempoReal, // todo evento é de conversa, e conversa é de quem atende (ADR-018)
		},
		{
			metodo: http.MethodPost, caminho: "/api/v1/conversas/:id/encerrar", handler: authn.closeConversation,
			acesso: acessoPorPapel, papeis: []role{roleAdmin, roleAtendente}, // só o dono encerra, e dono é quem pode assumir (ADR-018)
		},
		{
			// A lista derivada do que o sistema espera de alguém (F0.7). É leitura, e só: não
			// existe rota de escrita para pendência, porque pendência não é tarefa.
			metodo: http.MethodGet, caminho: "/api/v1/pendencias", handler: authn.listPendencias,
			acesso: acessoPorPapel, papeis: []role{roleAdmin, roleAtendente}, // resolver pendência é de quem atende (ADR-018)
		},
		{
			// A política da escola (#228): o horário de atendimento e o SLA. Ler é do admin, como a
			// trilha — é leitura de configuração, e não do dia a dia do atendimento.
			metodo: http.MethodGet, caminho: "/api/v1/politica-de-atendimento", handler: authn.getPoliticaDeAtendimento,
			acesso: acessoPorPapel, papeis: []role{roleAdmin}, // a política da escola é configuração do admin (ADR-018)
		},
		{
			// Mudar a política da escola é o ato que a trilha guarda (ADR-018). O destino de longo
			// prazo do conjunto é o playbook (F1.1), que a ADR-018 também reserva ao admin.
			metodo: http.MethodPut, caminho: "/api/v1/politica-de-atendimento", handler: authn.substituirPoliticaDeAtendimento,
			acesso: acessoPorPapel, papeis: []role{roleAdmin}, // editar a política da escola é do admin (ADR-018)
		},
		{
			// O playbook é o roteiro da escola como dado (ADR-024): ler é do admin, como a política —
			// é configuração que muda o que o cliente lê, e não o dia a dia do atendimento.
			metodo: http.MethodGet, caminho: "/api/v1/playbook", handler: authn.getPlaybook,
			acesso: acessoPorPapel, papeis: []role{roleAdmin}, // ler o playbook é configuração do admin (ADR-018)
		},
		{
			// Editar o playbook é o ato que a trilha guarda (`playbook_changed`, ADR-024 regra 3): o
			// roteiro muda o que o cliente lê, e a ADR-018 o reserva ao admin. O `PUT` substitui o
			// conjunto e cria a linha na primeira gravação.
			metodo: http.MethodPut, caminho: "/api/v1/playbook", handler: authn.substituirPlaybook,
			acesso: acessoPorPapel, papeis: []role{roleAdmin}, // editar o playbook é do admin (ADR-018)
		},
		{
			// A qualificação (#265): o aluno e o funil do contato sobre ele, com o nome de quem dança
			// e quem escreve. É o caminho de escrita que o bot da entrada (F1.4) usará e que, hoje,
			// serve à correção de quem atende — por isso o acesso é o da inbox.
			metodo: http.MethodPost, caminho: "/api/v1/leads", handler: authn.criarLead,
			acesso: acessoPorPapel, papeis: []role{roleAdmin, roleAtendente}, // registrar o que a conversa qualificou é de quem atende (ADR-018)
		},
		{
			metodo: http.MethodGet, caminho: "/api/v1/leads/:id", handler: authn.getLead,
			acesso: acessoPorPapel, papeis: []role{roleAdmin, roleAtendente}, // ler a qualificação é de quem atende (ADR-018)
		},
		{
			// A correção do atendente: o nome do aluno e quem escreve. A `etapa` **não** entra por
			// aqui — as transições são do motor (F1.4) e das ações de quem atende, com autor
			// registrado (ADR-010).
			metodo: http.MethodPatch, caminho: "/api/v1/leads/:id", handler: authn.atualizarLead,
			acesso: acessoPorPapel, papeis: []role{roleAdmin, roleAtendente}, // corrigir a qualificação é de quem atende (ADR-018)
		},
	}

	// A entrega do provedor entra só quando houver quem a processe: aceitar entrega que
	// ninguém processa seria `200` mentiroso, e o provedor não repete o que ele acha aceito.
	// Quem liga esta rota é a ingestão (#40).
	if canal != nil && canal.Processador != nil {
		rotas = append(rotas, rota{
			metodo: http.MethodPost, caminho: "/webhooks/whatsapp", handler: authn.receberWebhook(canal),
			// entrega do provedor: não há sessão a exigir aqui, e a porta é a assinatura HMAC do
			// corpo cru — não o CSRF, que é de navegador, nem `Origin`, que ele não manda
			acesso: acessoPublico,
		})
	}

	// Rota de API inexistente responde 404 no formato de erro **sem** passar pelo front: o
	// 404 da API é nosso, e não pode depender de o bundle estar embutido no binário.
	for _, prefixo := range []string{"/api", "/health", "/webhooks"} {
		for _, caminho := range []string{prefixo, prefixo + "/*"} {
			rotas = append(rotas, rota{
				metodo: http.MethodGet, caminho: caminho, handler: rotaInexistente,
				acesso: acessoPublico, // a rota não existe: não há o que proteger
			})
		}
	}

	// Front embutido (ADR-020), por último: o fallback da SPA atende só o que não é API.
	rotas = append(rotas,
		rota{
			metodo: http.MethodGet, caminho: "/*", handler: front,
			acesso: acessoPublico, // front embutido (ADR-020), servido antes de existir sessão
		},
		rota{
			metodo: http.MethodHead, caminho: "/*", handler: front,
			acesso: acessoPublico, // front embutido (ADR-020), para o HEAD que precede o download
		},
	)

	return rotas
}

// rotaInexistente responde o 404 de rota de API no formato de erro. Existe para a API não
// depender do fallback da SPA — e para o default-deny ter resposta legível.
func rotaInexistente(c echo.Context) error {
	return problem(c, http.StatusNotFound, "NOT_FOUND", "")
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
				status, _ = classificarErro(err)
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
