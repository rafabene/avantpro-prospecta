//go:build integration

package store

import (
	"context"
	"database/sql"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/testcontainers/testcontainers-go"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"
)

// O banco dos testes de integração é **um container para o pacote**, e um banco novo por teste.
//
// Antes, cada teste subia o próprio container: isolamento perfeito, e ~1 s de container por teste —
// a suíte do `store` levava 30 s em que o custo era o banco, e não o que o teste veio provar (todo
// teste levava ~1,1 s, qualquer que fosse o corpo). O que era isolamento por container passa a ser
// isolamento por banco: cada teste recebe um banco **vazio** e aplica as migrações nele, sem herdar
// linha nem esquema de ninguém. Isolamento igual, e o container deixa de ser contado uma vez por
// teste.
var (
	// dsnDoPacote é o DSN do container, apontando para o banco padrão. Quem cria e derruba os
	// bancos dos testes é `startPostgres`.
	dsnDoPacote    string
	sequenciaBanco atomic.Int64
)

// TestMain é quem tem o container: o teste não pode ser dono dele se o container é do pacote.
func TestMain(m *testing.M) {
	os.Exit(comContainerDoPacote(m))
}

func comContainerDoPacote(m *testing.M) int {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	// A mesma imagem do `docker-compose.yml`: o teste de integração exercita o banco que o produto
	// usa, e só quem monta o container é descartável.
	container, err := tcpostgres.Run(ctx, "postgres:17-alpine",
		tcpostgres.WithDatabase("prospecta"),
		tcpostgres.WithUsername("prospecta"),
		tcpostgres.WithPassword("prospecta"),
		tcpostgres.BasicWaitStrategies(),
	)
	if err != nil {
		fmt.Fprintf(os.Stderr, "subir o container do banco: %v\n", err)
		return 1
	}
	// Sem reaper (`TESTCONTAINERS_RYUK_DISABLED=true` no alvo): quem termina o container é este
	// processo, e é por isso que a terminação é explícita e não um `t.Cleanup`.
	defer func() { _ = testcontainers.TerminateContainer(container) }()

	dsnDoPacote, err = container.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		fmt.Fprintf(os.Stderr, "montar a string de conexão do banco: %v\n", err)
		return 1
	}
	return m.Run()
}

// startPostgres devolve o DSN de um banco **novo e vazio** dentro do container do pacote — a
// assinatura é a mesma de antes, e é o que mantém os testes alheios ao harness.
func startPostgres(t *testing.T) string {
	t.Helper()

	nome := nomeDoBancoDeTeste(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	administrativo, err := sql.Open("pgx", dsnDoPacote)
	if err != nil {
		t.Fatalf("abrir a conexão administrativa: %v", err)
	}
	defer administrativo.Close()

	// `CREATE DATABASE` não aceita parâmetro no nome nem roda dentro de transação: por isso o nome
	// é gerado por nós a partir do nome do teste, e nunca vem de fora.
	if _, err := administrativo.ExecContext(ctx, "create database "+nome); err != nil {
		t.Fatalf("criar o banco do teste: %v", err)
	}

	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()

		administrativo, err := sql.Open("pgx", dsnDoPacote)
		if err != nil {
			return
		}
		defer administrativo.Close()
		// O pool do teste costuma continuar aberto: `with (force)` derruba as conexões dele em vez
		// de o `drop` falhar.
		_, _ = administrativo.ExecContext(ctx, "drop database if exists "+nome+" with (force)")
	})

	return comBanco(dsnDoPacote, nome)
}

// nomeDoBancoDeTeste deriva o nome do banco do nome do teste, com o que não é letra ou dígito
// virando `_` (um subteste traz `/`). O contador entra junto porque o mesmo teste pode rodar mais
// de uma vez (`-count=2`), e dois bancos com o mesmo nome colidem.
func nomeDoBancoDeTeste(t *testing.T) string {
	t.Helper()

	limpo := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			return r
		}
		return '_'
	}, strings.ToLower(t.Name()))
	// O identificador do PostgreSQL tem teto de 63 bytes, e o prefixo e o contador comem parte.
	if len(limpo) > 40 {
		limpo = limpo[:40]
	}
	return fmt.Sprintf("teste_%s_%d", limpo, sequenciaBanco.Add(1))
}

// comBanco troca o banco do DSN pelo nome dado, preservando host, porta e credenciais.
func comBanco(dsn, nome string) string {
	alvo, err := url.Parse(dsn)
	if err != nil {
		return dsn
	}
	alvo.Path = "/" + nome
	return alvo.String()
}

// Migrações de fixture provam o fluxo up -> up repetido -> down sem acoplar o teste do
// runner a um schema de negócio.
func fixtureMigrations() fstest.MapFS {
	return fstest.MapFS{
		"0001_tabela_de_teste.sql": {Data: []byte(`-- +goose Up
CREATE TABLE tabela_de_teste (id integer PRIMARY KEY);

-- +goose Down
DROP TABLE tabela_de_teste;
`)},
	}
}

func TestMigrationsUpReapplyAndDownInDisposableContainer(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	dsn := startPostgres(t)
	migrations := fixtureMigrations()

	if err := Aplicar(ctx, dsn, migrations, "up"); err != nil {
		t.Fatalf("up: %v", err)
	}
	if !existsTable(t, ctx, dsn, "tabela_de_teste") {
		t.Fatal("up should have created the table")
	}

	// up de novo é no-op: o goose registra a versão aplicada.
	if err := Aplicar(ctx, dsn, migrations, "up"); err != nil {
		t.Fatalf("repeated up: %v", err)
	}

	if err := Aplicar(ctx, dsn, migrations, "down"); err != nil {
		t.Fatalf("down: %v", err)
	}
	if existsTable(t, ctx, dsn, "tabela_de_teste") {
		t.Fatal("down should have removed the table")
	}

	// Reaplicar depois de reverter: a migração precisa continuar idempotente entre ciclos.
	if err := Aplicar(ctx, dsn, migrations, "up"); err != nil {
		t.Fatalf("re-up after down: %v", err)
	}
	if !existsTable(t, ctx, dsn, "tabela_de_teste") {
		t.Fatal("re-up should recreate the table")
	}
}

// O esquema embutido aplica, reverte até o fim e reaplica: o `down` não pode deixar tabela,
// gatilho ou função para trás. Reverter exige uma chamada por arquivo .sql, e o teste não conta
// quantos são, o que o faz sobreviver à próxima migração.
func TestEmbeddedMigrationsCreateDropAndReapply(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	dsn := startPostgres(t)
	base := Migracoes()
	tabelas := []string{
		"app_user", "session", "audit_log", "contato", "conversa", "mensagem", "reaction", "channel",
		"playbook", "pergunta", "opcao_pergunta", "mensagem_playbook", "palavra_chave", "numero_teste",
		"texto_da_escola", "horario_do_playbook", "aluno", "lead",
	}

	if err := Aplicar(ctx, dsn, base, "up"); err != nil {
		t.Fatalf("up embedded: %v", err)
	}
	for _, table := range tabelas {
		if !existsTable(t, ctx, dsn, table) {
			t.Fatalf("up should have created %s", table)
		}
	}

	entradas, err := fs.ReadDir(base, ".")
	if err != nil {
		t.Fatalf("listar migrações: %v", err)
	}
	total := 0
	for _, entrada := range entradas {
		if !entrada.IsDir() && strings.HasSuffix(entrada.Name(), ".sql") {
			total++
		}
	}
	if total == 0 {
		t.Fatal("deveria haver migrações embutidas")
	}
	for i := 0; i < total; i++ {
		if err := Aplicar(ctx, dsn, base, "down"); err != nil {
			t.Fatalf("down %d: %v", i+1, err)
		}
	}
	for _, table := range tabelas {
		if existsTable(t, ctx, dsn, table) {
			t.Fatalf("down should have dropped %s", table)
		}
	}

	if err := Aplicar(ctx, dsn, base, "up"); err != nil {
		t.Fatalf("reaplicar: %v", err)
	}
	for _, table := range tabelas {
		if !existsTable(t, ctx, dsn, table) {
			t.Fatalf("reaplicar should have recreated %s", table)
		}
	}
}

// descerTudo reverte **todas** as migrações, uma por arquivo. Com a cadeia em mais de uma, um `down`
// devolve só a última — e "o `down` derruba tudo o que o `up` criou" é o que os testes do ciclo querem
// provar. Os passos saem do próprio FS, para o teste não envelhecer quando entrar a próxima migração.
func descerTudo(t *testing.T, ctx context.Context, dsn string, base fs.FS) {
	t.Helper()

	entradas, err := fs.ReadDir(base, ".")
	if err != nil {
		t.Fatalf("listar migrações: %v", err)
	}
	total := 0
	for _, entrada := range entradas {
		if !entrada.IsDir() && strings.HasSuffix(entrada.Name(), ".sql") {
			total++
		}
	}
	if total == 0 {
		t.Fatal("deveria haver migrações embutidas")
	}
	for i := 0; i < total; i++ {
		if err := Aplicar(ctx, dsn, base, "down"); err != nil {
			t.Fatalf("down %d: %v", i+1, err)
		}
	}
}

// descerAte reaplica `down` até a condição pedida valer — o passo que reverte a migração do teste, que
// numa cadeia de mais de uma não é o último. O teste de uma migração não pode depender de ela ser a
// **última** da lista: a próxima que entrar faria o `down` reverter outra, e o teste passaria a medir
// outra coisa (foi o que aconteceu com o da `0002` quando a `0003` entrou). A condição é o próprio
// efeito que o teste vai afirmar logo depois.
func descerAte(t *testing.T, ctx context.Context, dsn string, base fs.FS, chegou func() bool) {
	t.Helper()

	for passo := 0; !chegou(); passo++ {
		// Teto de segurança: uma condição que nunca vale (ou um `down` que não desce) tem de falhar
		// aqui, e não girar até o timeout do teste.
		if passo > 16 {
			t.Fatal("o `down` não chegou ao estado pedido: a condição do teste não vale")
		}
		if err := Aplicar(ctx, dsn, base, "down"); err != nil {
			t.Fatalf("down %d: %v", passo+1, err)
		}
	}
}

// A migração `0002` (#257) é uma migração nova, e é o ciclo dela que este teste prova — não o da
// `0001`: o `up` traz as quatro colunas com o dado do roteiro, o `down` **devolve o estado anterior**
// (as colunas saem inteiras, com os seus `CHECK`, e as 50 mensagens do seed continuam lá) e o `up` de
// novo traz tudo de volta. É o que o padrão de dados e migrações pede: `up`, `down` e reaplicar.
func TestMigracao0002SobeDesceEDevolveOEstadoAnterior(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	dsn := startPostgres(t)
	base := Migracoes()
	colunas := []string{"dono", "assunto", "gatilho", "espera_minutos"}

	afirmarColunas := func(etapa string, quero bool) {
		t.Helper()
		for _, coluna := range colunas {
			if tem := existsColumn(t, ctx, dsn, "mensagem_playbook", coluna); tem != quero {
				t.Fatalf("%s: a coluna %s deveria existir=%v", etapa, coluna, quero)
			}
		}
	}

	if err := Aplicar(ctx, dsn, base, "up"); err != nil {
		t.Fatalf("up: %v", err)
	}
	afirmarColunas("o up", true)
	// O dado do roteiro veio: as três mensagens de uso humano, e uma espera da cadência.
	if veio := escalar(t, ctx, dsn, `select count(*)::text from mensagem_playbook where dono = 'equipe'`); veio != "3" {
		t.Errorf("o up deveria deixar 3 mensagens de equipe, veio %s", veio)
	}
	if veio := escalar(t, ctx, dsn, `select espera_minutos::text from mensagem_playbook where nome = 'followup_7d'`); veio != "10080" {
		t.Errorf("a espera da followup_7d veio %s", veio)
	}

	// O `down` reverte **um** passo, e o que este teste prova é o ciclo da `0002`: com a cadeia em mais
	// de uma migração, quem desce primeiro são as posteriores a ela, e o passo que interessa é o que
	// reverte a `0002` — as colunas saem e o estado da `0001` volta.
	descerAte(t, ctx, dsn, base, func() bool {
		return !existsColumn(t, ctx, dsn, "mensagem_playbook", "dono")
	})
	afirmarColunas("o down", false)
	if veio := escalar(t, ctx, dsn, `select count(*)::text from mensagem_playbook`); veio != "50" {
		t.Errorf("o down não podia apagar as mensagens do seed, veio %s", veio)
	}
	if veio := escalar(t, ctx, dsn, `select texto from mensagem_playbook where nome = 'boas_vindas'`); !strings.Contains(veio, "quem vai dançar") {
		t.Errorf("o texto do seed deveria sobreviver ao down: %q", veio)
	}

	// Reaplicar depois de reverter: o ciclo fecha, com o dado do roteiro de volta.
	if err := Aplicar(ctx, dsn, base, "up"); err != nil {
		t.Fatalf("reaplicar: %v", err)
	}
	afirmarColunas("o up depois do down", true)
	if veio := escalar(t, ctx, dsn, `select dono from mensagem_playbook where nome = 'nao_aprovada'`); veio != "equipe" {
		t.Errorf("o dado do roteiro deveria voltar com a reaplicação, veio %s", veio)
	}
}

// A migração `0003` (#265) é a fatia da qualificação: o `up` cria o `aluno` e o `lead` — o nome de quem
// dança e quem escreve —, o `down` **devolve o estado anterior** (as duas tabelas somem, e o que a
// `0001` e a `0002` trouxeram continua no lugar) e o `up` de novo as traz de volta. É o que o padrão de
// dados e migrações pede: `up`, `down` e reaplicar.
func TestMigracao0003SobeDesceEReaproxima(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	dsn := startPostgres(t)
	base := Migracoes()

	afirmarTabelas := func(etapa string, quero bool) {
		t.Helper()
		for _, tabela := range []string{"aluno", "lead"} {
			if tem := existsTable(t, ctx, dsn, tabela); tem != quero {
				t.Fatalf("%s: a tabela %s deveria existir=%v", etapa, tabela, quero)
			}
		}
	}

	if err := Aplicar(ctx, dsn, base, "up"); err != nil {
		t.Fatalf("up: %v", err)
	}
	afirmarTabelas("o up", true)
	// O aluno nasce **vazio**: o dado é da conversa, e não do seed — a migração cria onde ele mora.
	if veio := escalar(t, ctx, dsn, `select count(*)::text from aluno`); veio != "0" {
		t.Errorf("o aluno deveria nascer vazio, veio %s", veio)
	}

	// O `down` reverte **um** passo, e o que este teste prova é o ciclo da `0003`: quem desce primeiro
	// são as migrações posteriores a ela (quando houver), e o passo que interessa é o que reverte a
	// `0003` — as tabelas saem e o que a `0001` e a `0002` trouxeram continua no lugar.
	descerAte(t, ctx, dsn, base, func() bool {
		return !existsTable(t, ctx, dsn, "aluno")
	})
	afirmarTabelas("o down", false)
	if veio := escalar(t, ctx, dsn, `select count(*)::text from mensagem_playbook`); veio != "50" {
		t.Errorf("o down não podia mexer nas mensagens do seed, veio %s", veio)
	}
	if veio := escalar(t, ctx, dsn, `select count(*)::text from playbook`); veio != "1" {
		t.Errorf("o playbook deveria sobreviver ao down, veio %s", veio)
	}

	// Reaplicar depois de reverter: o ciclo fecha, com as tabelas de volta.
	if err := Aplicar(ctx, dsn, base, "up"); err != nil {
		t.Fatalf("reaplicar: %v", err)
	}
	afirmarTabelas("o up depois do down", true)
	if veio := escalar(t, ctx, dsn, `select count(*)::text from lead`); veio != "0" {
		t.Errorf("o lead deveria nascer vazio, veio %s", veio)
	}
}

// A migração `0004` (#258) é uma migração nova, e é o ciclo dela que este teste prova: o `up` traz o
// papel das **variantes do aluno** — o `dono`, o título e o gatilho das oito chaves novas, os mesmos da
// mensagem de que cada uma é o par —, o `down` **devolve o estado anterior** (a variante volta ao
// default da tabela, e a **mensagem fica**, porque o texto dela é do seed) e o `up` de novo o traz. É o
// que o padrão de dados e migrações pede: `up`, `down` e reaplicar.
func TestMigracao0004SobeDesceEDevolveOEstadoAnterior(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	dsn := startPostgres(t)
	base := Migracoes()

	papel := func(nome string) (dono, assunto, gatilho string) {
		t.Helper()
		dono = escalar(t, ctx, dsn, `select dono from mensagem_playbook where nome = $1`, nome)
		assunto = escalar(t, ctx, dsn, `select assunto from mensagem_playbook where nome = $1`, nome)
		gatilho = escalar(t, ctx, dsn, `select coalesce(gatilho, '') from mensagem_playbook where nome = $1`, nome)
		return dono, assunto, gatilho
	}

	if err := Aplicar(ctx, dsn, base, "up"); err != nil {
		t.Fatalf("up: %v", err)
	}
	// A variante de quem fala por si tem o papel da mensagem de que é o par — o mesmo gatilho, a mesma
	// espera —, e a de uso humano é de **equipe**, como a `retorno_6_meses`.
	if dono, assunto, gatilho := papel("retorno_6_meses_aluno"); dono != "equipe" || assunto == "" ||
		gatilho != "retorno_vencido" {
		t.Errorf("o papel da retorno_6_meses_aluno veio (%q, %q, %q)", dono, assunto, gatilho)
	}
	if dono, _, gatilho := papel("pos_aula_aluno"); dono != "bot" || gatilho != "aula_encerrada" {
		t.Errorf("o papel da pos_aula_aluno veio (%q, %q)", dono, gatilho)
	}
	if espera := escalar(t, ctx, dsn,
		`select espera_minutos::text from mensagem_playbook where nome = 'followup_valor_aluno'`); espera != "5760" {
		t.Errorf("a espera da followup_valor_aluno veio %s", espera)
	}

	// O `down` reverte **um** passo: o da `0004`. O papel volta ao default da tabela, e a mensagem
	// **fica** — o texto dela é do seed, e não desta migração.
	descerAte(t, ctx, dsn, base, func() bool {
		_, assunto, _ := papel("pos_aula_aluno")
		return assunto == ""
	})
	for _, nome := range []string{"pos_aula_aluno", "retorno_6_meses_aluno", "lembrete_d_menos_1_aluno"} {
		dono, assunto, gatilho := papel(nome)
		if dono != "bot" || assunto != "" || gatilho != "" {
			t.Errorf("o down da 0004 devolve o default: %s veio (%q, %q, %q)", nome, dono, assunto, gatilho)
		}
	}
	if veio := escalar(t, ctx, dsn, `select count(*)::text from mensagem_playbook`); veio != "50" {
		t.Errorf("o down da 0004 não podia apagar as mensagens do seed, veio %s", veio)
	}

	// Reaplicar depois de reverter: o ciclo fecha, com o papel de volta.
	if err := Aplicar(ctx, dsn, base, "up"); err != nil {
		t.Fatalf("reaplicar: %v", err)
	}
	if dono, _, gatilho := papel("retorno_6_meses_aluno"); dono != "equipe" || gatilho != "retorno_vencido" {
		t.Errorf("depois de reaplicar, o papel da retorno_6_meses_aluno veio (%q, %q)", dono, gatilho)
	}
}

// escalar lê um único valor do banco como texto — o que o ciclo da migração precisa provar sem abrir
// pool. Quem chama usa `::text` para não depender do tipo.
func escalar(t *testing.T, ctx context.Context, dsn, query string, args ...any) string {
	t.Helper()

	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open connection: %v", err)
	}
	defer db.Close()

	var valor string
	if err := db.QueryRowContext(ctx, query, args...).Scan(&valor); err != nil {
		t.Fatalf("query value: %v", err)
	}
	return valor
}

func TestComandoInvalidoEhRecusado(t *testing.T) {
	if err := Aplicar(context.Background(), "", fixtureMigrations(), "drop"); err == nil {
		t.Fatal("unknown command should fail before touching the database")
	}
}

func existsTable(t *testing.T, ctx context.Context, dsn, name string) bool {
	t.Helper()

	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open connection: %v", err)
	}
	defer db.Close()

	var exists bool
	err = db.QueryRowContext(ctx, `
		select exists (
			select 1 from information_schema.tables
			where table_schema = 'public' and table_name = $1
		)`, name).Scan(&exists)
	if err != nil {
		t.Fatalf("query table: %v", err)
	}
	return exists
}

// existsColumn e existsIndex respondem o que o esquema tem de coluna e de índice — o que o ciclo
// `up`/`down` precisa provar sem abrir pool: o playbook não tem `version`, a pergunta declara o
// tipo e o índice da linha única existe — e o `down` derruba tudo.
func existsColumn(t *testing.T, ctx context.Context, dsn, tabela, coluna string) bool {
	t.Helper()
	return consultarEsquema(t, ctx, dsn, `
		select exists (
			select 1 from information_schema.columns
			where table_schema = 'public' and table_name = $1 and column_name = $2
		)`, tabela, coluna)
}

func existsIndex(t *testing.T, ctx context.Context, dsn, indice string) bool {
	t.Helper()
	return consultarEsquema(t, ctx, dsn, `
		select exists (
			select 1 from pg_indexes where schemaname = 'public' and indexname = $1
		)`, indice)
}

func consultarEsquema(t *testing.T, ctx context.Context, dsn, query string, args ...any) bool {
	t.Helper()

	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open connection: %v", err)
	}
	defer db.Close()

	var exists bool
	if err := db.QueryRowContext(ctx, query, args...).Scan(&exists); err != nil {
		t.Fatalf("query schema: %v", err)
	}
	return exists
}
