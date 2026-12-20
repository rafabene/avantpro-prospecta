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

	canal          store.EstadoDoCanal
	canalConhecido bool
	canalErr       error

	user    store.User
	userErr error

	byID          map[string]store.User
	createdUsers  []store.User
	createdHashes []string
	createUserErr error

	updatedPasswordHash string
	updatedMustChange   bool

	auditoria   []store.AuditEvent
	ultimoLogin time.Time

	mu       sync.Mutex
	sessions map[string]auth.Session
}

func (f *fakeBanco) Ping(context.Context) error { return f.pingErr }

func (f *fakeBanco) EstadoDoCanal(context.Context) (store.EstadoDoCanal, bool, error) {
	return f.canal, f.canalConhecido, f.canalErr
}

func (f *fakeBanco) UserByEmail(_ context.Context, email string) (store.User, error) {
	if f.userErr != nil {
		return store.User{}, f.userErr
	}
	if f.user.Email != email {
		return store.User{}, store.ErrNotFound
	}
	return f.user, nil
}

func (f *fakeBanco) UserByID(_ context.Context, id string) (store.User, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if usuario, ok := f.byID[id]; ok {
		return usuario, nil
	}
	if f.user.ID == id {
		return f.user, nil
	}
	return store.User{}, store.ErrNotFound
}

func (f *fakeBanco) RecordAudit(_ context.Context, e store.AuditEvent) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.auditoria = append(f.auditoria, e)
	return nil
}

// CreateUser imita o real: a auditoria entra junto do ato, na mesma chamada.
func (f *fakeBanco) CreateUser(_ context.Context, u store.User, passwordHash string, auditoria *store.AuditEvent) error {
	if f.createUserErr != nil {
		return f.createUserErr
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.byID == nil {
		f.byID = map[string]store.User{}
	}
	f.byID[u.ID] = u
	f.createdUsers = append(f.createdUsers, u)
	f.createdHashes = append(f.createdHashes, passwordHash)
	if auditoria != nil {
		f.auditoria = append(f.auditoria, *auditoria)
	}
	return nil
}

func (f *fakeBanco) UpdatePassword(_ context.Context, userID, passwordHash string, mustChangePassword bool, auditoria *store.AuditEvent) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	if auditoria != nil {
		f.auditoria = append(f.auditoria, *auditoria)
	}

	encontrado := false
	if f.user.ID == userID {
		f.user.PasswordHash = passwordHash
		f.user.MustChangePassword = mustChangePassword
		encontrado = true
	}
	if usuario, ok := f.byID[userID]; ok {
		usuario.PasswordHash = passwordHash
		usuario.MustChangePassword = mustChangePassword
		f.byID[userID] = usuario
		encontrado = true
	}
	if !encontrado {
		return store.ErrNotFound
	}
	f.updatedPasswordHash = passwordHash
	f.updatedMustChange = mustChangePassword
	return nil
}

func (f *fakeBanco) UpdateLastLogin(_ context.Context, userID string, quando time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ultimoLogin = quando
	if f.user.ID == userID {
		return nil
	}
	if _, ok := f.byID[userID]; ok {
		return nil
	}
	return store.ErrNotFound
}

// ChangePassword imita o real: troca, derruba as sessões do usuário e registra, no mesmo
// passo.
func (f *fakeBanco) ChangePassword(ctx context.Context, userID, passwordHash string, mustChangePassword bool, auditoria *store.AuditEvent) error {
	if err := f.UpdatePassword(ctx, userID, passwordHash, mustChangePassword, auditoria); err != nil {
		return err
	}
	return f.DeleteUserSessions(ctx, userID)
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

func (f *fakeBanco) sessionsOf(userID string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	total := 0
	for _, s := range f.sessions {
		if s.UserID == userID {
			total++
		}
	}
	return total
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
