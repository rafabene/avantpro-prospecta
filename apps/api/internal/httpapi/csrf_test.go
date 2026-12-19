package httpapi

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// semCSRF manda só o cookie de sessão: falta o cabeçalho que toda mutação exige.
func (c credenciais) semCSRF(h http.Handler, metodo, alvo, corpo string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(metodo, alvo, strings.NewReader(corpo))
	if corpo != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.sessao != nil {
		req.AddCookie(c.sessao)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestMutacaoSemTokenRespondeInvalidCSRF(t *testing.T) {
	h := routerForTest(t, nil, sessionConfig(), bankWithRole(t, "admin"))
	login := loginAs(t, h, "dona@escola.test", testPassword)

	rec := login.semCSRF(h, http.MethodPut, "/api/v1/sessions/password",
		`{"current_password":"`+testPassword+`","password":"`+senhaNovaValida+`"}`)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("esperava 403, veio %d (%s)", rec.Code, rec.Body.String())
	}
	assertProblemCode(t, rec, "INVALID_CSRF")
}

func TestTokenDeOutraSessaoRespondeInvalidCSRF(t *testing.T) {
	bank := bankWithRole(t, "admin")
	h := routerForTest(t, nil, sessionConfig(), bank)

	primeira := loginAs(t, h, "dona@escola.test", testPassword)
	segunda := loginAs(t, h, "dona@escola.test", testPassword)

	// Cookie de uma sessão com o token de outra: não são o mesmo par.
	cruzado := credenciais{sessao: primeira.sessao, csrf: segunda.csrf}
	rec := cruzado.enviar(h, http.MethodPut, "/api/v1/sessions/password",
		`{"current_password":"`+testPassword+`","password":"`+senhaNovaValida+`"}`)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("token de outra sessão deveria dar 403, veio %d (%s)", rec.Code, rec.Body.String())
	}
	assertProblemCode(t, rec, "INVALID_CSRF")
}

func TestTodaRotaQueMutaExigeCSRF(t *testing.T) {
	bank := bankWithRole(t, "admin")
	h := routerForTest(t, nil, sessionConfig(), bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	verificadas := 0
	for _, r := range tabelaDeTeste(t) {
		if r.acesso == acessoPublico || !metodoQueMudaEstado(r.metodo) {
			continue
		}
		verificadas++
		rec := login.semCSRF(h, r.metodo, caminhoConcreto(r.caminho), `{}`)
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s %s: mutação sem CSRF deveria dar 403, veio %d (%s)",
				r.metodo, r.caminho, rec.Code, rec.Body.String())
			continue
		}
		assertProblemCode(t, rec, "INVALID_CSRF")
	}
	if verificadas == 0 {
		t.Fatal("nenhuma rota mutante verificada: o teste passaria sem checar nada")
	}
}

func TestGETNaoAlcancaRotaQueMuta(t *testing.T) {
	bank := bankWithRole(t, "admin")
	h := routerForTest(t, nil, sessionConfig(), bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	// O verbo da rota é PUT: por GET ela não é alcançável, então não há mutação por leitura.
	rec := login.enviar(h, http.MethodGet, "/api/v1/sessions/password", "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET numa rota de mutação deveria dar 404, veio %d (%s)", rec.Code, rec.Body.String())
	}
	if bank.updatedPasswordHash != "" {
		t.Fatal("GET não pode ter trocado a senha")
	}
}

func TestMethodOverrideNaoEhHonrado(t *testing.T) {
	h := routerForTest(t, nil, sessionConfig(), bankWithRole(t, "admin"))
	login := loginAs(t, h, "dona@escola.test", testPassword)

	// O padrão proíbe method-override: o cabeçalho não rebaixa a mutação para leitura, e
	// o CSRF continua sendo exigido.
	req := httptest.NewRequest(http.MethodPut, "/api/v1/sessions/password",
		strings.NewReader(`{"current_password":"`+testPassword+`","password":"`+senhaNovaValida+`"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-HTTP-Method-Override", http.MethodGet)
	req.AddCookie(login.sessao)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("override não pode dispensar o CSRF; esperava 403, veio %d (%s)", rec.Code, rec.Body.String())
	}
	assertProblemCode(t, rec, "INVALID_CSRF")
}

func TestOrigemDeOutroSiteRespondeInvalidOrigin(t *testing.T) {
	h := routerForTest(t, nil, sessionConfig(), bankWithRole(t, "admin"))
	login := loginAs(t, h, "dona@escola.test", testPassword)

	emOutraOrigem := func(origem string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPut, "/api/v1/sessions/password",
			strings.NewReader(`{"current_password":"`+testPassword+`","password":"`+senhaNovaValida+`"}`))
		req.Header.Set("Content-Type", "application/json")
		if origem != "" {
			req.Header.Set("Origin", origem)
		}
		req.AddCookie(login.sessao)
		req.Header.Set(csrfHeaderName, login.csrf)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// O login não tem token por decisão; é a origem que o cobre.
	if rec := emOutraOrigem("https://malicioso.example"); rec.Code != http.StatusForbidden {
		t.Fatalf("origem de outro site deveria dar 403, veio %d (%s)", rec.Code, rec.Body.String())
	} else {
		assertProblemCode(t, rec, "INVALID_ORIGIN")
	}

	// Origem ausente é cliente que não é navegador — não há CSRF de navegador a temer.
	if rec := emOutraOrigem(""); rec.Code != http.StatusNoContent {
		t.Fatalf("sem Origin deveria passar, veio %d (%s)", rec.Code, rec.Body.String())
	}
}

func TestOrigemDaPropriaApiPassa(t *testing.T) {
	h := routerForTest(t, nil, sessionConfig(), bankWithRole(t, "admin"))
	login := loginAs(t, h, "dona@escola.test", testPassword)

	// O visualizador da spec é servido pela própria API, então a origem dele é a nossa —
	// e não a allowlist do CORS, que é o front.
	req := httptest.NewRequest(http.MethodPut, "/api/v1/sessions/password",
		strings.NewReader(`{"current_password":"`+testPassword+`","password":"`+senhaNovaValida+`"}`))
	req.Host = "localhost:8080"
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "http://localhost:8080")
	req.AddCookie(login.sessao)
	req.Header.Set(csrfHeaderName, login.csrf)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("origem da própria API deveria passar, veio %d (%s)", rec.Code, rec.Body.String())
	}
}

func TestLoginComOrigemDeOutroSiteRespondeInvalidOrigin(t *testing.T) {
	h := routerForTest(t, nil, sessionConfig(), bankWithRole(t, "admin"))

	req := httptest.NewRequest(http.MethodPost, "/api/v1/sessions",
		strings.NewReader(loginBody(t, "dona@escola.test", testPassword)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "https://malicioso.example")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("login de outra origem deveria dar 403, veio %d (%s)", rec.Code, rec.Body.String())
	}
	assertProblemCode(t, rec, "INVALID_ORIGIN")
}

func TestTokenDeCSRFNaoApareceNoLog(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&buf, nil))
	h := routerForTest(t, log, sessionConfig(), bankWithRole(t, "admin"))

	login := loginAs(t, h, "dona@escola.test", testPassword)
	rec := login.enviar(h, http.MethodPut, "/api/v1/sessions/password",
		`{"current_password":"`+testPassword+`","password":"`+senhaNovaValida+`"}`)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("esperava 204, veio %d (%s)", rec.Code, rec.Body.String())
	}

	linha := buf.String()
	for nome, segredo := range map[string]string{
		"token de sessão": login.sessao.Value,
		"token de CSRF":   login.csrf,
		"senha":           testPassword,
	} {
		if strings.Contains(linha, segredo) {
			t.Fatalf("o log não pode conter o %s", nome)
		}
	}
}

// caminhoConcreto troca `:param` por um valor, para montar a URL do teste de fumaça.
func caminhoConcreto(caminho string) string {
	partes := strings.Split(caminho, "/")
	for i, parte := range partes {
		if strings.HasPrefix(parte, ":") {
			partes[i] = "00000000-0000-4000-8000-000000000000"
		}
	}
	return strings.Join(partes, "/")
}
