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
	}
}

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

	rec := sendRequest(h, http.MethodPost, "/api/v1/sessions",
		loginBody(t, "dona@escola.test", testPassword), nil)

	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d (%s)", rec.Code, rec.Body.String())
	}

	cookies := rec.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("expected one cookie, got %d", len(cookies))
	}
	cookie := cookies[0]
	if cookie.Name != sessionCookieName {
		t.Fatalf("cookie should be %s, got %s", sessionCookieName, cookie.Name)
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

	wrongPassword := sendRequest(h, http.MethodPost, "/api/v1/sessions",
		loginBody(t, "dona@escola.test", "senha-errada-12345"), nil)
	missingEmail := sendRequest(h, http.MethodPost, "/api/v1/sessions",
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

	wrong := sendRequest(active, http.MethodPost, "/api/v1/sessions",
		loginBody(t, "dona@escola.test", "senha-errada-12345"), nil)

	inactiveBank := bankWithUser(t)
	inactiveBank.user.Active = false
	inactive := routerForTest(t, nil, sessionConfig(), inactiveBank)

	inactiveResp := sendRequest(inactive, http.MethodPost, "/api/v1/sessions",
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
			rec := sendRequest(h, http.MethodPost, "/api/v1/sessions", tc.body, nil)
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

	first := sendRequest(h, http.MethodPost, "/api/v1/sessions",
		loginBody(t, "dona@escola.test", testPassword), nil)
	oldCookie := first.Result().Cookies()[0]

	second := sendRequest(h, http.MethodPost, "/api/v1/sessions",
		loginBody(t, "dona@escola.test", testPassword), oldCookie)
	if second.Code != http.StatusCreated {
		t.Fatalf("second login expected 201, got %d (%s)", second.Code, second.Body.String())
	}
	newCookie := second.Result().Cookies()[0]
	if newCookie.Value == oldCookie.Value {
		t.Fatal("login must rotate the session token")
	}
	if bank.totalSessions() != 1 {
		t.Fatalf("old session should be revoked, have %d", bank.totalSessions())
	}

	if stale := sendRequest(h, http.MethodDelete, "/api/v1/sessions", "", oldCookie); stale.Code != http.StatusUnauthorized {
		t.Fatalf("old token should be rejected with 401, got %d", stale.Code)
	}
	if fresh := sendRequest(h, http.MethodDelete, "/api/v1/sessions", "", newCookie); fresh.Code != http.StatusNoContent {
		t.Fatalf("new token should log out with 204, got %d", fresh.Code)
	}
}

func TestLogoutRevokesSessionAndClearsCookie(t *testing.T) {
	bank := bankWithUser(t)
	h := routerForTest(t, nil, sessionConfig(), bank)

	login := sendRequest(h, http.MethodPost, "/api/v1/sessions",
		loginBody(t, "dona@escola.test", testPassword), nil)
	cookie := login.Result().Cookies()[0]

	logout := sendRequest(h, http.MethodDelete, "/api/v1/sessions", "", cookie)
	if logout.Code != http.StatusNoContent {
		t.Fatalf("expected 204, got %d", logout.Code)
	}
	cleared := logout.Result().Cookies()
	if len(cleared) != 1 || cleared[0].MaxAge >= 0 {
		t.Fatalf("logout should clear the cookie: %+v", cleared)
	}
	if bank.totalSessions() != 0 {
		t.Fatalf("session should be deleted, %d remain", bank.totalSessions())
	}
	if reuse := sendRequest(h, http.MethodDelete, "/api/v1/sessions", "", cookie); reuse.Code != http.StatusUnauthorized {
		t.Fatalf("revoked token should return 401, got %d", reuse.Code)
	}
}

func TestLogoutWithoutCookieReturns401(t *testing.T) {
	h := routerForTest(t, nil, sessionConfig(), bankWithUser(t))

	rec := sendRequest(h, http.MethodDelete, "/api/v1/sessions", "", nil)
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
		sessions: auth.NewSessionService(bank, 30*time.Minute, 168*time.Hour, clock),
		throttle: auth.NewLoginThrottle(auth.DefaultLoginPolicy(), clock),
		duration: 168 * time.Hour,
		logger:   slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)),
	}
	e := echo.New()
	e.POST("/api/v1/sessions", authn.createSession)
	e.DELETE("/api/v1/sessions", authn.endSession)

	login := sendRequest(e, http.MethodPost, "/api/v1/sessions",
		loginBody(t, "dona@escola.test", testPassword), nil)
	cookie := login.Result().Cookies()[0]

	now = now.Add(31 * time.Minute)
	expired := sendRequest(e, http.MethodDelete, "/api/v1/sessions", "", cookie)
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

	rec := sendRequest(h, http.MethodPost, "/api/v1/sessions",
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

	rec := sendRequest(h, http.MethodPost, "/api/v1/sessions",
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

	rec := sendRequest(h, http.MethodPost, "/api/v1/sessions",
		loginBody(t, "dona@escola.test", testPassword), nil)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("database failure should return 500, got %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), context.DeadlineExceeded.Error()) {
		t.Fatalf("response must not leak internal error: %s", rec.Body.String())
	}
}

var _ Users = (*store.Postgres)(nil)
