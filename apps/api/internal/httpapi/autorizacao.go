package httpapi

import (
	"net/http"

	"github.com/labstack/echo/v4"

	"github.com/rafabene/avantpro-prospecta/apps/api/internal/config"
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
	// senhaTemporaria libera a rota para sessão com troca de senha pendente. O default é
	// bloquear: só a troca de senha e o logout abrem a porteira.
	senhaTemporaria bool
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

// middlewares traduz a declaração em pilha. A ordem importa: resolve a sessão, barra a
// senha temporária e só então confere o papel.
func (a *authenticator) middlewares(r rota) []echo.MiddlewareFunc {
	if r.acesso == acessoPublico {
		return nil
	}

	cadeia := []echo.MiddlewareFunc{a.withSession}
	if !r.senhaTemporaria {
		cadeia = append(cadeia, negarSenhaTemporaria)
	}
	if r.acesso == acessoPorPapel {
		cadeia = append(cadeia, exigirPapel(r.papeis...))
	}
	return cadeia
}

// exigirPapel nega quem não tem nenhum dos papéis declarados. A ação é checada no
// servidor; a UI só esconde o que já é proibido (ADR-018).
func exigirPapel(papeis ...role) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			sessao, ok := sessaoDoContexto(c)
			if !ok {
				return problem(c, http.StatusUnauthorized, "UNAUTHENTICATED", "Sem sessão", "")
			}
			for _, papel := range papeis {
				if sessao.Role == string(papel) {
					return next(c)
				}
			}
			return problem(c, http.StatusForbidden, "FORBIDDEN", "Sem permissão", "")
		}
	}
}

// negarSenhaTemporaria barra tudo até a senha temporária virar própria, menos as rotas que
// declaram `senhaTemporaria` — trocar a senha e sair.
func negarSenhaTemporaria(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c echo.Context) error {
		if sessao, ok := sessaoDoContexto(c); ok && sessao.MustChangePassword {
			return problem(c, http.StatusForbidden, "TEMPORARY_PASSWORD_EXPIRED",
				"Troque a senha temporária antes de continuar", "")
		}
		return next(c)
	}
}
