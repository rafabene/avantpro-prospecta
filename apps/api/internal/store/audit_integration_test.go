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
	"github.com/rafabene/avantpro-prospecta/apps/api/internal/whatsapp"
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

// A troca de senha é uma unidade: senha, revogação das sessões e prova. Provando isso com
// auditoria inválida, nenhuma das três pode ter acontecido.
func TestTrocaDeSenhaEAuditoriaSaoAtomicas(t *testing.T) {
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

	antiga := "senha-antiga-123456"
	hashAntigo, err := auth.HashPassword(antiga)
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	id, _ := uuid.NewV7()
	if _, err := db.Pool.Exec(ctx, `
		insert into app_user (id, email, password_hash, role, active)
		values ($1, $2, $3, 'admin', true)`, id.String(), "dona@escola.test", hashAntigo); err != nil {
		t.Fatalf("insert user: %v", err)
	}

	// Uma sessão viva: ela é o que a troca precisa derrubar.
	if err := db.CreateSession(ctx, auth.Session{
		ID: uuid.Must(uuid.NewV7()).String(), UserID: id.String(),
		Role: "admin", TokenHash: "hash-de-teste", CSRFHash: "csrf-de-teste",
		CreatedAt: time.Now(), LastSeenAt: time.Now(), ExpiresAt: time.Now().Add(time.Hour),
	}); err != nil {
		t.Fatalf("create session: %v", err)
	}

	hashNovo, _ := auth.HashPassword("senha-nova-123456")
	atorInexistente, _ := uuid.NewV7()
	evento := AuditEvent{
		AtorID: atorInexistente.String(), Acao: ActionPasswordChanged, Alvo: id.String(),
	}
	if err := db.ChangePassword(ctx, id.String(), hashNovo, false, &evento); err == nil {
		t.Fatal("auditoria inválida deveria falhar")
	}

	// A senha não mudou...
	depois, err := db.UserByID(ctx, id.String())
	if err != nil {
		t.Fatalf("reload user: %v", err)
	}
	if !auth.VerifyPassword(antiga, depois.PasswordHash) {
		t.Fatal("a senha não deveria ter mudado")
	}
	// ...e a sessão continua viva: era exatamente o defeito de a revogação ficar fora.
	var sessoes int
	if err := db.Pool.QueryRow(ctx, `select count(*) from session where user_id = $1`, id.String()).Scan(&sessoes); err != nil {
		t.Fatalf("contar sessões: %v", err)
	}
	if sessoes != 1 {
		t.Fatalf("a sessão deveria continuar, restam %d", sessoes)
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

// O último login é dado do usuário, não da sessão: a linha da sessão morre no logout, e
// "quando esta pessoa entrou pela última vez" precisa sobreviver a isso.
func TestUltimoLoginEhGravado(t *testing.T) {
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
	id, _ := uuid.NewV7()
	if _, err := db.Pool.Exec(ctx, `
		insert into app_user (id, email, password_hash, role, active)
		values ($1, $2, $3, 'admin', true)`, id.String(), "dona@escola.test", hash); err != nil {
		t.Fatalf("insert user: %v", err)
	}

	var antes *time.Time
	if err := db.Pool.QueryRow(ctx, `select last_login_at from app_user where id = $1`, id.String()).Scan(&antes); err != nil {
		t.Fatalf("ler antes: %v", err)
	}
	if antes != nil {
		t.Fatalf("usuário novo não tem último login, veio %v", antes)
	}

	agora := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	if err := db.UpdateLastLogin(ctx, id.String(), agora); err != nil {
		t.Fatalf("marcar último login: %v", err)
	}

	var depois time.Time
	if err := db.Pool.QueryRow(ctx, `select last_login_at from app_user where id = $1`, id.String()).Scan(&depois); err != nil {
		t.Fatalf("ler depois: %v", err)
	}
	if !depois.UTC().Equal(agora) {
		t.Fatalf("último login deveria ser %v, veio %v", agora, depois.UTC())
	}
}

// A leitura da trilha resolve o wamid da mensagem para a conversa, e é o que a tela usa para
// linkar a linha: o alvo continua sendo o wamid, e a conversa é o campo novo (conveniência de
// navegação). Vale para edição, reação e exclusão — esta também, porque a linha da mensagem não é
// apagada (ADR-016). O que não é mensagem, e a mensagem que não é nossa, ficam sem conversa.
func TestListAuditResolveAConversaDaMensagem(t *testing.T) {
	db, ctx := bancoMigrado(t)
	conversa := mensagemDe(t, ctx, db, "wamid.alvo", "+5511999999999", instanteDoTeste)

	alterarMensagem(t, ctx, db, whatsapp.AlteracaoDeMensagem{
		Alvo: "wamid.alvo", Tipo: whatsapp.MensagemEditada, TipoDoConteudo: "text",
		Texto: "sexta as 19h?", Quando: instanteDoTeste,
	})
	alterarMensagem(t, ctx, db, whatsapp.AlteracaoDeMensagem{
		Alvo: "wamid.alvo", Tipo: whatsapp.MensagemReagida, Emoji: "\U0001F44D", Quando: instanteDoTeste,
	})
	alterarMensagem(t, ctx, db, whatsapp.AlteracaoDeMensagem{
		Alvo: "wamid.alvo", Tipo: whatsapp.MensagemExcluida, Quando: instanteDoTeste,
	})

	// Uma linha que não é de mensagem, e uma de mensagem cuja mensagem não é nossa.
	if err := db.RecordAudit(ctx, AuditEvent{Acao: ActionForbidden, Alvo: "/api/v1/users"}); err != nil {
		t.Fatalf("registrar a negativa: %v", err)
	}
	if err := db.RecordAudit(ctx, AuditEvent{Acao: ActionMessageEdited, Alvo: "wamid.desconhecida"}); err != nil {
		t.Fatalf("registrar mensagem desconhecida: %v", err)
	}

	eventos, _, _, err := db.ListAudit(ctx, AuditFiltro{Limit: 100})
	if err != nil {
		t.Fatalf("listar a trilha: %v", err)
	}
	porAcaoEAlvo := make(map[string]*string, len(eventos))
	for _, e := range eventos {
		porAcaoEAlvo[e.Acao+"|"+e.Alvo] = e.ConversaID
	}

	// As três ações de mensagem sobre a mensagem que temos vêm com a conversa resolvida.
	for _, acao := range []string{ActionMessageEdited, ActionMessageRevoked, ActionMessageReacted} {
		chave := acao + "|wamid.alvo"
		resolvida, ok := porAcaoEAlvo[chave]
		if !ok {
			t.Fatalf("a trilha não tem %s", chave)
		}
		if resolvida == nil || *resolvida != conversa {
			t.Fatalf("%s deveria resolver a conversa %s, veio %v", acao, conversa, resolvida)
		}
	}

	// O que não é mensagem não tem conversa — e mensagem que não é nossa também não.
	if c := porAcaoEAlvo[ActionForbidden+"|/api/v1/users"]; c != nil {
		t.Fatalf("a negativa não é de mensagem, e não deveria ter conversa: %v", *c)
	}
	if c := porAcaoEAlvo[ActionMessageEdited+"|wamid.desconhecida"]; c != nil {
		t.Fatalf("mensagem que não é nossa não resolve conversa: %v", *c)
	}
}
