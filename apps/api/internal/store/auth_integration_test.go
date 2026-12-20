//go:build integration

package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/rafabene/avantpro-prospecta/apps/api/internal/auth"
)

func TestAuthRepositoryAgainstPostgres(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	dsn := startPostgres(t)
	if err := Aplicar(ctx, dsn, Migracoes(), "up"); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}

	db, err := Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect pool: %v", err)
	}
	defer db.Close()

	if err := db.Ping(ctx); err != nil {
		t.Fatalf("ping: %v", err)
	}

	userID := uuid.Must(uuid.NewV7()).String()
	passwordHash, err := auth.HashPassword("senha-correta-123")
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}
	_, err = db.Pool.Exec(ctx, `
		insert into app_user (id, email, password_hash, role, active)
		values ($1, $2, $3, $4, true)`,
		userID, "dona@escola.test", passwordHash, "admin")
	if err != nil {
		t.Fatalf("insert user: %v", err)
	}

	user, err := db.UserByEmail(ctx, "dona@escola.test")
	if err != nil {
		t.Fatalf("find user: %v", err)
	}
	if user.ID != userID || user.Role != "admin" || !user.Active {
		t.Fatalf("unexpected user: %+v", user)
	}
	if _, err := db.UserByEmail(ctx, "ninguem@escola.test"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing user should be ErrNotFound, got %v", err)
	}

	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	service := auth.NewSessionService(db, 30*time.Minute, 168*time.Hour, func() time.Time { return now })

	token, _, err := service.Create(ctx, userID, user.Role, false)
	if err != nil {
		t.Fatalf("create session: %v", err)
	}

	// O token em claro não pode aparecer na tabela session.
	var storedHash string
	if err := db.Pool.QueryRow(ctx, `select token_hash from session where user_id = $1`, userID).Scan(&storedHash); err != nil {
		t.Fatalf("read stored hash: %v", err)
	}
	if storedHash == token || len(storedHash) != 43 {
		t.Fatalf("session table should contain only the SHA-256 token hash, got %q", storedHash)
	}

	session, err := service.Resolve(ctx, token)
	if err != nil {
		t.Fatalf("resolve session: %v", err)
	}
	if session.UserID != userID || session.Role != "admin" {
		t.Fatalf("unexpected session: %+v", session)
	}

	// A rotação troca id e token no lugar, e o token antigo deixa de casar.
	now = now.Add(10 * time.Minute)
	rotatedToken, _, err := service.Rotate(ctx, token)
	if err != nil {
		t.Fatalf("rotate session: %v", err)
	}
	if rotatedToken == token {
		t.Fatal("rotation should issue a new token")
	}
	if _, err := service.Resolve(ctx, token); !errors.Is(err, auth.ErrInvalidSession) {
		t.Fatalf("old token should be invalid after rotation, got %v", err)
	}
	var sessionCount int
	if err := db.Pool.QueryRow(ctx, `select count(*) from session where user_id = $1`, userID).Scan(&sessionCount); err != nil {
		t.Fatalf("count sessions: %v", err)
	}
	if sessionCount != 1 {
		t.Fatalf("rotation should leave one session, got %d", sessionCount)
	}

	// A desativação invalida a sessão válida já na próxima requisição.
	if _, err := db.Pool.Exec(ctx, `update app_user set active = false where id = $1`, userID); err != nil {
		t.Fatalf("deactivate user: %v", err)
	}
	if _, err := service.Resolve(ctx, rotatedToken); !errors.Is(err, auth.ErrInvalidSession) {
		t.Fatalf("inactive user's session should be rejected, got %v", err)
	}
	if _, err := db.Pool.Exec(ctx, `update app_user set active = true where id = $1`, userID); err != nil {
		t.Fatalf("reactivate user: %v", err)
	}

	// Revogar todas derruba todas as sessões desse usuário e só desse usuário.
	otherID := uuid.Must(uuid.NewV7()).String()
	if _, err := db.Pool.Exec(ctx, `
		insert into app_user (id, email, password_hash, role, active)
		values ($1, $2, $3, $4, true)`,
		otherID, "outra@escola.test", passwordHash, "atendente"); err != nil {
		t.Fatalf("insert other user: %v", err)
	}
	first, _, _ := service.Create(ctx, userID, "admin", false)
	second, _, _ := service.Create(ctx, userID, "admin", false)
	other, _, _ := service.Create(ctx, otherID, "atendente", false)

	if err := service.RevokeAllForUser(ctx, userID); err != nil {
		t.Fatalf("revoke all: %v", err)
	}
	for _, revoked := range []string{first, second} {
		if _, err := service.Resolve(ctx, revoked); !errors.Is(err, auth.ErrInvalidSession) {
			t.Fatalf("revoked token should be invalid, got %v", err)
		}
	}
	if _, err := service.Resolve(ctx, other); err != nil {
		t.Fatalf("other user's session should survive: %v", err)
	}

	newHash, err := auth.HashPassword("nova-senha-123456")
	if err != nil {
		t.Fatalf("hash new password: %v", err)
	}
	if err := db.UpdatePassword(ctx, userID, newHash, false, nil); err != nil {
		t.Fatalf("update password hash: %v", err)
	}
	updated, err := db.UserByEmail(ctx, "dona@escola.test")
	if err != nil {
		t.Fatalf("reload user: %v", err)
	}
	if !auth.VerifyPassword("nova-senha-123456", updated.PasswordHash) {
		t.Fatal("updated password hash should verify")
	}
}

func TestUserPasswordFlowAgainstPostgres(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	dsn := startPostgres(t)
	if err := Aplicar(ctx, dsn, Migracoes(), "up"); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	db, err := Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect pool: %v", err)
	}
	defer db.Close()

	senha, err := auth.NewTemporaryPassword()
	if err != nil {
		t.Fatalf("temporary password: %v", err)
	}
	hash, err := auth.HashPassword(senha)
	if err != nil {
		t.Fatalf("hash temporary password: %v", err)
	}

	id, err := uuid.NewV7()
	if err != nil {
		t.Fatalf("new id: %v", err)
	}
	novo := User{ID: id.String(), Email: "nova@escola.test", Role: "atendente", MustChangePassword: true}
	if err := db.CreateUser(ctx, novo, hash, nil); err != nil {
		t.Fatalf("create user: %v", err)
	}

	// E-mail repetido é unicidade do banco, não checagem de código.
	repetido, _ := uuid.NewV7()
	if err := db.CreateUser(ctx, User{ID: repetido.String(), Email: "nova@escola.test", Role: "admin", MustChangePassword: true}, hash, nil); !errors.Is(err, ErrEmailInUse) {
		t.Fatalf("email repetido deveria ser ErrEmailInUse, veio %v", err)
	}

	porID, err := db.UserByID(ctx, id.String())
	if err != nil {
		t.Fatalf("find user by id: %v", err)
	}
	if !porID.MustChangePassword || porID.Role != "atendente" {
		t.Fatalf("usuario criado deveria marcar troca obrigatoria: %+v", porID)
	}
	if !auth.VerifyPassword(senha, porID.PasswordHash) {
		t.Fatal("o hash guardado deveria conferir com a senha temporaria")
	}

	// A sessao carrega a marca de troca obrigatoria, que o middleware usa para bloquear.
	servico := auth.NewSessionService(db, 30*time.Minute, 168*time.Hour, time.Now)
	token, _, err := servico.Create(ctx, id.String(), "atendente", true)
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	sessao, err := servico.Resolve(ctx, token)
	if err != nil {
		t.Fatalf("resolve session: %v", err)
	}
	if !sessao.MustChangePassword {
		t.Fatal("a sessao deveria carregar a troca obrigatoria")
	}

	// A troca de senha limpa a marca e grava o novo hash.
	novaSenha := "senha-nova-123456"
	novoHash, err := auth.HashPassword(novaSenha)
	if err != nil {
		t.Fatalf("hash new password: %v", err)
	}
	if err := db.UpdatePassword(ctx, id.String(), novoHash, false, nil); err != nil {
		t.Fatalf("update password: %v", err)
	}
	apos, err := db.UserByID(ctx, id.String())
	if err != nil {
		t.Fatalf("reload user: %v", err)
	}
	if apos.MustChangePassword {
		t.Fatal("a troca deveria limpar a marca de troca obrigatoria")
	}
	if !auth.VerifyPassword(novaSenha, apos.PasswordHash) {
		t.Fatal("o novo hash deveria conferir com a senha nova")
	}

	// Da marca limpa em diante, a sessao nova nao marca troca obrigatoria.
	limpa, _, err := servico.Create(ctx, id.String(), "atendente", false)
	if err != nil {
		t.Fatalf("create second session: %v", err)
	}
	sessaoLimpa, err := servico.Resolve(ctx, limpa)
	if err != nil {
		t.Fatalf("resolve second session: %v", err)
	}
	if sessaoLimpa.MustChangePassword {
		t.Fatal("apos a troca a sessao nao deve marcar troca obrigatoria")
	}
}
