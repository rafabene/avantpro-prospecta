package httpapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/argon2"

	"github.com/labstack/echo/v4"

	"github.com/rafabene/avantpro-prospecta/apps/api/internal/auth"
	"github.com/rafabene/avantpro-prospecta/apps/api/internal/config"
	"github.com/rafabene/avantpro-prospecta/apps/api/internal/store"
)

// testPassword é valor de fixture, não segredo: senha de teste do handler de login.
const testPassword = "senha-correta-123" //gitleaks:allow

var testUserOnce = sync.OnceValues(func() (store.User, error) {
	hash, err := auth.HashPassword(testPassword)
	if err != nil {
		return store.User{}, err
	}
	return store.User{
		ID:           "7f6a7f36-0000-4000-8000-000000000001",
		Email:        "dona@escola.test",
		PasswordHash: hash,
		Role:         "admin",
		Active:       true,
	}, nil
})

func bankWithUser(t *testing.T) *fakeBanco {
	t.Helper()
	user, err := testUserOnce()
	if err != nil {
		t.Fatalf("test password hash: %v", err)
	}
	return &fakeBanco{user: user}
}

func sessionConfig() *config.Config {
	return &config.Config{
		Environment:        "development",
		CORSOrigin:         "http://localhost:5173",
		SessionIdleTTL:     30 * time.Minute,
		SessionAbsoluteTTL: 168 * time.Hour,
		// A posse é configuração desde a #80: o teste lê daqui o que espera ver pedido ao banco.
		PosseTTL: 2 * time.Minute,
		// O preço do template, da #202: `autenticacao` fica de fora de propósito, para o teste do
		// catálogo provar o custo nulo de quem não tem preço configurado.
		TemplateCosts: map[string]int{"marketing": 35, "utilidade": 8},
		// O fuso da escola mede a espera útil (ADR-005): as pendências derivadas contam por ele, e
		// a lista da inbox o usa para derivar o SLA estourado (F0.7).
		SchoolTimezone: fusoDaEscola,
	}
}

// fusoDaEscola carrega o fuso pelo nome IANA, como o `SCHOOL_TIMEZONE` faz na subida. O teste
// nunca usa `time.Local`: se dependesse do fuso da máquina, passaria aqui e falharia em outro lugar.
var fusoDaEscola = func() *time.Location {
	loc, err := time.LoadLocation("America/Sao_Paulo")
	if err != nil {
		panic(err)
	}
	return loc
}()

func sendRequest(h http.Handler, method, target, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func loginBody(t *testing.T, email, password string) string {
	t.Helper()
	body, err := json.Marshal(map[string]string{"email": email, "password": password})
	if err != nil {
		t.Fatalf("marshal login body: %v", err)
	}
	return string(body)
}

func TestLoginCreatesSessionWithSecureCookie(t *testing.T) {
	bank := bankWithUser(t)
	h := routerForTest(t, nil, sessionConfig(), bank)

	rec := sendRequest(h, http.MethodPost, "/api/v1/login",
		loginBody(t, "dona@escola.test", testPassword), nil)

	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d (%s)", rec.Code, rec.Body.String())
	}

	cookie := cookieDe(rec, sessionCookieName)
	if cookie == nil {
		t.Fatalf("login deveria definir %s: %+v", sessionCookieName, rec.Result().Cookies())
	}
	csrf := cookieDe(rec, csrfCookieName)
	if csrf == nil {
		t.Fatalf("login deveria definir %s: %+v", csrfCookieName, rec.Result().Cookies())
	}
	if !csrf.Secure || csrf.HttpOnly {
		t.Fatalf("o cookie de CSRF precisa ser Secure e legível pelo front, sem HttpOnly: %+v", csrf)
	}
	if !cookie.Secure || !cookie.HttpOnly {
		t.Fatalf("cookie needs Secure and HttpOnly: %+v", cookie)
	}
	if cookie.SameSite != http.SameSiteLaxMode {
		t.Fatalf("expected SameSite Lax, got %v", cookie.SameSite)
	}
	if cookie.Path != "/" || cookie.Domain != "" {
		t.Fatalf("__Host- cookie needs Path=/ and no Domain: %+v", cookie)
	}
	if cookie.MaxAge <= 0 {
		t.Fatalf("cookie should have a positive MaxAge, got %d", cookie.MaxAge)
	}
	if bank.totalSessions() != 1 {
		t.Fatalf("expected one session in store, got %d", bank.totalSessions())
	}
	for _, storedHash := range bank.sessionHashes() {
		if storedHash == cookie.Value {
			t.Fatal("clear token must never be stored in the session table")
		}
	}
	if cookie.Value == "" {
		t.Fatal("cookie token must not be empty")
	}
}

func TestLoginDoesNotDistinguishMissingEmailFromWrongPassword(t *testing.T) {
	bank := bankWithUser(t)
	h := routerForTest(t, nil, sessionConfig(), bank)

	wrongPassword := sendRequest(h, http.MethodPost, "/api/v1/login",
		loginBody(t, "dona@escola.test", "senha-errada-12345"), nil)
	missingEmail := sendRequest(h, http.MethodPost, "/api/v1/login",
		loginBody(t, "ninguem@escola.test", testPassword), nil)

	if wrongPassword.Code != http.StatusUnauthorized || missingEmail.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for both, got %d and %d", wrongPassword.Code, missingEmail.Code)
	}
	if wrongPassword.Body.String() != missingEmail.Body.String() {
		t.Fatalf("response must be identical:\n%s\n%s",
			wrongPassword.Body.String(), missingEmail.Body.String())
	}
	if contentType := wrongPassword.Header().Get("Content-Type"); contentType != "application/problem+json" {
		t.Fatalf("error should be problem+json, got %q", contentType)
	}

	var problem struct {
		Type   string `json:"type"`
		Status int    `json:"status"`
		Code   string `json:"code"`
	}
	if err := json.Unmarshal(wrongPassword.Body.Bytes(), &problem); err != nil {
		t.Fatalf("problem should be JSON: %v", err)
	}
	if problem.Code != "UNAUTHENTICATED" || problem.Status != http.StatusUnauthorized ||
		!strings.HasSuffix(problem.Type, "/unauthenticated") {
		t.Fatalf("unexpected problem: %+v", problem)
	}
}

func TestLoginRejectsInactiveUserWithSameGenericError(t *testing.T) {
	activeBank := bankWithUser(t)
	active := routerForTest(t, nil, sessionConfig(), activeBank)

	wrong := sendRequest(active, http.MethodPost, "/api/v1/login",
		loginBody(t, "dona@escola.test", "senha-errada-12345"), nil)

	inactiveBank := bankWithUser(t)
	inactiveBank.user.Active = false
	inactive := routerForTest(t, nil, sessionConfig(), inactiveBank)

	inactiveResp := sendRequest(inactive, http.MethodPost, "/api/v1/login",
		loginBody(t, "dona@escola.test", testPassword), nil)

	if inactiveResp.Code != http.StatusUnauthorized {
		t.Fatalf("inactive user should get 401, got %d", inactiveResp.Code)
	}
	if inactiveResp.Body.String() != wrong.Body.String() {
		t.Fatalf("inactive response must match generic error: %s vs %s",
			inactiveResp.Body.String(), wrong.Body.String())
	}
	if inactiveBank.totalSessions() != 0 {
		t.Fatal("inactive user must not get a session")
	}
}

func TestLoginRejectsInvalidPayload(t *testing.T) {
	h := routerForTest(t, nil, sessionConfig(), bankWithUser(t))

	cases := []struct {
		name string
		body string
	}{
		{"malformed json", `{"email":`},
		{"missing fields", `{}`},
		{"invalid email", loginBody(t, "nao-e-email", testPassword)},
		{"short password", loginBody(t, "dona@escola.test", "curta")},
		{"oversized password", loginBody(t, "dona@escola.test", strings.Repeat("a", 129))},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := sendRequest(h, http.MethodPost, "/api/v1/login", tc.body, nil)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("expected 400, got %d (%s)", rec.Code, rec.Body.String())
			}
			var problem struct {
				Code string `json:"code"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &problem); err != nil || problem.Code != "VALIDATION_FAILED" {
				t.Fatalf("expected VALIDATION_FAILED, got %s", rec.Body.String())
			}
		})
	}
}

func TestLoginRotatesExistingSession(t *testing.T) {
	bank := bankWithUser(t)
	h := routerForTest(t, nil, sessionConfig(), bank)

	first := sendRequest(h, http.MethodPost, "/api/v1/login",
		loginBody(t, "dona@escola.test", testPassword), nil)
	antiga := credenciais{sessao: cookieDe(first, sessionCookieName), csrf: cookieDe(first, csrfCookieName).Value}

	segundoLogin := sendRequest(h, http.MethodPost, "/api/v1/login",
		loginBody(t, "dona@escola.test", testPassword), antiga.sessao)
	if segundoLogin.Code != http.StatusCreated {
		t.Fatalf("segundo login esperava 201, veio %d (%s)", segundoLogin.Code, segundoLogin.Body.String())
	}
	nova := credenciais{sessao: cookieDe(segundoLogin, sessionCookieName), csrf: cookieDe(segundoLogin, csrfCookieName).Value}

	if nova.sessao.Value == antiga.sessao.Value {
		t.Fatal("o login tem que rotacionar o token de sessão")
	}
	// O CSRF gira junto: manter o antigo seria manter válido o que o login trocou.
	if nova.csrf == antiga.csrf {
		t.Fatal("o login tem que rotacionar também o token de CSRF")
	}
	if bank.totalSessions() != 1 {
		t.Fatalf("a sessão antiga deveria sair, restam %d", bank.totalSessions())
	}

	if stale := antiga.enviar(h, http.MethodDelete, "/api/v1/logout", ""); stale.Code != http.StatusUnauthorized {
		t.Fatalf("token antigo deveria dar 401, veio %d", stale.Code)
	}
	if fresh := nova.enviar(h, http.MethodDelete, "/api/v1/logout", ""); fresh.Code != http.StatusNoContent {
		t.Fatalf("token novo deveria sair com 204, veio %d", fresh.Code)
	}
}

func TestLogoutRevokesSessionAndClearsCookie(t *testing.T) {
	bank := bankWithUser(t)
	h := routerForTest(t, nil, sessionConfig(), bank)

	login := loginAs(t, h, "dona@escola.test", testPassword)

	logout := login.enviar(h, http.MethodDelete, "/api/v1/logout", "")
	if logout.Code != http.StatusNoContent {
		t.Fatalf("esperava 204, veio %d", logout.Code)
	}
	limpos := logout.Result().Cookies()
	if len(limpos) != 2 {
		t.Fatalf("logout deveria limpar sessão e CSRF, veio %d: %+v", len(limpos), limpos)
	}
	for _, c := range limpos {
		if c.MaxAge >= 0 {
			t.Fatalf("cookie %s não foi limpo: %+v", c.Name, c)
		}
	}
	if bank.totalSessions() != 0 {
		t.Fatalf("a sessão deveria ser apagada, restam %d", bank.totalSessions())
	}
	if reuse := login.enviar(h, http.MethodDelete, "/api/v1/logout", ""); reuse.Code != http.StatusUnauthorized {
		t.Fatalf("token revogado deveria dar 401, veio %d", reuse.Code)
	}
}

func TestLogoutWithoutCookieReturns401(t *testing.T) {
	h := routerForTest(t, nil, sessionConfig(), bankWithUser(t))

	rec := sendRequest(h, http.MethodDelete, "/api/v1/logout", "", nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", rec.Code)
	}
}

func TestExpiredIdleSessionReturns401AndIsNotRenewed(t *testing.T) {
	bank := bankWithUser(t)
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	authn := &authenticator{
		users:    bank,
		audit:    bank,
		sessions: auth.NewSessionService(bank, 30*time.Minute, 168*time.Hour, clock),
		throttle: auth.NewLoginThrottle(auth.DefaultLoginPolicy(), clock),
		duration: 168 * time.Hour,
		logger:   slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)),
	}
	e := echo.New()
	e.POST("/api/v1/login", authn.createSession)
	e.DELETE("/api/v1/logout", authn.endSession)

	login := sendRequest(e, http.MethodPost, "/api/v1/login",
		loginBody(t, "dona@escola.test", testPassword), nil)
	cookie := login.Result().Cookies()[0]

	now = now.Add(31 * time.Minute)
	expired := sendRequest(e, http.MethodDelete, "/api/v1/logout", "", cookie)
	if expired.Code != http.StatusUnauthorized {
		t.Fatalf("idle-expired session should return 401, got %d (%s)", expired.Code, expired.Body.String())
	}
	if bank.totalSessions() != 0 {
		t.Fatalf("expired session should be deleted, not renewed: %d", bank.totalSessions())
	}
}

func TestPasswordHashIsRehashedOnLogin(t *testing.T) {
	bank := bankWithUser(t)
	// Gera hash válido com o paralelismo antigo para a verificação passar e disparar o
	// rehash com os parâmetros atuais.
	salt := []byte("0123456789abcdef")
	key := argon2.IDKey([]byte(testPassword), salt, 3, 64*1024, 2, 32)
	bank.user.PasswordHash = fmt.Sprintf("$argon2id$v=19$m=65536,t=3,p=2$%s$%s",
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(key))
	h := routerForTest(t, nil, sessionConfig(), bank)

	rec := sendRequest(h, http.MethodPost, "/api/v1/login",
		loginBody(t, "dona@escola.test", testPassword), nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("login with old hash expected 201, got %d (%s)", rec.Code, rec.Body.String())
	}
	if !strings.HasPrefix(bank.updatedPasswordHash, "$argon2id$v=19$m=65536,t=3,p=4$") {
		t.Fatalf("password hash should be rehashed with current parameters: %q", bank.updatedPasswordHash)
	}
	if !auth.VerifyPassword(testPassword, bank.updatedPasswordHash) {
		t.Fatal("rehashed password should verify")
	}
}

func TestLoginDoesNotLeakSecretsInLog(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&buf, nil))
	h := routerForTest(t, log, sessionConfig(), bankWithUser(t))

	rec := sendRequest(h, http.MethodPost, "/api/v1/login",
		loginBody(t, "dona@escola.test", testPassword), nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d", rec.Code)
	}
	token := rec.Result().Cookies()[0].Value

	line := buf.String()
	for _, secret := range []string{token, testPassword, "dona@escola.test"} {
		if strings.Contains(line, secret) {
			t.Fatalf("log must not contain %q: %s", secret, line)
		}
	}
}

func TestLoginPropagatesDatabaseFailure(t *testing.T) {
	bank := bankWithUser(t)
	bank.userErr = context.DeadlineExceeded
	h := routerForTest(t, nil, sessionConfig(), bank)

	rec := sendRequest(h, http.MethodPost, "/api/v1/login",
		loginBody(t, "dona@escola.test", testPassword), nil)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("database failure should return 500, got %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), context.DeadlineExceeded.Error()) {
		t.Fatalf("response must not leak internal error: %s", rec.Body.String())
	}
}

var _ Users = (*store.Postgres)(nil)
