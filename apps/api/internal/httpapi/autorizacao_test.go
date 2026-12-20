package httpapi

import (
	"encoding/json"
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
//
// A tabela vem com canal e processador para que a rota do webhook **entre** nela: a declaração
// dela também precisa ser conferida contra o contrato, e rota que o teste não vê é rota que
// ninguém confere.
func tabelaDeTeste(t *testing.T) []rota {
	t.Helper()
	bank := bankWithUser(t)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	authn := &authenticator{
		users:    bank,
		audit:    bank,
		sessions: auth.NewSessionService(bank, 30*time.Minute, 168*time.Hour, time.Now),
		throttle: auth.NewLoginThrottle(auth.DefaultLoginPolicy(), time.Now),
		duration: 168 * time.Hour,
		logger:   log,
	}
	canal := &Canal{Recebedor: &recebedorFalso{}, Processador: &processadorFalso{}}
	return tabelaDeRotas(sessionConfig(), log, bank, authn, canal)
}

func TestTodaRotaDeclaraAcesso(t *testing.T) {
	for _, r := range tabelaDeTeste(t) {
		onde := r.metodo + " " + r.caminho
		switch r.acesso {
		case acessoPublico:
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
	noContrato := operacoesDoContrato(t)

	for _, r := range tabelaDeTeste(t) {
		if !superficieDoContrato(r.caminho) {
			continue
		}
		if _, existe := noContrato[r.metodo+" "+parametrosDeContrato(r.caminho)]; !existe {
			t.Errorf("%s não está no contrato: rota sem spec quebra o build", r.metodo+" "+r.caminho)
		}
	}
}

// TestPublicoNoCodigoBateComOContrato exige que a declaração concorde com o `security` do
// contrato: público no código ⟺ sem sessão na spec. Sem isto, uma rota declarada pública
// sem o `security: []` correspondente passaria batido.
func TestPublicoNoCodigoBateComOContrato(t *testing.T) {
	publico := publicoNoContrato(t)
	comparadas := 0

	for _, r := range tabelaDeTeste(t) {
		if !superficieDoContrato(r.caminho) {
			continue
		}
		definido, existe := publico[r.metodo+" "+parametrosDeContrato(r.caminho)]
		if !existe {
			continue // a rota×contrato já acusa a ausência
		}
		comparadas++
		if (r.acesso == acessoPublico) != definido {
			t.Errorf("%s: no código o acesso é %q; no contrato, público=%v",
				r.metodo+" "+r.caminho, r.acesso, definido)
		}
	}
	if comparadas == 0 {
		t.Fatal("nenhuma rota comparada: o teste passaria sem verificar nada")
	}
}

func TestRotaNaoDeclaradaRespondeProblem(t *testing.T) {
	h := routerForTest(t, nil, sessionConfig(), bankWithRole(t, "admin"))

	rec := doGet(h, "/api/v1/nao-existe")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("rota de API inexistente deveria dar 404, veio %d (%s)", rec.Code, rec.Body.String())
	}
	assertProblemCode(t, rec, "NOT_FOUND")
}

func TestMetodoErradoEmRotaDeApiResponde404(t *testing.T) {
	h := routerForTest(t, nil, sessionConfig(), bankWithRole(t, "admin"))

	// O par (método, caminho) fora da tabela não é rota: o verbo errado responde igual ao
	// caminho inexistente, porque nenhum dos dois foi declarado.
	rec := doGet(h, "/api/v1/login") // /api/v1/login só aceita POST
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

// superficieDoContrato separa a API do produto da infraestrutura: a spec não descreve o
// visualizador, o fallback da SPA nem os catch-all de 404.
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

func specCrua(t *testing.T) map[string]map[string]json.RawMessage {
	t.Helper()
	bruto, err := api.GetSpecJSON()
	if err != nil {
		t.Fatalf("spec embutida: %v", err)
	}
	var spec struct {
		Paths map[string]map[string]json.RawMessage `json:"paths"`
	}
	if err := json.Unmarshal(bruto, &spec); err != nil {
		t.Fatalf("ler a spec: %v", err)
	}
	return spec.Paths
}

func operacoesDoContrato(t *testing.T) map[string]bool {
	t.Helper()
	operacoes := map[string]bool{}
	for caminho, itens := range specCrua(t) {
		for metodo := range itens {
			// No JSON cru o método vem minúsculo ("get"), diferente do kin-openapi.
			if metodosHTTP[strings.ToUpper(metodo)] {
				operacoes[strings.ToUpper(metodo)+" "+caminho] = true
			}
		}
	}
	return operacoes
}

// publicoNoContrato diz quais operações dispensam sessão. Lê o JSON cru de propósito:
// `security: []` explícito (dispensa) e `security` ausente (herda a global) são coisas
// diferentes, e o tipo do kin-openapi não separa as duas.
func publicoNoContrato(t *testing.T) map[string]bool {
	t.Helper()
	publico := map[string]bool{}
	for caminho, itens := range specCrua(t) {
		for metodo, item := range itens {
			if !metodosHTTP[strings.ToUpper(metodo)] {
				continue
			}
			var operacao struct {
				Security *[]json.RawMessage `json:"security"`
			}
			if err := json.Unmarshal(item, &operacao); err != nil {
				t.Fatalf("%s %s: %v", metodo, caminho, err)
			}
			publico[strings.ToUpper(metodo)+" "+caminho] = operacao.Security != nil && len(*operacao.Security) == 0
		}
	}
	return publico
}

var metodosHTTP = map[string]bool{
	http.MethodGet: true, http.MethodPost: true, http.MethodPut: true,
	http.MethodPatch: true, http.MethodDelete: true, http.MethodHead: true,
	http.MethodOptions: true, http.MethodTrace: true,
}
