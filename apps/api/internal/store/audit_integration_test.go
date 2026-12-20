//go:build integration

package store

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/rafabene/avantpro-prospecta/apps/api/internal/auth"
)

func TestAuditoriaEhAppendOnlyNoBanco(t *testing.T) {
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

	if err := db.RecordAudit(ctx, AuditEvent{Acao: ActionForbidden, Alvo: "/api/v1/users", Motivo: "teste"}); err != nil {
		t.Fatalf("registrar auditoria: %v", err)
	}

	// UPDATE e DELETE falham: é o que o critério da #26 pede — falhar, não ignorar.
	if _, err := db.Pool.Exec(ctx, `update audit_log set reason = 'outro'`); err == nil || !strings.Contains(err.Error(), "append-only") {
		t.Fatalf("UPDATE deveria falhar por append-only, veio %v", err)
	}
	if _, err := db.Pool.Exec(ctx, `delete from audit_log`); err == nil || !strings.Contains(err.Error(), "append-only") {
		t.Fatalf("DELETE deveria falhar por append-only, veio %v", err)
	}

	var total int
	if err := db.Pool.QueryRow(ctx, `select count(*) from audit_log`).Scan(&total); err != nil {
		t.Fatalf("contar: %v", err)
	}
	if total != 1 {
		t.Fatalf("a linha deveria continuar lá, veio %d", total)
	}
}

// A ADR-019 fixa retenção de 5 anos: sem porta, o gatilho condenaria a auditoria a crescer
// para sempre. A porta é explícita, na transação de quem aplica a retenção.
func TestAuditoriaAbreParaRetencaoComFlag(t *testing.T) {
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

	if err := db.RecordAudit(ctx, AuditEvent{Acao: ActionForbidden, Alvo: "/x"}); err != nil {
		t.Fatalf("registrar auditoria: %v", err)
	}

	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `set local app.audit_purge = 'on'`); err != nil {
		t.Fatalf("ligar a flag: %v", err)
	}
	if _, err := tx.Exec(ctx, `delete from audit_log where created_at < now() + interval '1 day'`); err != nil {
		t.Fatalf("com a flag ligada a retenção precisa passar, veio %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit: %v", err)
	}

	var total int
	if err := db.Pool.QueryRow(ctx, `select count(*) from audit_log`).Scan(&total); err != nil {
		t.Fatalf("contar: %v", err)
	}
	if total != 0 {
		t.Fatalf("a retenção deveria ter apagado, restam %d", total)
	}
}

// O ato e a prova são uma unidade: se a auditoria não pode ser gravada, o cadastro não
// acontece. Prova: ator inexistente viola a FK e derruba a transação inteira.
func TestAcaoPrivilegiadaEAuditoriaSaoAtomicas(t *testing.T) {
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
		t.Fatalf("hash: %v", err)
	}

	id, _ := uuid.NewV7()
	atorInexistente, _ := uuid.NewV7()

	evento := AuditEvent{
		AtorID: atorInexistente.String(),
		Acao:   ActionUserCreated,
		Alvo:   id.String(),
		Motivo: "professora nova",
	}
	novo := User{ID: id.String(), Email: "nova@escola.test", Role: "atendente", MustChangePassword: true}
	if err := db.CreateUser(ctx, novo, hash, &evento); err == nil {
		t.Fatal("auditoria com ator inexistente deveria falhar")
	}

	if _, err := db.UserByID(ctx, id.String()); !errors.Is(err, ErrNotFound) {
		t.Fatalf("sem prova não pode haver ato: o usuário não deveria existir, veio %v", err)
	}
	var eventos int
	if err := db.Pool.QueryRow(ctx, `select count(*) from audit_log`).Scan(&eventos); err != nil {
		t.Fatalf("contar: %v", err)
	}
	if eventos != 0 {
		t.Fatalf("a transação inteira deveria ter voltado, restam %d eventos", eventos)
	}
}

// Caminho feliz: com ator válido, ato e prova entram juntos.
func TestCadastroComAuditoriaGravaOsDois(t *testing.T) {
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

	senha, _ := auth.NewTemporaryPassword()
	hash, _ := auth.HashPassword(senha)

	adminID, _ := uuid.NewV7()
	if _, err := db.Pool.Exec(ctx, `
		insert into app_user (id, email, password_hash, role, active)
		values ($1, $2, $3, 'admin', true)`, adminID.String(), "dona@escola.test", hash); err != nil {
		t.Fatalf("insert admin: %v", err)
	}

	id, _ := uuid.NewV7()
	evento := AuditEvent{
		AtorID: adminID.String(), Acao: ActionUserCreated,
		Alvo: id.String(), Motivo: "professora nova", RequestID: "req-1",
	}
	novo := User{ID: id.String(), Email: "nova@escola.test", Role: "atendente", MustChangePassword: true}
	if err := db.CreateUser(ctx, novo, hash, &evento); err != nil {
		t.Fatalf("create user: %v", err)
	}

	var acao, motivo, requestID, alvo string
	var ator uuid.UUID
	if err := db.Pool.QueryRow(ctx, `
		select actor_id, action, target, reason, request_id from audit_log`).
		Scan(&ator, &acao, &alvo, &motivo, &requestID); err != nil {
		t.Fatalf("ler auditoria: %v", err)
	}
	if acao != ActionUserCreated || alvo != id.String() || motivo != "professora nova" || requestID != "req-1" {
		t.Fatalf("evento inesperado: %s %s %s %s", acao, alvo, motivo, requestID)
	}
	if ator.String() != adminID.String() {
		t.Fatalf("ator deveria ser o admin, veio %s", ator)
	}
}
