package auth

import (
	"context"
	"errors"
	"testing"
	"time"
)

// memoryRepo existe para testar prazo com relógio falso, sem Postgres e sem sleep.
type memoryRepo struct {
	sessions map[string]Session
	deleted  []string
}

func newMemoryRepo() *memoryRepo { return &memoryRepo{sessions: map[string]Session{}} }

func (r *memoryRepo) CreateSession(_ context.Context, s Session) error {
	r.sessions[s.TokenHash] = s
	return nil
}

func (r *memoryRepo) SessionByTokenHash(_ context.Context, hash string) (Session, error) {
	s, ok := r.sessions[hash]
	if !ok {
		return Session{}, ErrSessionNotFound
	}
	return s, nil
}

func (r *memoryRepo) TouchSession(_ context.Context, id string, seenAt time.Time) error {
	for hash, s := range r.sessions {
		if s.ID == id {
			s.LastSeenAt = seenAt
			r.sessions[hash] = s
		}
	}
	return nil
}

func (r *memoryRepo) DeleteSession(_ context.Context, id string) error {
	for hash, s := range r.sessions {
		if s.ID == id {
			delete(r.sessions, hash)
			r.deleted = append(r.deleted, id)
		}
	}
	return nil
}

func (r *memoryRepo) DeleteUserSessions(_ context.Context, userID string) error {
	for hash, s := range r.sessions {
		if s.UserID == userID {
			delete(r.sessions, hash)
		}
	}
	return nil
}

func (r *memoryRepo) RotateSession(_ context.Context, oldID string, s Session) error {
	for hash, current := range r.sessions {
		if current.ID == oldID {
			delete(r.sessions, hash)
			r.sessions[s.TokenHash] = s
			return nil
		}
	}
	return ErrSessionNotFound
}

func fakeClock(start time.Time) (*time.Time, func() time.Time) {
	now := start
	return &now, func() time.Time { return now }
}

func TestCreateAndResolveRefreshesIdle(t *testing.T) {
	repo := newMemoryRepo()
	now, clock := fakeClock(time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC))
	service := NewSessionService(repo, 30*time.Minute, 168*time.Hour, clock)

	token, _, err := service.Create(context.Background(), "usuario-1", "admin", false)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if token == "" {
		t.Fatal("token must not be empty")
	}

	session, err := service.Resolve(context.Background(), token)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if session.UserID != "usuario-1" || session.Role != "admin" {
		t.Fatalf("unexpected session: %+v", session)
	}

	// 20 min depois, ainda vale e a ociosidade é renovada.
	*now = now.Add(20 * time.Minute)
	if _, err := service.Resolve(context.Background(), token); err != nil {
		t.Fatalf("20 min should not expire: %v", err)
	}

	// Mais 20 min: 40 desde a criação, mas 20 desde o último uso.
	*now = now.Add(20 * time.Minute)
	if _, err := service.Resolve(context.Background(), token); err != nil {
		t.Fatalf("idle should have been refreshed: %v", err)
	}
}

func TestTokenIsNeverStoredInClear(t *testing.T) {
	repo := newMemoryRepo()
	service := NewSessionService(repo, 30*time.Minute, 168*time.Hour, time.Now)

	token, _, err := service.Create(context.Background(), "usuario-1", "admin", false)
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	for hash := range repo.sessions {
		if hash == token {
			t.Fatal("clear token must not be the stored key")
		}
		if hash != HashToken(token) {
			t.Fatalf("stored hash does not match token: %s", hash)
		}
	}
}

func TestIdleExpiryDeletesSession(t *testing.T) {
	repo := newMemoryRepo()
	now, clock := fakeClock(time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC))
	service := NewSessionService(repo, 30*time.Minute, 168*time.Hour, clock)

	token, _, _ := service.Create(context.Background(), "usuario-1", "admin", false)
	*now = now.Add(31 * time.Minute)

	if _, err := service.Resolve(context.Background(), token); !errors.Is(err, ErrExpiredSession) {
		t.Fatalf("expected ErrExpiredSession, got %v", err)
	}
	if len(repo.deleted) != 1 {
		t.Fatalf("expired session should be deleted, deleted=%d", len(repo.deleted))
	}
	if _, err := service.Resolve(context.Background(), token); !errors.Is(err, ErrInvalidSession) {
		t.Fatalf("deleted session should be invalid, got %v", err)
	}
}

func TestAbsoluteExpiryWinsEvenWithActivity(t *testing.T) {
	repo := newMemoryRepo()
	now, clock := fakeClock(time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC))
	service := NewSessionService(repo, 30*time.Minute, 2*time.Hour, clock)

	token, _, _ := service.Create(context.Background(), "usuario-1", "admin", false)

	// Usa a cada 29 min: a ociosidade nunca estoura, mas o limite absoluto de 2h estoura.
	for i := 0; i < 4; i++ {
		*now = now.Add(29 * time.Minute)
		if _, err := service.Resolve(context.Background(), token); err != nil {
			t.Fatalf("use %d should work: %v", i, err)
		}
	}

	// 116 min decorridos; aos 121 o limite absoluto fica no passado.
	*now = now.Add(5 * time.Minute)
	if _, err := service.Resolve(context.Background(), token); !errors.Is(err, ErrExpiredSession) {
		t.Fatalf("absolute limit should expire: %v", err)
	}
}

func TestRotateReplacesIDAndToken(t *testing.T) {
	repo := newMemoryRepo()
	now, clock := fakeClock(time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC))
	service := NewSessionService(repo, 30*time.Minute, 168*time.Hour, clock)

	oldToken, _, err := service.Create(context.Background(), "usuario-1", "atendente", false)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	before := repo.sessions[HashToken(oldToken)]

	*now = now.Add(10 * time.Minute)
	newToken, _, err := service.Rotate(context.Background(), oldToken)
	if err != nil {
		t.Fatalf("rotate: %v", err)
	}
	if newToken == oldToken {
		t.Fatal("rotation must issue a new token")
	}

	after := repo.sessions[HashToken(newToken)]
	if after.ID == before.ID {
		t.Fatal("rotation must issue a new session id")
	}
	if after.UserID != before.UserID || after.Role != before.Role {
		t.Fatalf("rotation must keep user and role: %+v", after)
	}
	if !after.CreatedAt.Equal(before.CreatedAt) || !after.ExpiresAt.Equal(before.ExpiresAt) {
		t.Fatalf("rotation must preserve creation and absolute expiry: %+v", after)
	}
	if len(repo.sessions) != 1 {
		t.Fatalf("rotation must replace the session, have %d", len(repo.sessions))
	}
	if _, err := service.Resolve(context.Background(), oldToken); !errors.Is(err, ErrInvalidSession) {
		t.Fatalf("old token must stop working: %v", err)
	}
	if _, err := service.Resolve(context.Background(), newToken); err != nil {
		t.Fatalf("new token should work: %v", err)
	}
}

func TestRotateExpiredSessionIsRejected(t *testing.T) {
	repo := newMemoryRepo()
	now, clock := fakeClock(time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC))
	service := NewSessionService(repo, 30*time.Minute, 168*time.Hour, clock)

	token, _, _ := service.Create(context.Background(), "usuario-1", "admin", false)
	*now = now.Add(31 * time.Minute)

	if _, _, err := service.Rotate(context.Background(), token); !errors.Is(err, ErrExpiredSession) {
		t.Fatalf("expected ErrExpiredSession, got %v", err)
	}
	if len(repo.sessions) != 0 {
		t.Fatal("expired rotated session should be deleted")
	}
}

func TestRevokeAndRevokeAllForUser(t *testing.T) {
	repo := newMemoryRepo()
	service := NewSessionService(repo, 30*time.Minute, 168*time.Hour, time.Now)

	first, _, _ := service.Create(context.Background(), "usuario-1", "admin", false)
	second, _, _ := service.Create(context.Background(), "usuario-1", "admin", false)
	other, _, _ := service.Create(context.Background(), "usuario-2", "atendente", false)

	if err := service.Revoke(context.Background(), first); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	if _, err := service.Resolve(context.Background(), first); !errors.Is(err, ErrInvalidSession) {
		t.Fatal("revoked token must not resolve")
	}

	if err := service.RevokeAllForUser(context.Background(), "usuario-1"); err != nil {
		t.Fatalf("revoke all: %v", err)
	}
	if _, err := service.Resolve(context.Background(), second); !errors.Is(err, ErrInvalidSession) {
		t.Fatal("revoke all should drop the second session")
	}
	if _, err := service.Resolve(context.Background(), other); err != nil {
		t.Fatalf("other user's session must remain: %v", err)
	}
}

// Check confere sem renovar: a conexão aberta não é atividade, e a sessão ociosa expira mesmo
// com o SSE conferindo a cada pulso.
func TestCheckNaoRenovaAOciosidade(t *testing.T) {
	repo := newMemoryRepo()
	now, clock := fakeClock(time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC))
	service := NewSessionService(repo, 30*time.Minute, 168*time.Hour, clock)

	token, _, err := service.Create(context.Background(), "usuario-1", "atendente", false)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	*now = now.Add(20 * time.Minute)
	session, err := service.Check(context.Background(), token)
	if err != nil || session.Role != "atendente" {
		t.Fatalf("20 min ainda vale: %+v %v", session, err)
	}

	*now = now.Add(20 * time.Minute)
	if _, err := service.Check(context.Background(), token); !errors.Is(err, ErrExpiredSession) {
		t.Fatalf("40 min sem atividade expira, mesmo conferida aos 20: %v", err)
	}
	if _, err := service.Check(context.Background(), "outro"); !errors.Is(err, ErrInvalidSession) {
		t.Fatalf("token desconhecido: %v", err)
	}
}
