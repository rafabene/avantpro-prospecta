package httpapi

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"testing"
	"time"

	"github.com/labstack/echo/v4"

	"github.com/rafabene/avantpro-prospecta/apps/api/internal/auth"
)

const senhaNovaValida = "senha-nova-123456"
const senhaErrada = "senha-errada-12345"

func TestTrocaDeSenhaRevogaTodasAsSessoesELimpaCookie(t *testing.T) {
	bank := bankWithRole(t, "admin")
	h := routerForTest(t, nil, sessionConfig(), bank)
	cookie := loginAs(t, h, "dona@escola.test", testPassword)

	// Uma segunda sessão do mesmo usuário também precisa cair.
	if err := bank.CreateSession(context.Background(), auth.Session{ID: "outra", UserID: bank.user.ID, TokenHash: "outro-hash"}); err != nil {
		t.Fatalf("preparar segunda sessão: %v", err)
	}

	rec := sendRequest(h, http.MethodPut, "/api/v1/sessions/password",
		`{"current_password":"`+testPassword+`","password":"`+senhaNovaValida+`"}`, cookie)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("esperava 204, veio %d (%s)", rec.Code, rec.Body.String())
	}
	limpo := rec.Result().Cookies()
	if len(limpo) != 1 || limpo[0].MaxAge >= 0 {
		t.Fatalf("a troca deveria limpar o cookie: %+v", limpo)
	}
	if bank.totalSessions() != 0 {
		t.Fatalf("todas as sessões deveriam cair, restam %d", bank.totalSessions())
	}
	if bank.updatedMustChange {
		t.Fatal("a troca deveria limpar a marca de troca obrigatória")
	}
	if !auth.VerifyPassword(senhaNovaValida, bank.updatedPasswordHash) {
		t.Fatal("o hash guardado deveria conferir com a senha nova")
	}

	if repetido := sendRequest(h, http.MethodPut, "/api/v1/sessions/password",
		`{"current_password":"`+senhaNovaValida+`","password":"`+senhaNovaValida+`"}`, cookie); repetido.Code != http.StatusUnauthorized {
		t.Fatalf("sessão revogada deveria dar 401, veio %d", repetido.Code)
	}
}

func TestTrocaDeSenhaRejeitaSenhaAtualErrada(t *testing.T) {
	bank := bankWithRole(t, "admin")
	h := routerForTest(t, nil, sessionConfig(), bank)
	cookie := loginAs(t, h, "dona@escola.test", testPassword)

	rec := sendRequest(h, http.MethodPut, "/api/v1/sessions/password",
		`{"current_password":"`+senhaErrada+`","password":"`+senhaNovaValida+`"}`, cookie)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("esperava 401, veio %d (%s)", rec.Code, rec.Body.String())
	}
	assertProblemCode(t, rec, "UNAUTHENTICATED")
	if bank.updatedPasswordHash != "" {
		t.Fatal("senha atual errada não pode trocar nada")
	}
}

func TestTrocaDeSenhaRejeitaRepetirAAtual(t *testing.T) {
	bank := bankWithRole(t, "admin")
	h := routerForTest(t, nil, sessionConfig(), bank)
	cookie := loginAs(t, h, "dona@escola.test", testPassword)

	rec := sendRequest(h, http.MethodPut, "/api/v1/sessions/password",
		`{"current_password":"`+testPassword+`","password":"`+testPassword+`"}`, cookie)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("repetir a senha não cumpriria a troca: esperava 400, veio %d (%s)", rec.Code, rec.Body.String())
	}
	assertProblemCode(t, rec, "VALIDATION_FAILED")
}

func TestTrocaDeSenhaRejeitaNovaCurta(t *testing.T) {
	bank := bankWithRole(t, "admin")
	h := routerForTest(t, nil, sessionConfig(), bank)
	cookie := loginAs(t, h, "dona@escola.test", testPassword)

	rec := sendRequest(h, http.MethodPut, "/api/v1/sessions/password",
		`{"current_password":"`+testPassword+`","password":"curta"}`, cookie)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("esperava 400, veio %d (%s)", rec.Code, rec.Body.String())
	}
	assertProblemCode(t, rec, "VALIDATION_FAILED")
}

func TestTrocaDeSenhaSemSessaoResponde401(t *testing.T) {
	h := routerForTest(t, nil, sessionConfig(), bankWithRole(t, "admin"))

	rec := sendRequest(h, http.MethodPut, "/api/v1/sessions/password",
		`{"current_password":"`+testPassword+`","password":"`+senhaNovaValida+`"}`, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("esperava 401, veio %d", rec.Code)
	}
	assertProblemCode(t, rec, "UNAUTHENTICATED")
}

func TestLoginBloqueadoPorTentativasResponde429(t *testing.T) {
	bank := bankWithRole(t, "admin")
	agora := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time { return agora }
	authn := &authenticator{
		users:    bank,
		sessions: auth.NewSessionService(bank, 30*time.Minute, 168*time.Hour, clock),
		throttle: auth.NewLoginThrottle(auth.LoginPolicy{
			AccountThreshold: 2, IPThreshold: 100, IPWindow: time.Hour,
			BaseBackoff: time.Minute, MaxBackoff: time.Hour,
		}, clock),
		duration: 168 * time.Hour,
		logger:   slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)),
	}
	e := echo.New()
	e.POST("/api/v1/sessions", authn.createSession)

	for i := 0; i < 2; i++ {
		rec := sendRequest(e, http.MethodPost, "/api/v1/sessions",
			loginBody(t, "dona@escola.test", "senha-errada-12345"), nil)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("falha %d esperava 401, veio %d", i, rec.Code)
		}
	}

	bloqueado := sendRequest(e, http.MethodPost, "/api/v1/sessions",
		loginBody(t, "dona@escola.test", testPassword), nil)
	if bloqueado.Code != http.StatusTooManyRequests {
		t.Fatalf("esperava 429, veio %d (%s)", bloqueado.Code, bloqueado.Body.String())
	}
	assertProblemCode(t, bloqueado, "TOO_MANY_ATTEMPTS")
	if bloqueado.Header().Get("Retry-After") == "" {
		t.Fatal("429 de limite de login precisa de Retry-After")
	}
}
