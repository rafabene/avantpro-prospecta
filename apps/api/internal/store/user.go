package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// User é a linha de app_user que o login precisa.
type User struct {
	ID           string
	Email        string
	PasswordHash string
	Role         string
	Active       bool
}

// UserByEmail devolve ErrNotFound quando o e-mail não existe. Quem chama não distingue
// isso de senha errada na resposta (ADR-018).
func (p *Postgres) UserByEmail(ctx context.Context, email string) (User, error) {
	var u User
	err := p.Pool.QueryRow(ctx, `
		select id, email, password_hash, role, active
		from app_user
		where email = $1`, email).
		Scan(&u.ID, &u.Email, &u.PasswordHash, &u.Role, &u.Active)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrNotFound
	}
	if err != nil {
		return User{}, fmt.Errorf("find user: %w", err)
	}
	return u, nil
}

// UpdatePasswordHash grava o hash depois de login ou troca de senha. A senha em claro
// nunca chega a esta camada.
func (p *Postgres) UpdatePasswordHash(ctx context.Context, userID, passwordHash string) error {
	tag, err := p.Pool.Exec(ctx, `update app_user set password_hash = $2 where id = $1`, userID, passwordHash)
	if err != nil {
		return fmt.Errorf("update password hash: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
