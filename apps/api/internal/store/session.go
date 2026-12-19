package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/rafabene/avantpro-prospecta/apps/api/internal/auth"
)

// CreateSession grava só o hash do token — o token em claro não entra no banco.
func (p *Postgres) CreateSession(ctx context.Context, s auth.Session) error {
	_, err := p.Pool.Exec(ctx, `
		insert into session (id, user_id, token_hash, csrf_hash, created_at, last_seen_at, expires_at)
		values ($1, $2, $3, $4, $5, $6, $7)`,
		s.ID, s.UserID, s.TokenHash, s.CSRFHash, s.CreatedAt, s.LastSeenAt, s.ExpiresAt)
	if err != nil {
		return fmt.Errorf("create session: %w", err)
	}
	return nil
}

// SessionByTokenHash é o caminho de toda requisição autenticada. Faz join com app_user e
// exige active=true em toda chamada, então a desativação vale na hora.
func (p *Postgres) SessionByTokenHash(ctx context.Context, tokenHash string) (auth.Session, error) {
	var s auth.Session
	err := p.Pool.QueryRow(ctx, `
		select s.id, s.user_id, u.role, s.created_at, s.last_seen_at, s.expires_at, s.token_hash,
		       s.csrf_hash, u.must_change_password
		from session s
		join app_user u on u.id = s.user_id
		where s.token_hash = $1 and u.active`, tokenHash).
		Scan(&s.ID, &s.UserID, &s.Role, &s.CreatedAt, &s.LastSeenAt, &s.ExpiresAt, &s.TokenHash,
			&s.CSRFHash, &s.MustChangePassword)
	if errors.Is(err, pgx.ErrNoRows) {
		return auth.Session{}, auth.ErrSessionNotFound
	}
	if err != nil {
		return auth.Session{}, fmt.Errorf("find session: %w", err)
	}
	return s, nil
}

// TouchSession renova a ociosidade sem mexer no limite absoluto.
func (p *Postgres) TouchSession(ctx context.Context, id string, seenAt time.Time) error {
	tag, err := p.Pool.Exec(ctx, `update session set last_seen_at = $2 where id = $1`, id, seenAt)
	if err != nil {
		return fmt.Errorf("touch session: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return auth.ErrSessionNotFound
	}
	return nil
}

func (p *Postgres) DeleteSession(ctx context.Context, id string) error {
	_, err := p.Pool.Exec(ctx, `delete from session where id = $1`, id)
	if err != nil {
		return fmt.Errorf("delete session: %w", err)
	}
	return nil
}

func (p *Postgres) DeleteUserSessions(ctx context.Context, userID string) error {
	_, err := p.Pool.Exec(ctx, `delete from session where user_id = $1`, userID)
	if err != nil {
		return fmt.Errorf("delete user sessions: %w", err)
	}
	return nil
}

// RotateSession troca id e hash do token no lugar, mantendo created_at e expires_at
// originais. O token antigo deixa de casar atomicamente.
func (p *Postgres) RotateSession(ctx context.Context, oldID string, s auth.Session) error {
	tag, err := p.Pool.Exec(ctx, `
		update session
		set id = $2, token_hash = $3, csrf_hash = $4, last_seen_at = $5
		where id = $1`,
		oldID, s.ID, s.TokenHash, s.CSRFHash, s.LastSeenAt)
	if err != nil {
		return fmt.Errorf("rotate session: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return auth.ErrSessionNotFound
	}
	return nil
}

var _ auth.SessionRepository = (*Postgres)(nil)
