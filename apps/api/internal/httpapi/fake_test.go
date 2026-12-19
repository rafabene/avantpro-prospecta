package httpapi

import (
	"context"
	"sync"
	"time"

	"github.com/rafabene/avantpro-prospecta/apps/api/internal/auth"
	"github.com/rafabene/avantpro-prospecta/apps/api/internal/store"
)

// fakeBanco guarda o estado em memória: os handlers são testados sem PostgreSQL, e o
// caminho real do banco fica no teste de integração.
type fakeBanco struct {
	pingErr error

	user    store.User
	userErr error

	updatedPasswordHash string

	mu       sync.Mutex
	sessions map[string]auth.Session
}

func (f *fakeBanco) Ping(context.Context) error { return f.pingErr }

func (f *fakeBanco) UserByEmail(_ context.Context, email string) (store.User, error) {
	if f.userErr != nil {
		return store.User{}, f.userErr
	}
	if f.user.Email != email {
		return store.User{}, store.ErrNotFound
	}
	return f.user, nil
}

func (f *fakeBanco) UpdatePasswordHash(_ context.Context, userID, passwordHash string) error {
	if f.user.ID != userID {
		return store.ErrNotFound
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.updatedPasswordHash = passwordHash
	return nil
}

func (f *fakeBanco) CreateSession(_ context.Context, s auth.Session) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.sessions == nil {
		f.sessions = map[string]auth.Session{}
	}
	f.sessions[s.TokenHash] = s
	return nil
}

func (f *fakeBanco) SessionByTokenHash(_ context.Context, hash string) (auth.Session, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, ok := f.sessions[hash]
	if !ok {
		return auth.Session{}, auth.ErrSessionNotFound
	}
	return s, nil
}

func (f *fakeBanco) TouchSession(_ context.Context, id string, seenAt time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	found := false
	for hash, s := range f.sessions {
		if s.ID == id {
			s.LastSeenAt = seenAt
			f.sessions[hash] = s
			found = true
		}
	}
	if !found {
		return auth.ErrSessionNotFound
	}
	return nil
}

func (f *fakeBanco) DeleteSession(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for hash, s := range f.sessions {
		if s.ID == id {
			delete(f.sessions, hash)
		}
	}
	return nil
}

func (f *fakeBanco) DeleteUserSessions(_ context.Context, userID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for hash, s := range f.sessions {
		if s.UserID == userID {
			delete(f.sessions, hash)
		}
	}
	return nil
}

func (f *fakeBanco) RotateSession(_ context.Context, oldID string, s auth.Session) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	found := false
	for hash, current := range f.sessions {
		if current.ID == oldID {
			delete(f.sessions, hash)
			f.sessions[s.TokenHash] = s
			found = true
		}
	}
	if !found {
		return auth.ErrSessionNotFound
	}
	return nil
}

func (f *fakeBanco) totalSessions() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.sessions)
}

func (f *fakeBanco) sessionHashes() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	hashes := make([]string, 0, len(f.sessions))
	for hash := range f.sessions {
		hashes = append(hashes, hash)
	}
	return hashes
}

var _ Banco = (*fakeBanco)(nil)
