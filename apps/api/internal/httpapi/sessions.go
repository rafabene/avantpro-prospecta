package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/mail"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/labstack/echo/v4"

	"github.com/rafabene/avantpro-prospecta/apps/api/internal/api"
	"github.com/rafabene/avantpro-prospecta/apps/api/internal/auth"
	"github.com/rafabene/avantpro-prospecta/apps/api/internal/store"
)

// sessionCookieName usa o prefixo __Host-: Secure, Path=/ e sem Domain, para um
// subdomínio não sobrescrever o cookie de sessão.
const sessionCookieName = "__Host-session"

// Users é o que o login precisa do banco.
type Users interface {
	UserByEmail(ctx context.Context, email string) (store.User, error)
	UpdatePasswordHash(ctx context.Context, userID, passwordHash string) error
}

type authenticator struct {
	users    Users
	sessions *auth.SessionService
	duration time.Duration
	logger   *slog.Logger
}

// createSession atende POST /api/v1/sessions.
func (a *authenticator) createSession(c echo.Context) error {
	var body api.CreateSessionJSONBody
	if err := c.Bind(&body); err != nil {
		return problem(c, http.StatusBadRequest, "VALIDATION_FAILED", "Corpo inválido", "")
	}

	email := strings.TrimSpace(string(body.Email))
	if !validEmail(email) || !validPassword(body.Password) {
		return problem(c, http.StatusBadRequest, "VALIDATION_FAILED", "E-mail ou senha inválidos", "")
	}

	ctx := c.Request().Context()
	user, err := a.users.UserByEmail(ctx, email)
	if errors.Is(err, store.ErrNotFound) {
		// Faz hash de um valor falso para e-mail inexistente custar o mesmo que senha errada.
		auth.VerifyPassword(body.Password, auth.DummyPasswordHash())
		return problem(c, http.StatusUnauthorized, "UNAUTHENTICATED", "Credenciais inválidas", "")
	}
	if err != nil {
		a.logger.ErrorContext(ctx, "falha ao buscar usuário no login", "error", err)
		return problem(c, http.StatusInternalServerError, "INTERNAL", "Não foi possível iniciar a sessão", "")
	}

	// Confere a senha antes de olhar active para conta inativa também pagar o custo do Argon2.
	passwordOK := auth.VerifyPassword(body.Password, user.PasswordHash)
	if !passwordOK || !user.Active {
		return problem(c, http.StatusUnauthorized, "UNAUTHENTICATED", "Credenciais inválidas", "")
	}

	if auth.PasswordHashNeedsRehash(user.PasswordHash) {
		newHash, err := auth.HashPassword(body.Password)
		if err != nil {
			a.logger.ErrorContext(ctx, "falha ao gerar novo hash no login", "error", err)
			return problem(c, http.StatusInternalServerError, "INTERNAL", "Não foi possível iniciar a sessão", "")
		}
		if err := a.users.UpdatePasswordHash(ctx, user.ID, newHash); err != nil {
			a.logger.ErrorContext(ctx, "falha ao atualizar hash no login", "error", err)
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

	token, err := a.sessions.Create(ctx, user.ID, user.Role)
	if err != nil {
		a.logger.ErrorContext(ctx, "falha ao criar sessão", "error", err)
		return problem(c, http.StatusInternalServerError, "INTERNAL", "Não foi possível iniciar a sessão", "")
	}

	a.setSessionCookie(c, token)
	return c.NoContent(http.StatusCreated)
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
			a.clearSessionCookie(c)
			return problem(c, http.StatusUnauthorized, "UNAUTHENTICATED", "Sem sessão", "")
		}
		a.logger.ErrorContext(ctx, "falha ao resolver sessão no logout", "error", err)
		return problem(c, http.StatusInternalServerError, "INTERNAL", "Não foi possível encerrar a sessão", "")
	}

	if err := a.sessions.Revoke(ctx, token); err != nil {
		if errors.Is(err, auth.ErrInvalidSession) {
			a.clearSessionCookie(c)
			return problem(c, http.StatusUnauthorized, "UNAUTHENTICATED", "Sem sessão", "")
		}
		a.logger.ErrorContext(ctx, "falha ao revogar sessão no logout", "error", err)
		return problem(c, http.StatusInternalServerError, "INTERNAL", "Não foi possível encerrar a sessão", "")
	}

	a.clearSessionCookie(c)
	return c.NoContent(http.StatusNoContent)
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
