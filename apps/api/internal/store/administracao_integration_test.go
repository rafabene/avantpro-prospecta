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

// bancoDeAdministracao sobe o Postgres descartável, aplica as migrações e devolve o pool.
func bancoDeAdministracao(t *testing.T) *Postgres {
	t.Helper()
	ctx := context.Background()

	dsn := startPostgres(t)
	if err := Aplicar(ctx, dsn, Migracoes(), "up"); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	db, err := Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect pool: %v", err)
	}
	t.Cleanup(db.Close)
	return db
}

func inserirUsuario(t *testing.T, db *Postgres, email, role string, ativo bool) string {
	t.Helper()
	id := uuid.Must(uuid.NewV7()).String()
	if _, err := db.Pool.Exec(context.Background(), `
		insert into app_user (id, email, password_hash, role, active)
		values ($1, $2, $3, $4, $5)`, id, email, "hash-de-teste", role, ativo); err != nil {
		t.Fatalf("inserir usuário %s: %v", email, err)
	}
	return id
}

func TestListUsersFiltraPorPapelESituacaoNoBanco(t *testing.T) {
	db := bancoDeAdministracao(t)
	ctx := context.Background()

	inserirUsuario(t, db, "admin@escola.test", "admin", true)
	inserirUsuario(t, db, "ana@escola.test", "atendente", true)
	inserirUsuario(t, db, "bia@escola.test", "professora", false)

	todos, total, _, err := db.ListUsers(ctx, UserFiltro{Limit: 10})
	if err != nil {
		t.Fatalf("listar todos: %v", err)
	}
	if total != 3 || len(todos) != 3 {
		t.Fatalf("esperava 3, veio total=%d data=%d", total, len(todos))
	}
	// A ordem é o e-mail, e a lista sai sem hash de senha legível para a tela.
	if todos[0].Email != "admin@escola.test" || todos[2].Email != "bia@escola.test" {
		t.Fatalf("ordem inesperada: %+v", todos)
	}

	ativos := true
	soAtivos, totalAtivos, _, err := db.ListUsers(ctx, UserFiltro{Ativo: &ativos, Role: "admin", Limit: 10})
	if err != nil {
		t.Fatalf("filtrar: %v", err)
	}
	if totalAtivos != 1 || len(soAtivos) != 1 || soAtivos[0].Email != "admin@escola.test" {
		t.Fatalf("filtro admin+ativo deveria trazer 1, veio total=%d data=%+v", totalAtivos, soAtivos)
	}
}

func TestUpdateUserDesativaRevogaSessoesEAuditaNoBanco(t *testing.T) {
	db := bancoDeAdministracao(t)
	ctx := context.Background()

	admin := inserirUsuario(t, db, "admin@escola.test", "admin", true)
	alvo := inserirUsuario(t, db, "ana@escola.test", "atendente", true)

	// O alvo tem sessão aberta; ela precisa cair na desativação.
	service := auth.NewSessionService(db, 30*time.Minute, 168*time.Hour, nil)
	if _, _, err := service.Create(ctx, alvo, "atendente", false); err != nil {
		t.Fatalf("criar sessão do alvo: %v", err)
	}

	desativar := false
	atualizado, err := db.UpdateUser(ctx, alvo, AlteracaoDeUsuario{Active: &desativar},
		AuditEvent{AtorID: admin, RequestID: "req-1"})
	if err != nil {
		t.Fatalf("desativar: %v", err)
	}
	if atualizado.Active {
		t.Fatalf("o usuário deveria ficar inativo: %+v", atualizado)
	}

	var sessoes int
	if err := db.Pool.QueryRow(ctx, `select count(*) from session where user_id = $1`, alvo).Scan(&sessoes); err != nil {
		t.Fatalf("contar sessões: %v", err)
	}
	if sessoes != 0 {
		t.Fatalf("as sessões do usuário desativado deveriam cair, restam %d", sessoes)
	}

	var acao, ator string
	if err := db.Pool.QueryRow(ctx, `
		select action, actor_id from audit_log
		where target = $1 and action = $2`, alvo, ActionUserDeactivated).Scan(&acao, &ator); err != nil {
		t.Fatalf("a desativação precisa de auditoria: %v", err)
	}
	if ator != admin {
		t.Fatalf("o ator deveria ser o admin, veio %s", ator)
	}
}

func TestUpdateUserRecusaRemoverOUltimoAdminNoBanco(t *testing.T) {
	db := bancoDeAdministracao(t)
	ctx := context.Background()

	admin := inserirUsuario(t, db, "admin@escola.test", "admin", true)

	novoPapel := "atendente"
	if _, err := db.UpdateUser(ctx, admin, AlteracaoDeUsuario{Role: &novoPapel}, AuditEvent{AtorID: admin}); !errors.Is(err, ErrUltimoAdmin) {
		t.Fatalf("rebaixar o último admin deveria dar ErrUltimoAdmin, veio %v", err)
	}

	// Com um segundo admin ativo, o rebaixamento passa.
	inserirUsuario(t, db, "outro@escola.test", "admin", true)
	if _, err := db.UpdateUser(ctx, admin, AlteracaoDeUsuario{Role: &novoPapel}, AuditEvent{AtorID: admin}); err != nil {
		t.Fatalf("com dois admins o rebaixamento deveria passar: %v", err)
	}

	// O detalhe diz o que mudou, não só que mudou: `Papel alterado` sem o de→para deixaria a
	// linha sem a informação que o leitor procura.
	var detalhe string
	if err := db.Pool.QueryRow(ctx, `
		select reason from audit_log where target = $1 and action = $2`,
		admin, ActionUserRoleChanged).Scan(&detalhe); err != nil {
		t.Fatalf("a troca de papel precisa de auditoria: %v", err)
	}
	if detalhe != "admin → atendente" {
		t.Fatalf("o detalhe deveria ser `admin → atendente`, veio %q", detalhe)
	}

	// Promover quem não era admin nunca dispara a regra.
	if _, err := db.UpdateUser(ctx, admin, AlteracaoDeUsuario{Role: ptrDe("admin")}, AuditEvent{AtorID: admin}); err != nil {
		t.Fatalf("promover deveria passar: %v", err)
	}
}

func TestListAuditFiltraPorAtorEAcaoNoBanco(t *testing.T) {
	db := bancoDeAdministracao(t)
	ctx := context.Background()

	admin := inserirUsuario(t, db, "admin@escola.test", "admin", true)

	// Um evento com ator e outro sem (falha de login), para o join devolver nulo.
	if err := db.RecordAudit(ctx, AuditEvent{AtorID: admin, Acao: ActionUserCreated, Alvo: "novo-1"}); err != nil {
		t.Fatalf("registrar evento com ator: %v", err)
	}
	if err := db.RecordAudit(ctx, AuditEvent{Acao: ActionLoginFailed, Alvo: "alguem@escola.test"}); err != nil {
		t.Fatalf("registrar evento sem ator: %v", err)
	}

	doAtor, total, _, err := db.ListAudit(ctx, AuditFiltro{AtorID: admin, Limit: 10})
	if err != nil {
		t.Fatalf("filtrar por ator: %v", err)
	}
	if total != 1 || len(doAtor) != 1 || doAtor[0].AtorEmail == nil || *doAtor[0].AtorEmail != "admin@escola.test" {
		t.Fatalf("filtro por ator inesperado: total=%d %+v", total, doAtor)
	}

	semAtor, totalSemAtor, _, err := db.ListAudit(ctx, AuditFiltro{Acao: ActionLoginFailed, Limit: 10})
	if err != nil {
		t.Fatalf("filtrar por ação: %v", err)
	}
	if totalSemAtor != 1 || len(semAtor) != 1 {
		t.Fatalf("filtro por ação inesperado: total=%d %+v", totalSemAtor, semAtor)
	}
	if semAtor[0].AtorID != nil || semAtor[0].AtorEmail != nil {
		t.Fatalf("falha de login não tem ator: %+v", semAtor[0])
	}
	if semAtor[0].Alvo != "alguem@escola.test" {
		t.Fatalf("o alvo deveria ser o endereço alegado: %+v", semAtor[0])
	}

	// O alvo que é usuário vem resolvido para o e-mail; o que é endereço alegado, não.
	if err := db.RecordAudit(ctx, AuditEvent{AtorID: admin, Acao: ActionUserDeactivated, Alvo: admin}); err != nil {
		t.Fatalf("registrar evento com alvo de usuário: %v", err)
	}
	desativacoes, _, _, err := db.ListAudit(ctx, AuditFiltro{Acao: ActionUserDeactivated, Limit: 10})
	if err != nil {
		t.Fatalf("filtrar desativação: %v", err)
	}
	if len(desativacoes) != 1 || desativacoes[0].AlvoEmail == nil || *desativacoes[0].AlvoEmail != "admin@escola.test" {
		t.Fatalf("o alvo deveria vir resolvido: %+v", desativacoes)
	}
	if doAtor[0].AlvoEmail != nil {
		t.Fatalf("alvo que não é usuário não tem e-mail: %+v", doAtor[0])
	}
}

func ptrDe[T any](v T) *T { return &v }

// A lista de usuários pagina por **chave**: usuário criado no meio da paginação não pula nem
// repete linha. O teste insere um no vão — depois do cursor e antes da linha que o deslocamento
// empurraria — e percorre as páginas provando que todas aparecem uma vez só, na ordem do e-mail.
func TestListUsersPaginaPorChaveNaoPulaNemRepeteNoBanco(t *testing.T) {
	db := bancoDeAdministracao(t)
	ctx := context.Background()

	for _, email := range []string{"ana@escola.test", "bia@escola.test", "caio@escola.test", "dora@escola.test"} {
		inserirUsuario(t, db, email, "atendente", true)
	}

	primeira, total, proximo, err := db.ListUsers(ctx, UserFiltro{Limit: 2})
	if err != nil {
		t.Fatalf("primeira página: %v", err)
	}
	if len(primeira) != 2 || total != 4 || proximo == nil {
		t.Fatalf("primeira página: esperava 2 de 4 com cursor, veio %d de %d (%v)", len(primeira), total, proximo)
	}
	if primeira[0].Email != "ana@escola.test" || primeira[1].Email != "bia@escola.test" {
		t.Fatalf("primeira página inesperada: %+v", primeira)
	}

	// "bob" entra no meio: depois do cursor (bia) e antes de caio, que o deslocamento pularia.
	inserirUsuario(t, db, "bob@escola.test", "atendente", true)

	vistos := []string{primeira[0].Email, primeira[1].Email}
	for proximo != nil {
		pagina, _, seguinte, err := db.ListUsers(ctx, UserFiltro{Limit: 2, Apos: *proximo})
		if err != nil {
			t.Fatalf("página seguinte: %v", err)
		}
		for _, u := range pagina {
			vistos = append(vistos, u.Email)
		}
		proximo = seguinte
	}

	esperados := []string{"ana@escola.test", "bia@escola.test", "bob@escola.test", "caio@escola.test", "dora@escola.test"}
	if len(vistos) != len(esperados) {
		t.Fatalf("nem pula nem repete: %v, esperava %v", vistos, esperados)
	}
	for i := range esperados {
		if vistos[i] != esperados[i] {
			t.Fatalf("a chave segue a ordem do e-mail: %v, esperava %v", vistos, esperados)
		}
	}
}

// A trilha pagina por **chave** (instante e id), e o cursor cobre os dois campos: o `created_at` é
// o `now()` da transação, então dois escritores simultâneos podem gravar instantes fora da ordem do
// id. O teste força essa dessincronia e prova que a página não pula nem repete — com o filtro por
// ator e por ação ativo, que continua valendo com o cursor.
func TestListAuditPaginaPorChaveNaoPulaNemRepeteNoBanco(t *testing.T) {
	db := bancoDeAdministracao(t)
	ctx := context.Background()

	admin := inserirUsuario(t, db, "admin@escola.test", "admin", true)

	// O instante e o id em ordem trocada de propósito: o id maior vem com o instante menor (e dois
	// eventos dividem o mesmo instante, onde só o id desempata).
	linhas := []struct {
		id   string
		em   time.Time
		alvo string
	}{
		{"00000000-0000-7000-8000-000000000001", time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC), "novo-1"},
		{"00000000-0000-7000-8000-000000000005", time.Date(2026, 1, 1, 9, 30, 0, 0, time.UTC), "novo-2"},
		{"00000000-0000-7000-8000-000000000002", time.Date(2026, 1, 1, 9, 30, 0, 0, time.UTC), "novo-3"},
		{"00000000-0000-7000-8000-000000000009", time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC), "novo-4"},
		{"00000000-0000-7000-8000-000000000003", time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC), "novo-5"},
	}
	for _, l := range linhas {
		if _, err := db.Pool.Exec(ctx, `
			insert into audit_log (id, actor_id, action, target, created_at)
			values ($1, $2, $3, $4, $5)`,
			l.id, admin, ActionUserCreated, l.alvo, l.em); err != nil {
			t.Fatalf("inserir evento %s: %v", l.alvo, err)
		}
	}
	// Ruído de outra ação: o filtro por ação tem de escondê-lo, com o cursor em jogo.
	if _, err := db.Pool.Exec(ctx, `
		insert into audit_log (id, actor_id, action, target, created_at)
		values ($1, $2, $3, 'ruido', $4)`,
		"00000000-0000-7000-8000-0000000000ff", admin, ActionUserDeactivated,
		time.Date(2026, 1, 1, 11, 0, 0, 0, time.UTC)); err != nil {
		t.Fatalf("inserir ruído: %v", err)
	}

	// A ordem desc por (created_at, id): (10:00, ...01), (9:30, ...05), (9:30, ...02), (9:00, ...09), (9:00, ...03).
	primeira, total, proximo, err := db.ListAudit(ctx, AuditFiltro{AtorID: admin, Acao: ActionUserCreated, Limit: 2})
	if err != nil {
		t.Fatalf("primeira página: %v", err)
	}
	if len(primeira) != 2 || total != 5 || proximo == nil {
		t.Fatalf("primeira página: esperava 2 de 5 com cursor, veio %d de %d (%v)", len(primeira), total, proximo)
	}

	alvos := []string{primeira[0].Alvo, primeira[1].Alvo}
	for proximo != nil {
		pagina, _, seguinte, err := db.ListAudit(ctx, AuditFiltro{AtorID: admin, Acao: ActionUserCreated, Limit: 2, Apos: proximo})
		if err != nil {
			t.Fatalf("página seguinte: %v", err)
		}
		for _, e := range pagina {
			alvos = append(alvos, e.Alvo)
		}
		proximo = seguinte
	}

	esperados := []string{"novo-1", "novo-2", "novo-3", "novo-4", "novo-5"}
	if len(alvos) != len(esperados) {
		t.Fatalf("nem pula nem repete: %v, esperava %v", alvos, esperados)
	}
	for i := range esperados {
		if alvos[i] != esperados[i] {
			t.Fatalf("ordem da chave (created_at, id): %v, esperava %v", alvos, esperados)
		}
	}
}
