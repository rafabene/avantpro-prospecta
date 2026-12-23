package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rafabene/avantpro-prospecta/apps/api/internal/api"
	"github.com/rafabene/avantpro-prospecta/apps/api/internal/auth"
	"github.com/rafabene/avantpro-prospecta/apps/api/internal/store"
)

func bankWithRole(t *testing.T, role string) *fakeBanco {
	t.Helper()
	bank := bankWithUser(t)
	bank.user.Role = role
	return bank
}

// credenciais guarda o que o login devolve: o cookie de sessão e o token de CSRF. Mutação
// sem os dois não passa, então o teste carrega os dois juntos.
type credenciais struct {
	sessao *http.Cookie
	csrf   string
}

func loginAs(t *testing.T, h http.Handler, email, password string) credenciais {
	t.Helper()
	rec := sendRequest(h, http.MethodPost, "/api/v1/login", loginBody(t, email, password), nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("login deveria dar 201, veio %d (%s)", rec.Code, rec.Body.String())
	}

	var c credenciais
	for _, cookie := range rec.Result().Cookies() {
		switch cookie.Name {
		case sessionCookieName:
			c.sessao = cookie
		case csrfCookieName:
			c.csrf = cookie.Value
		}
	}
	if c.sessao == nil || c.csrf == "" {
		t.Fatalf("login deveria devolver sessão e CSRF: %+v", rec.Result().Cookies())
	}
	return c
}

// enviar manda a requisição com o cookie de sessão e o cabeçalho de CSRF, que é o que uma
// mutação exige.
func (c credenciais) enviar(h http.Handler, metodo, alvo, corpo string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(metodo, alvo, strings.NewReader(corpo))
	if corpo != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.sessao != nil {
		req.AddCookie(c.sessao)
	}
	if c.csrf != "" {
		req.Header.Set(csrfHeaderName, c.csrf)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// cookieDe acha o cookie pelo nome: o login devolve dois, então índice não serve.
func cookieDe(rec *httptest.ResponseRecorder, nome string) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == nome {
			return c
		}
	}
	return nil
}

func assertProblemCode(t *testing.T, rec *httptest.ResponseRecorder, code string) {
	t.Helper()
	var problema struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &problema); err != nil || problema.Code != code {
		t.Fatalf("esperava code %s, veio %s", code, rec.Body.String())
	}
	if tipo := rec.Header().Get("Content-Type"); tipo != "application/problem+json" {
		t.Fatalf("erro deveria ser problem+json, veio %q", tipo)
	}
}

func TestCreateUserComoAdminDevolveSenhaTemporaria(t *testing.T) {
	bank := bankWithRole(t, "admin")
	h := routerForTest(t, nil, sessionConfig(), bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	rec := login.enviar(h, http.MethodPost, "/api/v1/users",
		`{"email":"nova@escola.test","role":"atendente"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("esperava 201, veio %d (%s)", rec.Code, rec.Body.String())
	}

	var criado api.CreatedUser
	if err := json.Unmarshal(rec.Body.Bytes(), &criado); err != nil {
		t.Fatalf("resposta deveria ser CreatedUser: %v (%s)", err, rec.Body.String())
	}
	if string(criado.Email) != "nova@escola.test" || criado.Role != api.Role("atendente") {
		t.Fatalf("usuário criado inesperado: %+v", criado)
	}
	if len(criado.TemporaryPassword) < auth.MinPasswordRunes {
		t.Fatalf("senha temporária curta: %q", criado.TemporaryPassword)
	}
	if len(bank.createdUsers) != 1 || !bank.createdUsers[0].MustChangePassword {
		t.Fatalf("usuário deveria nascer com troca obrigatória: %+v", bank.createdUsers)
	}
	if !auth.VerifyPassword(criado.TemporaryPassword, bank.createdHashes[0]) {
		t.Fatal("o hash guardado deveria conferir com a senha temporária devolvida")
	}
}

func TestCreateUserSemPapelAdminResponde403(t *testing.T) {
	bank := bankWithRole(t, "atendente")
	h := routerForTest(t, nil, sessionConfig(), bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	rec := login.enviar(h, http.MethodPost, "/api/v1/users",
		`{"email":"nova@escola.test","role":"atendente"}`)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("esperava 403, veio %d (%s)", rec.Code, rec.Body.String())
	}
	assertProblemCode(t, rec, "FORBIDDEN")
	if len(bank.createdUsers) != 0 {
		t.Fatal("usuário não pode ser criado sem papel admin")
	}
}

func TestCreateUserSemSessaoResponde401(t *testing.T) {
	h := routerForTest(t, nil, sessionConfig(), bankWithRole(t, "admin"))

	rec := sendRequest(h, http.MethodPost, "/api/v1/users",
		`{"email":"nova@escola.test","role":"atendente"}`, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("esperava 401, veio %d", rec.Code)
	}
	assertProblemCode(t, rec, "UNAUTHENTICATED")
}

func TestCreateUserComEmailEmUsoResponde409(t *testing.T) {
	bank := bankWithRole(t, "admin")
	bank.createUserErr = store.ErrEmailInUse
	h := routerForTest(t, nil, sessionConfig(), bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	rec := login.enviar(h, http.MethodPost, "/api/v1/users",
		`{"email":"dona@escola.test","role":"admin"}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("esperava 409, veio %d (%s)", rec.Code, rec.Body.String())
	}
	assertProblemCode(t, rec, "EMAIL_EM_USO")
}

func TestCreateUserRejeitaCorpoInvalido(t *testing.T) {
	bank := bankWithRole(t, "admin")
	h := routerForTest(t, nil, sessionConfig(), bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	for nome, corpo := range map[string]string{
		"json quebrado":  `{"email":`,
		"email invalido": `{"email":"nao-e-email","role":"admin"}`,
		"papel invalido": `{"email":"nova@escola.test","role":"diretor"}`,
	} {
		rec := login.enviar(h, http.MethodPost, "/api/v1/users", corpo)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: esperava 400, veio %d (%s)", nome, rec.Code, rec.Body.String())
		}
		assertProblemCode(t, rec, "VALIDATION_FAILED")
	}
	if len(bank.createdUsers) != 0 {
		t.Fatal("corpo inválido não pode criar usuário")
	}
}

func TestCreateUserDevolveTodosOsErrosDeUmaVez(t *testing.T) {
	bank := bankWithRole(t, "admin")
	h := routerForTest(t, nil, sessionConfig(), bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	// Um erro de cada vez obrigaria o admin a reenviar só para descobrir o próximo, então
	// o corpo com dois campos errados precisa voltar com os dois.
	casos := map[string]struct {
		corpo  string
		espera map[string]string
	}{
		"formato e valor": {
			`{"email":"nao-e-email","role":"diretor"}`,
			map[string]string{"email": "INVALID_FORMAT", "role": "INVALID_VALUE"},
		},
		"campos ausentes": {
			`{}`,
			map[string]string{"email": "REQUIRED", "role": "REQUIRED"},
		},
	}

	for nome, caso := range casos {
		rec := login.enviar(h, http.MethodPost, "/api/v1/users", caso.corpo)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: esperava 400, veio %d (%s)", nome, rec.Code, rec.Body.String())
		}

		var problema struct {
			Code   string `json:"code"`
			Errors []struct {
				Field   string `json:"field"`
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"errors"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &problema); err != nil {
			t.Fatalf("%s: resposta deveria ser Problem: %v (%s)", nome, err, rec.Body.String())
		}
		if problema.Code != "VALIDATION_FAILED" {
			t.Fatalf("%s: esperava VALIDATION_FAILED, veio %s", nome, problema.Code)
		}
		if len(problema.Errors) != len(caso.espera) {
			t.Fatalf("%s: esperava %d erros, veio %d: %s", nome, len(caso.espera), len(problema.Errors), rec.Body.String())
		}
		for _, erro := range problema.Errors {
			if erro.Message == "" {
				t.Fatalf("%s: erro de campo precisa de message: %+v", nome, erro)
			}
			if caso.espera[erro.Field] != erro.Code {
				t.Fatalf("%s: campo %s esperava %q, veio %q", nome, erro.Field, caso.espera[erro.Field], erro.Code)
			}
		}
	}

	if len(bank.createdUsers) != 0 {
		t.Fatal("corpo inválido não pode criar usuário")
	}
}

func TestResetUserPasswordRevogaSessoesEMarcaTroca(t *testing.T) {
	bank := bankWithRole(t, "admin")
	bank.byID = map[string]store.User{
		"alvo-1": {ID: "alvo-1", Email: "alvo@escola.test", Role: "atendente", Active: true},
	}
	h := routerForTest(t, nil, sessionConfig(), bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	// O alvo tem uma sessão aberta que precisa cair no reset.
	if err := bank.CreateSession(context.Background(), auth.Session{ID: "s1", UserID: "alvo-1", TokenHash: "hash-alvo"}); err != nil {
		t.Fatalf("preparar sessão do alvo: %v", err)
	}

	rec := login.enviar(h, http.MethodPost, "/api/v1/users/alvo-1/password", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("esperava 200, veio %d (%s)", rec.Code, rec.Body.String())
	}
	var resultado api.TemporaryPassword
	if err := json.Unmarshal(rec.Body.Bytes(), &resultado); err != nil {
		t.Fatalf("resposta deveria trazer a senha temporária: %v (%s)", err, rec.Body.String())
	}
	if len(resultado.TemporaryPassword) < auth.MinPasswordRunes {
		t.Fatalf("senha temporária curta: %q", resultado.TemporaryPassword)
	}
	if bank.sessionsOf("alvo-1") != 0 {
		t.Fatalf("as sessões do usuário resetado deveriam cair, restam %d", bank.sessionsOf("alvo-1"))
	}
	if bank.sessionsOf(bank.user.ID) != 1 {
		t.Fatal("a sessão do admin que fez o reset não pode cair")
	}
	if !bank.byID["alvo-1"].MustChangePassword {
		t.Fatal("o reset deveria marcar troca obrigatória")
	}
	if !auth.VerifyPassword(resultado.TemporaryPassword, bank.byID["alvo-1"].PasswordHash) {
		t.Fatal("o hash guardado deveria conferir com a senha temporária")
	}
}

func TestResetUserPasswordDeUsuarioDesconhecidoResponde404(t *testing.T) {
	bank := bankWithRole(t, "admin")
	bank.byID = map[string]store.User{}
	h := routerForTest(t, nil, sessionConfig(), bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	rec := login.enviar(h, http.MethodPost, "/api/v1/users/00000000-0000-4000-8000-000000000000/password", "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("esperava 404, veio %d (%s)", rec.Code, rec.Body.String())
	}
	assertProblemCode(t, rec, "NOT_FOUND")
}

// Redefinir a senha de alguém é tomar a conta dele: quem não é admin recebe 403, e o alvo fica
// como estava — a senha, as sessões e a trilha.
func TestResetUserPasswordSemPapelAdminResponde403(t *testing.T) {
	for _, papel := range []string{"atendente", "professora"} {
		bank := bankWithRole(t, papel)
		hashOriginal, err := auth.HashPassword("senha-original-do-alvo")
		if err != nil {
			t.Fatalf("preparar hash: %v", err)
		}
		bank.byID = map[string]store.User{
			"alvo-1": {ID: "alvo-1", Email: "alvo@escola.test", Role: "atendente", Active: true, PasswordHash: hashOriginal},
		}
		h := routerForTest(t, nil, sessionConfig(), bank)
		login := loginAs(t, h, "dona@escola.test", testPassword)
		if err := bank.CreateSession(context.Background(), auth.Session{ID: "s1", UserID: "alvo-1", TokenHash: "hash-alvo"}); err != nil {
			t.Fatalf("preparar sessão do alvo: %v", err)
		}

		rec := login.enviar(h, http.MethodPost, "/api/v1/users/alvo-1/password", "")
		if rec.Code != http.StatusForbidden {
			t.Fatalf("%s: esperava 403, veio %d (%s)", papel, rec.Code, rec.Body.String())
		}
		assertProblemCode(t, rec, "FORBIDDEN")

		alvo := bank.byID["alvo-1"]
		if alvo.PasswordHash != hashOriginal || alvo.MustChangePassword {
			t.Fatalf("%s: a senha do alvo não pode ter mudado: %+v", papel, alvo)
		}
		if bank.sessionsOf("alvo-1") != 1 {
			t.Fatalf("%s: a sessão do alvo não pode ter caído, restam %d", papel, bank.sessionsOf("alvo-1"))
		}
		if _, ok := eventoDe(bank, store.ActionUserPasswordReset); ok {
			t.Fatalf("%s: a recusa não pode gravar um reset na trilha", papel)
		}
	}
}

func TestSessaoComSenhaTemporariaSoAlcancaATroca(t *testing.T) {
	bank := bankWithRole(t, "admin")
	bank.user.MustChangePassword = true
	h := routerForTest(t, nil, sessionConfig(), bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	bloqueado := login.enviar(h, http.MethodPost, "/api/v1/users",
		`{"email":"nova@escola.test","role":"admin"}`)
	if bloqueado.Code != http.StatusForbidden {
		t.Fatalf("com senha temporária a rota de admin deveria dar 403, veio %d (%s)", bloqueado.Code, bloqueado.Body.String())
	}
	assertProblemCode(t, bloqueado, "TEMPORARY_PASSWORD_EXPIRED")

	liberado := login.enviar(h, http.MethodPut, "/api/v1/users/me/password",
		`{"current_password":"`+testPassword+`","password":"`+senhaNovaValida+`"}`)
	if liberado.Code != http.StatusNoContent {
		t.Fatalf("a troca de senha deveria ser liberada, veio %d (%s)", liberado.Code, liberado.Body.String())
	}
}
