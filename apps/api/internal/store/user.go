package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// ErrEmailInUse indica e-mail já cadastrado; a unicidade é do banco, não do código.
var ErrEmailInUse = errors.New("email already in use")

// User é a linha de app_user que o login precisa.
type User struct {
	ID                 string
	Email              string
	PasswordHash       string
	Role               string
	Active             bool
	MustChangePassword bool
}

// UserByEmail devolve ErrNotFound quando o e-mail não existe. Quem chama não distingue
// isso de senha errada na resposta (ADR-018).
func (p *Postgres) UserByEmail(ctx context.Context, email string) (User, error) {
	var u User
	err := p.Pool.QueryRow(ctx, `
		select id, email, password_hash, role, active, must_change_password
		from app_user
		where email = $1`, email).
		Scan(&u.ID, &u.Email, &u.PasswordHash, &u.Role, &u.Active, &u.MustChangePassword)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrNotFound
	}
	if err != nil {
		return User{}, fmt.Errorf("find user: %w", err)
	}
	return u, nil
}

// UserByID é o caminho das ações sobre um usuário já identificado (reset, troca de senha).
func (p *Postgres) UserByID(ctx context.Context, id string) (User, error) {
	var u User
	err := p.Pool.QueryRow(ctx, `
		select id, email, password_hash, role, active, must_change_password
		from app_user
		where id = $1`, id).
		Scan(&u.ID, &u.Email, &u.PasswordHash, &u.Role, &u.Active, &u.MustChangePassword)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrNotFound
	}
	if err != nil {
		return User{}, fmt.Errorf("find user by id: %w", err)
	}
	return u, nil
}

// UpdateLastLogin marca o acesso. Fica fora da transação da sessão de propósito: o login já
// aconteceu, e falhar aqui não pode desfazer uma sessão válida.
func (p *Postgres) UpdateLastLogin(ctx context.Context, userID string, quando time.Time) error {
	tag, err := p.Pool.Exec(ctx, `update app_user set last_login_at = $2 where id = $1`, userID, quando)
	if err != nil {
		return fmt.Errorf("update last login: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ChangePassword troca a senha, revoga **todas** as sessões do usuário e registra a
// auditoria numa transação só. Senha trocada com sessão viva é a troca que não aconteceu, e
// ato sem prova não existe: falha em qualquer passo desfaz os outros.
func (p *Postgres) ChangePassword(ctx context.Context, userID, passwordHash string, mustChangePassword bool, auditoria *AuditEvent) error {
	tx, err := p.Pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	tag, err := tx.Exec(ctx, `
		update app_user
		set password_hash = $2, must_change_password = $3
		where id = $1`,
		userID, passwordHash, mustChangePassword)
	if err != nil {
		return fmt.Errorf("change password: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}

	if _, err := tx.Exec(ctx, `delete from session where user_id = $1`, userID); err != nil {
		return fmt.Errorf("revoke sessions: %w", err)
	}

	if auditoria != nil {
		if err := registrarAuditoria(ctx, tx, *auditoria); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// CreateUser insere o usuário já com senha temporária e troca obrigatória, e grava a
// auditoria **na mesma transação**: ato sem prova não existe, então auditoria que falha
// desfaz o cadastro. E-mail repetido vem do banco como ErrEmailInUse, para o handler
// responder EMAIL_EM_USO.
func (p *Postgres) CreateUser(ctx context.Context, u User, passwordHash string, auditoria *AuditEvent) error {
	tx, err := p.Pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	_, err = tx.Exec(ctx, `
		insert into app_user (id, email, password_hash, role, active, must_change_password)
		values ($1, $2, $3, $4, true, $5)`,
		u.ID, u.Email, passwordHash, u.Role, u.MustChangePassword)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "uniq_app_user_email" {
		return ErrEmailInUse
	}
	if err != nil {
		return fmt.Errorf("create user: %w", err)
	}

	if auditoria != nil {
		if err := registrarAuditoria(ctx, tx, *auditoria); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// UpdatePassword grava só o hash e a marca de troca obrigatória — é o rehash no login, que
// não muda a senha e por isso não revoga sessão nenhuma.
func (p *Postgres) UpdatePassword(ctx context.Context, userID, passwordHash string, mustChangePassword bool, auditoria *AuditEvent) error {
	tx, err := p.Pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	tag, err := tx.Exec(ctx, `
		update app_user
		set password_hash = $2, must_change_password = $3
		where id = $1`,
		userID, passwordHash, mustChangePassword)
	if err != nil {
		return fmt.Errorf("update password: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}

	if auditoria != nil {
		if err := registrarAuditoria(ctx, tx, *auditoria); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}
