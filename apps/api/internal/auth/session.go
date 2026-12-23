// Package auth concentra hash de senha e sessão no servidor.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// Erros de sessão são grosseiros de propósito na borda HTTP: quem rejeita cookie não
// distingue "não existe" de "expirou".
var (
	ErrInvalidSession  = errors.New("invalid session")
	ErrExpiredSession  = errors.New("expired session")
	ErrSessionNotFound = errors.New("session not found")
)

// Session é o registro no servidor. O token em claro existe só no cookie do cliente.
type Session struct {
	ID                 string
	UserID             string
	Role               string
	CreatedAt          time.Time
	LastSeenAt         time.Time
	ExpiresAt          time.Time
	TokenHash          string
	CSRFHash           string
	MustChangePassword bool
}

// SessionRepository é a fronteira de persistência da sessão. Ser interface permite testar
// o serviço com relógio falso e sem PostgreSQL.
type SessionRepository interface {
	CreateSession(ctx context.Context, s Session) error
	SessionByTokenHash(ctx context.Context, tokenHash string) (Session, error)
	TouchSession(ctx context.Context, id string, seenAt time.Time) error
	DeleteSession(ctx context.Context, id string) error
	DeleteUserSessions(ctx context.Context, userID string) error
	RotateSession(ctx context.Context, oldID string, s Session) error
}

// SessionService cria, resolve, rotaciona e revoga sessões no servidor.
type SessionService struct {
	repo            SessionRepository
	now             func() time.Time
	idleTimeout     time.Duration
	absoluteTimeout time.Duration
}

// NewSessionService recebe o relógio de fora: prazo testado com relógio falso, nunca com
// sleep.
func NewSessionService(repo SessionRepository, idleTimeout, absoluteTimeout time.Duration, now func() time.Time) *SessionService {
	if now == nil {
		now = time.Now
	}
	return &SessionService{
		repo:            repo,
		now:             now,
		idleTimeout:     idleTimeout,
		absoluteTimeout: absoluteTimeout,
	}
}

// Create abre uma sessão e devolve o token em claro (que só pode ir para o cookie) e o
// token de CSRF daquela sessão (que o front lê e reenvia no cabeçalho).
func (s *SessionService) Create(ctx context.Context, userID, role string, mustChangePassword bool) (string, string, error) {
	token, err := newToken()
	if err != nil {
		return "", "", err
	}
	csrf, err := newToken()
	if err != nil {
		return "", "", err
	}
	now := s.now().UTC()
	id, err := newID()
	if err != nil {
		return "", "", err
	}

	session := Session{
		ID:                 id,
		UserID:             userID,
		Role:               role,
		CreatedAt:          now,
		LastSeenAt:         now,
		ExpiresAt:          now.Add(s.absoluteTimeout),
		TokenHash:          HashToken(token),
		CSRFHash:           HashToken(csrf),
		MustChangePassword: mustChangePassword,
	}
	if err := s.repo.CreateSession(ctx, session); err != nil {
		return "", "", err
	}
	return token, csrf, nil
}

// Resolve valida o token e renova a ociosidade sem estender o limite absoluto. O
// repositório confere `expires_at` e `active` do usuário em toda chamada.
func (s *SessionService) Resolve(ctx context.Context, token string) (Session, error) {
	session, err := s.lookup(ctx, token)
	if err != nil {
		return Session{}, err
	}

	now := s.now().UTC()
	if s.expired(session, now) {
		// Sessão expirada não é renovada: apagar obriga novo login.
		_ = s.repo.DeleteSession(ctx, session.ID)
		return Session{}, ErrExpiredSession
	}

	if err := s.repo.TouchSession(ctx, session.ID, now); err != nil {
		return Session{}, err
	}
	session.LastSeenAt = now
	return session, nil
}

// Check valida o token **sem** renovar a ociosidade: é a conferência de quem mantém uma conexão
// aberta, como o SSE. Conexão aberta não é atividade — senão a aba esquecida nunca deixaria a
// sessão expirar. O papel e o `active` vêm do usuário, então a mudança vale na hora.
func (s *SessionService) Check(ctx context.Context, token string) (Session, error) {
	session, err := s.lookup(ctx, token)
	if err != nil {
		return Session{}, err
	}
	if s.expired(session, s.now().UTC()) {
		return Session{}, ErrExpiredSession
	}
	return session, nil
}

// Rotate troca o id, o token e o CSRF da sessão mantendo criação e limite absoluto
// originais. O token antigo para de funcionar na hora, e o CSRF antigo junto.
func (s *SessionService) Rotate(ctx context.Context, token string) (string, string, error) {
	session, err := s.lookup(ctx, token)
	if err != nil {
		return "", "", err
	}

	now := s.now().UTC()
	if s.expired(session, now) {
		_ = s.repo.DeleteSession(ctx, session.ID)
		return "", "", ErrExpiredSession
	}

	rotatedToken, err := newToken()
	if err != nil {
		return "", "", err
	}
	csrf, err := newToken()
	if err != nil {
		return "", "", err
	}
	newIDValue, err := newID()
	if err != nil {
		return "", "", err
	}

	rotated := session
	rotated.ID = newIDValue
	rotated.TokenHash = HashToken(rotatedToken)
	rotated.CSRFHash = HashToken(csrf)
	rotated.LastSeenAt = now
	if err := s.repo.RotateSession(ctx, session.ID, rotated); err != nil {
		if errors.Is(err, ErrSessionNotFound) {
			return "", "", ErrInvalidSession
		}
		return "", "", err
	}
	return rotatedToken, csrf, nil
}

// Revoke encerra a sessão de um token (logout).
func (s *SessionService) Revoke(ctx context.Context, token string) error {
	session, err := s.lookup(ctx, token)
	if err != nil {
		return err
	}
	return s.repo.DeleteSession(ctx, session.ID)
}

// RevokeAllForUser encerra todas as sessões de um usuário: troca de senha, mudança de papel
// e desativação precisam chamar isto.
func (s *SessionService) RevokeAllForUser(ctx context.Context, userID string) error {
	return s.repo.DeleteUserSessions(ctx, userID)
}

func (s *SessionService) lookup(ctx context.Context, token string) (Session, error) {
	if token == "" {
		return Session{}, ErrInvalidSession
	}
	expectedHash := HashToken(token)
	session, err := s.repo.SessionByTokenHash(ctx, expectedHash)
	if err != nil {
		if errors.Is(err, ErrSessionNotFound) {
			return Session{}, ErrInvalidSession
		}
		return Session{}, err
	}
	// O repositório buscou a linha pelo hash; comparar de novo em tempo constante garante
	// que a checagem do token não dependa de igualdade de string em tempo variável.
	if subtle.ConstantTimeCompare([]byte(session.TokenHash), []byte(expectedHash)) != 1 {
		return Session{}, ErrInvalidSession
	}
	return session, nil
}

func (s *SessionService) expired(session Session, now time.Time) bool {
	return !now.Before(session.ExpiresAt) || now.Sub(session.LastSeenAt) > s.idleTimeout
}

// HashToken guarda só o SHA-256 do token: vazar a tabela não entrega cookie utilizável.
// Serve ao token de sessão e ao de CSRF — os dois só existem em claro no cliente.
func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func newToken() (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("generate session token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

func newID() (string, error) {
	id, err := uuid.NewV7()
	if err != nil {
		return "", fmt.Errorf("generate session id: %w", err)
	}
	return id.String(), nil
}

// ConstantTimeEqual compara dois segredos sem vazar tempo: o front reenvia o token de CSRF
// em claro, e a comparação não pode depender do conteúdo.
func ConstantTimeEqual(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}
