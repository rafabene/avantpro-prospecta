package httpapi

import (
	"net/http"
	neturl "net/url"

	"github.com/labstack/echo/v4"

	"github.com/rafabene/avantpro-prospecta/apps/api/internal/auth"
	"github.com/rafabene/avantpro-prospecta/apps/api/internal/config"
	"github.com/rafabene/avantpro-prospecta/apps/api/internal/store"
)

// role é o papel fixo do usuário do sistema ([ADR-018]). O valor é o mesmo do enum `Role`
// do contrato; papel novo exige código e deploy, não configuração.
type role string

const (
	roleAdmin      role = "admin"
	roleAtendente  role = "atendente"
	roleProfessora role = "professora"
)

// acesso é o que a rota declara exigir. O zero é "não declarou" — é ele que faz o
// default-deny: rota fora da tabela não é registrada, e rota sem acesso não passa no teste.
type acesso string

const (
	acessoNenhum      acesso = ""
	acessoPublico     acesso = "publico"
	acessoAutenticado acesso = "autenticado"
	acessoPorPapel    acesso = "papel"
)

// rota é a declaração de um caminho: método, handler e **quem alcança**. Registrar é
// iterar esta tabela — não existe rota de API registrada fora dela, e por isso uma rota
// nova que esqueça a declaração simplesmente não responde.
type rota struct {
	metodo  string
	caminho string
	handler echo.HandlerFunc
	// acesso é obrigatório: o zero (acessoNenhum) não passa no teste, e rota sem ele não é
	// registrada. O porquê de cada exceção pública vai em comentário, ao lado da rota.
	acesso acesso
	// papeis é quem alcança a rota. Obrigatório quando acesso é acessoPorPapel.
	papeis []role
	// liberaTemporaria permite a sessão com troca de senha pendente. O default é bloquear:
	// só a troca de senha e o logout abrem a porteira.
	liberaTemporaria bool
	// soDesenvolvimento registra a rota apenas em desenvolvimento (spec e visualizador).
	soDesenvolvimento bool
}

// registrarRotas percorre a tabela e monta cada rota com os middlewares que a declaração
// pede. O front embutido entra pelo wildcard e é registrado por último.
func registrarRotas(e *echo.Echo, authn *authenticator, cfg *config.Config, rotas []rota) {
	for _, r := range rotas {
		if r.soDesenvolvimento && cfg.Environment != "development" {
			continue
		}
		e.Add(r.metodo, r.caminho, r.handler, authn.middlewares(r)...)
	}
}

// middlewares traduz a declaração em pilha. A ordem importa: confere a origem, resolve a
// sessão, exige o CSRF, barra a senha temporária e só então checa o papel.
func (a *authenticator) middlewares(r rota) []echo.MiddlewareFunc {
	// A negativa é auditada por fora, para enxergar o status final: ela nasce em
	// middlewares diferentes (origem, papel, CSRF), e o status é o ponto comum.
	cadeia := []echo.MiddlewareFunc{a.auditarNegativa}

	// A origem vale para toda mutação, inclusive o login: é o que cobre login CSRF, que o
	// token não cobre por decisão da #25.
	if metodoQueMudaEstado(r.metodo) {
		cadeia = append(cadeia, exigirOrigem(a.origemPermitida))
	}

	if r.acesso == acessoPublico {
		return cadeia
	}

	cadeia = append(cadeia, a.withSession)
	if metodoQueMudaEstado(r.metodo) {
		cadeia = append(cadeia, exigirCSRF)
	}
	if !r.liberaTemporaria {
		cadeia = append(cadeia, negarSenhaTemporaria)
	}
	if r.acesso == acessoPorPapel {
		cadeia = append(cadeia, exigirPapel(r.papeis...))
	}
	return cadeia
}

// acaoDaNegativa traduz o código da resposta na ação da auditoria. Um `403` só diz
// "proibido": a prova precisa dizer se foi papel, CSRF, origem ou senha temporária pendente.
var acaoDaNegativa = map[string]string{
	"INVALID_CSRF":               store.ActionForbiddenCSRF,
	"INVALID_ORIGIN":             store.ActionForbiddenOrigin,
	"TEMPORARY_PASSWORD_EXPIRED": store.ActionForbiddenPasswordPending,
}

// auditarNegativa grava o 403 depois do handler, com o ator da sessão quando houver. Alvo
// é o caminho pedido: diz o que foi tentado, sem PII.
func (a *authenticator) auditarNegativa(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c echo.Context) error {
		err := next(c)
		if c.Response().Status == http.StatusForbidden {
			acao := store.ActionForbidden
			if codigo, ok := c.Get(codigoDaNegativa).(string); ok {
				if especifica, existe := acaoDaNegativa[codigo]; existe {
					acao = especifica
				}
			}
			a.auditar(c.Request().Context(), c, store.AuditEvent{
				AtorID: atorDaSessao(c),
				Acao:   acao,
				Alvo:   c.Request().URL.Path,
			})
		}
		return err
	}
}

// metodoQueMudaEstado diz se o verbo muda estado. Leitura nunca passa por CSRF; mutação
// sempre passa. `GET` que altera estado é proibido pelo padrão, e a tabela não o expressa:
// só estes quatro verbos alcançam um handler que muta.
func metodoQueMudaEstado(metodo string) bool {
	switch metodo {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	default:
		return false
	}
}

// exigirCSRF é o synchronizer token: o valor de verdade vive no servidor, ligado àquela
// sessão, então token de outra sessão não serve. O front reenvia o token em claro e aqui
// ele é comparado pelo hash, em tempo constante.
func exigirCSRF(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c echo.Context) error {
		sessao, ok := sessaoDoContexto(c)
		if !ok {
			return problem(c, http.StatusUnauthorized, "UNAUTHENTICATED", "Sua sessão expirou. Entre de novo.")
		}
		enviado := c.Request().Header.Get(csrfHeaderName)
		if sessao.CSRFHash == "" || !auth.ConstantTimeEqual(auth.HashToken(enviado), sessao.CSRFHash) {
			return problem(c, http.StatusForbidden, "INVALID_CSRF", "A sessão perdeu a validade. Entre de novo.")
		}
		return next(c)
	}
}

// exigirOrigem recusa mutação cuja origem declarada não é a nossa. Três casos passam: a
// allowlist do CORS (o front em outra porta, em desenvolvimento), a própria origem da API
// (o visualizador da spec, servido por ela mesma) e a ausência de `Origin` — cliente que
// não é navegador, e aí não há CSRF de navegador a temer.
func exigirOrigem(permitida string) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			origem := c.Request().Header.Get("Origin")
			if origem == "" || origem == permitida || mesmaOrigem(origem, c.Request().Host) {
				return next(c)
			}
			return problem(c, http.StatusForbidden, "INVALID_ORIGIN", "Não foi possível confirmar a origem do pedido.")
		}
	}
}

// mesmaOrigem compara só o host. O esquema atrás de proxy que termina TLS é adivinhação, e
// o host já basta: página servida por nós não é CSRF; página de outro host é.
func mesmaOrigem(origem, host string) bool {
	url, err := neturl.Parse(origem)
	if err != nil {
		return false
	}
	return url.Host == host
}

// exigirPapel nega quem não tem nenhum dos papéis declarados. A ação é checada no
// servidor; a UI só esconde o que já é proibido (ADR-018).
func exigirPapel(papeis ...role) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			sessao, ok := sessaoDoContexto(c)
			if !ok {
				return problem(c, http.StatusUnauthorized, "UNAUTHENTICATED", "Sua sessão expirou. Entre de novo.")
			}
			for _, papel := range papeis {
				if sessao.Role == string(papel) {
					return next(c)
				}
			}
			return problem(c, http.StatusForbidden, "FORBIDDEN", "Você não tem permissão para esta ação.")
		}
	}
}

// negarSenhaTemporaria barra tudo até a senha temporária virar própria, menos as rotas que
// declaram `senhaTemporaria` — trocar a senha e sair.
func negarSenhaTemporaria(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c echo.Context) error {
		if sessao, ok := sessaoDoContexto(c); ok && sessao.MustChangePassword {
			return problem(c, http.StatusForbidden, "TEMPORARY_PASSWORD_EXPIRED", "Troque a senha temporária antes de continuar.")
		}
		return next(c)
	}
}
