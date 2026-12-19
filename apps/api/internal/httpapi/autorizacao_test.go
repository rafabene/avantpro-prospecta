package httpapi

import (
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/rafabene/avantpro-prospecta/apps/api/internal/api"
	"github.com/rafabene/avantpro-prospecta/apps/api/internal/auth"
)

// tabelaDeTeste monta a tabela como o NewRouter monta: o teste precisa olhar a declaração,
// não a rota registrada.
func tabelaDeTeste(t *testing.T) []rota {
	t.Helper()
	bank := bankWithUser(t)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	authn := &authenticator{
		users:    bank,
		sessions: auth.NewSessionService(bank, 30*time.Minute, 168*time.Hour, time.Now),
		throttle: auth.NewLoginThrottle(auth.DefaultLoginPolicy(), time.Now),
		duration: 168 * time.Hour,
		logger:   log,
	}
	return tabelaDeRotas(sessionConfig(), log, bank, authn)
}

func TestTodaRotaDeclaraAcesso(t *testing.T) {
	for _, r := range tabelaDeTeste(t) {
		onde := r.metodo + " " + r.caminho
		switch r.acesso {
		case acessoPublico:
			if r.motivo == "" {
				t.Errorf("%s: rota pública precisa do motivo ao lado", onde)
			}
			if len(r.papeis) > 0 {
				t.Errorf("%s: rota pública não declara papel", onde)
			}
		case acessoAutenticado:
			if len(r.papeis) > 0 {
				t.Errorf("%s: acesso autenticado não lista papel", onde)
			}
		case acessoPorPapel:
			if len(r.papeis) == 0 {
				t.Errorf("%s: acesso por papel precisa listar os papéis", onde)
			}
		default:
			t.Errorf("%s: sem acesso declarado o default-deny barra — declare o acesso ou tire a rota da tabela", onde)
		}
	}
}

func TestTodaRotaDeApiConstaNoContrato(t *testing.T) {
	spec, err := api.GetSpec()
	if err != nil {
		t.Fatalf("carregar a spec embutida: %v", err)
	}

	noContrato := map[string]bool{}
	for caminho, item := range spec.Paths.Map() {
		for metodo := range item.Operations() {
			noContrato[metodo+" "+caminho] = true
		}
	}

	for _, r := range tabelaDeTeste(t) {
		if !superficieDoContrato(r.caminho) {
			continue
		}
		if chave := r.metodo + " " + parametrosDeContrato(r.caminho); !noContrato[chave] {
			t.Errorf("%s não está no contrato: rota sem spec quebra o build", r.metodo+" "+r.caminho)
		}
	}
}

// superficieDoContrato separa a API do produto da infraestrutura: a spec não descreve
// /api/openapi.json, o visualizador, o fallback da SPA nem os catch-all de 404.
func superficieDoContrato(caminho string) bool {
	if strings.Contains(caminho, "*") {
		return false
	}
	for _, prefixo := range []string{"/api/v1/", "/health/", "/webhooks/"} {
		if strings.HasPrefix(caminho, prefixo) {
			return true
		}
	}
	return false
}

// parametrosDeContrato traduz o `:id` do Echo para o `{id}` do contrato.
func parametrosDeContrato(caminho string) string {
	partes := strings.Split(caminho, "/")
	for i, parte := range partes {
		if strings.HasPrefix(parte, ":") {
			partes[i] = "{" + strings.TrimPrefix(parte, ":") + "}"
		}
	}
	return strings.Join(partes, "/")
}

func TestRotaNaoDeclaradaRespondeProblem(t *testing.T) {
	h := routerForTest(t, nil, sessionConfig(), bankWithRole(t, "admin"))

	rec := doGet(h, "/api/v1/nao-existe")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("rota de API inexistente deveria dar 404, veio %d (%s)", rec.Code, rec.Body.String())
	}
	assertProblemCode(t, rec, "NOT_FOUND")
}

func TestMetodoErradoEmRotaDeApiResponde404Problem(t *testing.T) {
	h := routerForTest(t, nil, sessionConfig(), bankWithRole(t, "admin"))

	// /api/v1/sessions aceita POST e DELETE; o GET não revela o caminho.
	rec := doGet(h, "/api/v1/sessions")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("método errado deveria dar 404, veio %d (%s)", rec.Code, rec.Body.String())
	}
	assertProblemCode(t, rec, "NOT_FOUND")
}

func TestRotasPublicasRespondemSemSessao(t *testing.T) {
	h := routerForTest(t, nil, sessionConfig(), bankWithRole(t, "admin"))

	for _, alvo := range []string{"/health/live", "/api/openapi.json", "/api/docs"} {
		if rec := doGet(h, alvo); rec.Code != http.StatusOK {
			t.Errorf("%s deveria responder sem sessão, veio %d", alvo, rec.Code)
		}
	}
}
