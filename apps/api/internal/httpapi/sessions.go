package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"net/mail"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/labstack/echo/v4"

	"github.com/rafabene/avantpro-prospecta/apps/api/internal/api"
	"github.com/rafabene/avantpro-prospecta/apps/api/internal/auth"
	"github.com/rafabene/avantpro-prospecta/apps/api/internal/store"
)

// sessionCookieName uses the __Host- prefix: Secure, Path=/ and no Domain, so a
// subdomain cannot overwrite the session cookie.
const sessionCookieName = "__Host-session"

// sessionContextKey carrega a sessão resolvida no contexto da requisição.
const sessionContextKey = "session"

// csrfHeaderName é onde o front reenvia o token de CSRF; csrfCookieName é de onde ele lê.
// O cookie repete o `__Host-` da sessão, mas **não** é HttpOnly: o front precisa lê-lo.
const (
	csrfHeaderName = "X-CSRF-Token"
	csrfCookieName = "__Host-csrf"
)

// Users é o que a API precisa do banco para login, senha e cadastro.
type Users interface {
	UserByEmail(ctx context.Context, email string) (store.User, error)
	UserByID(ctx context.Context, id string) (store.User, error)
	CreateUser(ctx context.Context, u store.User, passwordHash string) error
	UpdatePassword(ctx context.Context, userID, passwordHash string, mustChangePassword bool) error
}

type authenticator struct {
	users    Users
	sessions *auth.SessionService
	throttle *auth.LoginThrottle
	duration time.Duration
	logger   *slog.Logger
	// origemPermitida é a allowlist de um valor só: a origem do front (ADR-018).
	origemPermitida string
}

// createSession atende POST /api/v1/sessions.
func (a *authenticator) createSession(c echo.Context) error {
	var body api.CreateSessionJSONBody
	if err := c.Bind(&body); err != nil {
		return problem(c, http.StatusBadRequest, "VALIDATION_FAILED", "Corpo inválido", "")
	}

	email := strings.TrimSpace(body.Email)
	if !validEmail(email) || !validPassword(body.Password) {
		return problem(c, http.StatusBadRequest, "VALIDATION_FAILED", "E-mail ou senha inválidos", "")
	}

	ctx := c.Request().Context()
	ip := c.RealIP()

	// Barra antes do Argon2: gastar hash numa conta já em espera é DoS de graça.
	if espera := a.throttle.RetryAfter(email, ip); espera > 0 {
		c.Response().Header().Set("Retry-After", strconv.Itoa(segundosParaEspera(espera)))
		return problem(c, http.StatusTooManyRequests, "TOO_MANY_ATTEMPTS", "Muitas tentativas de login", "")
	}

	usuario, err := a.users.UserByEmail(ctx, email)
	if errors.Is(err, store.ErrNotFound) {
		// Hash de um valor falso para e-mail inexistente custar o mesmo que senha errada.
		auth.VerifyPassword(body.Password, auth.DummyPasswordHash())
		a.falhaDeLogin(ctx, email, ip)
		return problem(c, http.StatusUnauthorized, "UNAUTHENTICATED", "Credenciais inválidas", "")
	}
	if err != nil {
		a.logger.ErrorContext(ctx, "falha ao buscar usuário no login", "error", err)
		return problem(c, http.StatusInternalServerError, "INTERNAL", "Não foi possível iniciar a sessão", "")
	}

	if !auth.VerifyPassword(body.Password, usuario.PasswordHash) || !usuario.Active {
		a.falhaDeLogin(ctx, email, ip)
		return problem(c, http.StatusUnauthorized, "UNAUTHENTICATED", "Credenciais inválidas", "")
	}

	if auth.PasswordHashNeedsRehash(usuario.PasswordHash) {
		novoHash, err := auth.HashPassword(body.Password)
		if err == nil {
			err = a.users.UpdatePassword(ctx, usuario.ID, novoHash, usuario.MustChangePassword)
		}
		if err != nil {
			a.logger.ErrorContext(ctx, "falha ao rehash da senha no login", "error", err)
			return problem(c, http.StatusInternalServerError, "INTERNAL", "Não foi possível iniciar a sessão", "")
		}
	}

	// Login com sessão existente é rotação: o token anterior para de funcionar e o
	// navegador recebe cookie novo.
	if previous := sessionTokenFromCookie(c); previous != "" {
		if err := a.sessions.Revoke(ctx, previous); err != nil && !errors.Is(err, auth.ErrInvalidSession) {
			a.logger.ErrorContext(ctx, "falha ao revogar sessão anterior no login", "error", err)
			return problem(c, http.StatusInternalServerError, "INTERNAL", "Não foi possível iniciar a sessão", "")
		}
	}

	token, csrf, err := a.sessions.Create(ctx, usuario.ID, usuario.Role, usuario.MustChangePassword)
	if err != nil {
		a.logger.ErrorContext(ctx, "falha ao criar sessão", "error", err)
		return problem(c, http.StatusInternalServerError, "INTERNAL", "Não foi possível iniciar a sessão", "")
	}

	a.throttle.Reset(email)
	a.setSessionCookie(c, token)
	a.setCSRFCookie(c, csrf)
	return c.NoContent(http.StatusCreated)
}

// falhaDeLogin conta a tentativa e alerta o admin ao cruzar o limite. O e-mail vai
// hasheado: o padrão de segurança proíbe logar o endereço completo.
func (a *authenticator) falhaDeLogin(ctx context.Context, email, ip string) {
	total := a.throttle.RegisterFailure(email, ip)
	if total == a.throttle.Policy().AccountThreshold {
		a.logger.WarnContext(ctx, "conta bloqueada por tentativas de login",
			"email_hash", auth.EmailHash(email), "ip", ip)
	}
}

// endSession atende DELETE /api/v1/sessions.
func (a *authenticator) endSession(c echo.Context) error {
	token := sessionTokenFromCookie(c)
	if token == "" {
		return problem(c, http.StatusUnauthorized, "UNAUTHENTICATED", "Sem sessão", "")
	}

	ctx := c.Request().Context()

	// Logout exige sessão válida: token expirado responde 401, não 204.
	if _, err := a.sessions.Resolve(ctx, token); err != nil {
		if errors.Is(err, auth.ErrInvalidSession) || errors.Is(err, auth.ErrExpiredSession) {
			a.clearCookies(c)
			return problem(c, http.StatusUnauthorized, "UNAUTHENTICATED", "Sem sessão", "")
		}
		a.logger.ErrorContext(ctx, "falha ao resolver sessão no logout", "error", err)
		return problem(c, http.StatusInternalServerError, "INTERNAL", "Não foi possível encerrar a sessão", "")
	}

	if err := a.sessions.Revoke(ctx, token); err != nil {
		if errors.Is(err, auth.ErrInvalidSession) {
			a.clearCookies(c)
			return problem(c, http.StatusUnauthorized, "UNAUTHENTICATED", "Sem sessão", "")
		}
		a.logger.ErrorContext(ctx, "falha ao revogar sessão no logout", "error", err)
		return problem(c, http.StatusInternalServerError, "INTERNAL", "Não foi possível encerrar a sessão", "")
	}

	a.clearCookies(c)
	return c.NoContent(http.StatusNoContent)
}

// changePassword atende PUT /api/v1/sessions/password. É a única rota liberada enquanto a
// senha temporária não for trocada.
func (a *authenticator) changePassword(c echo.Context) error {
	sessao, ok := sessaoDoContexto(c)
	if !ok {
		return problem(c, http.StatusUnauthorized, "UNAUTHENTICATED", "Sem sessão", "")
	}

	var body api.ChangePasswordBody
	if err := c.Bind(&body); err != nil {
		return problem(c, http.StatusBadRequest, "VALIDATION_FAILED", "Corpo inválido", "")
	}
	if body.CurrentPassword == "" || !validPassword(body.Password) {
		return problem(c, http.StatusBadRequest, "VALIDATION_FAILED", "Senha atual ausente ou nova inválida", "")
	}

	ctx := c.Request().Context()
	usuario, err := a.users.UserByID(ctx, sessao.UserID)
	if errors.Is(err, store.ErrNotFound) {
		return problem(c, http.StatusUnauthorized, "UNAUTHENTICATED", "Sem sessão", "")
	}
	if err != nil {
		a.logger.ErrorContext(ctx, "falha ao buscar usuário na troca de senha", "error", err)
		return problem(c, http.StatusInternalServerError, "INTERNAL", "Não foi possível trocar a senha", "")
	}

	if !auth.VerifyPassword(body.CurrentPassword, usuario.PasswordHash) {
		return problem(c, http.StatusUnauthorized, "UNAUTHENTICATED", "Senha atual inválida", "")
	}
	// Repetir a senha não cumpriria a troca obrigatória do primeiro acesso.
	if auth.VerifyPassword(body.Password, usuario.PasswordHash) {
		return problem(c, http.StatusBadRequest, "VALIDATION_FAILED", "A nova senha precisa ser diferente da atual", "")
	}

	novoHash, err := auth.HashPassword(body.Password)
	if err != nil {
		a.logger.ErrorContext(ctx, "falha ao gerar hash da nova senha", "error", err)
		return problem(c, http.StatusInternalServerError, "INTERNAL", "Não foi possível trocar a senha", "")
	}
	if err := a.users.UpdatePassword(ctx, usuario.ID, novoHash, false); err != nil {
		a.logger.ErrorContext(ctx, "falha ao gravar a nova senha", "error", err)
		return problem(c, http.StatusInternalServerError, "INTERNAL", "Não foi possível trocar a senha", "")
	}

	// Troca de senha revoga todas as sessões, inclusive esta: o cliente volta ao login.
	if err := a.sessions.RevokeAllForUser(ctx, usuario.ID); err != nil {
		a.logger.ErrorContext(ctx, "falha ao revogar sessões após troca de senha", "error", err)
		return problem(c, http.StatusInternalServerError, "INTERNAL", "Não foi possível trocar a senha", "")
	}

	a.clearCookies(c)
	return c.NoContent(http.StatusNoContent)
}

// withSession resolve o cookie em sessão e a coloca no contexto; 401 se não houver.
func (a *authenticator) withSession(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c echo.Context) error {
		token := sessionTokenFromCookie(c)
		if token == "" {
			return problem(c, http.StatusUnauthorized, "UNAUTHENTICATED", "Sem sessão", "")
		}

		ctx := c.Request().Context()
		sessao, err := a.sessions.Resolve(ctx, token)
		if err != nil {
			if errors.Is(err, auth.ErrInvalidSession) || errors.Is(err, auth.ErrExpiredSession) {
				a.clearCookies(c)
				return problem(c, http.StatusUnauthorized, "UNAUTHENTICATED", "Sem sessão", "")
			}
			a.logger.ErrorContext(ctx, "falha ao resolver sessão", "error", err)
			return problem(c, http.StatusInternalServerError, "INTERNAL", "Não foi possível validar a sessão", "")
		}

		c.Set(sessionContextKey, sessao)
		return next(c)
	}
}

func sessaoDoContexto(c echo.Context) (auth.Session, bool) {
	sessao, ok := c.Get(sessionContextKey).(auth.Session)
	return sessao, ok
}

func (a *authenticator) setSessionCookie(c echo.Context, token string) {
	c.SetCookie(&http.Cookie{
		Name:     sessionCookieName,
		Value:    token,
		Path:     "/",
		MaxAge:   int(a.duration.Seconds()),
		Secure:   true,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
}

// setCSRFCookie entrega o token ao front. Não é HttpOnly de propósito: o front precisa
// lê-lo para reenviar no cabeçalho. O valor que vale é o do servidor, ligado à sessão.
func (a *authenticator) setCSRFCookie(c echo.Context, token string) {
	c.SetCookie(&http.Cookie{
		Name:     csrfCookieName,
		Value:    token,
		Path:     "/",
		MaxAge:   int(a.duration.Seconds()),
		Secure:   true,
		HttpOnly: false,
		SameSite: http.SameSiteLaxMode,
	})
}

// clearCookies derruba os dois: sem sessão, o token de CSRF não serve para nada.
func (a *authenticator) clearCookies(c echo.Context) {
	a.clearSessionCookie(c)
	c.SetCookie(&http.Cookie{
		Name:     csrfCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		Secure:   true,
		HttpOnly: false,
		SameSite: http.SameSiteLaxMode,
	})
}

func (a *authenticator) clearSessionCookie(c echo.Context) {
	c.SetCookie(&http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		Secure:   true,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
}

func sessionTokenFromCookie(c echo.Context) string {
	cookie, err := c.Cookie(sessionCookieName)
	if err != nil {
		return ""
	}
	return cookie.Value
}

func validEmail(value string) bool {
	if value == "" || strings.ContainsAny(value, " \t\r\n") {
		return false
	}
	addr, err := mail.ParseAddress(value)
	return err == nil && addr.Address == value && strings.Contains(value, "@")
}

func validPassword(password string) bool {
	return utf8.RuneCountInString(password) >= auth.MinPasswordRunes &&
		len(password) <= auth.MaxPasswordBytes
}

func segundosParaEspera(espera time.Duration) int {
	segundos := int(math.Ceil(espera.Seconds()))
	if segundos < 1 {
		return 1
	}
	return segundos
}
