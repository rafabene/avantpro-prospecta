//go:build integration

package store

import (
	"context"
	"database/sql"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/testcontainers/testcontainers-go"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"
)

// startPostgres dá a cada teste de integração seu próprio container PostgreSQL descartável.
func startPostgres(t *testing.T) string {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	t.Cleanup(cancel)

	container, err := tcpostgres.Run(ctx, "postgres:17-alpine",
		tcpostgres.WithDatabase("prospecta"),
		tcpostgres.WithUsername("prospecta"),
		tcpostgres.WithPassword("prospecta"),
		tcpostgres.BasicWaitStrategies(),
	)
	if err != nil {
		t.Fatalf("start container: %v", err)
	}
	testcontainers.CleanupContainer(t, container)

	dsn, err := container.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		t.Fatalf("connection string: %v", err)
	}
	return dsn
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

func TestEmbeddedMigrationsCreateAndDropAuthTables(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	dsn := startPostgres(t)
	base := Migracoes()

	if err := Aplicar(ctx, dsn, base, "up"); err != nil {
		t.Fatalf("up embedded: %v", err)
	}
	for _, table := range []string{"app_user", "session"} {
		if !existsTable(t, ctx, dsn, table) {
			t.Fatalf("up should have created %s", table)
		}
	}

	// Uma migração por `down`: reverter até o fim exige uma chamada por arquivo .sql.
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
	for _, table := range []string{"app_user", "session"} {
		if existsTable(t, ctx, dsn, table) {
			t.Fatalf("down should have dropped %s", table)
		}
	}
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

func existsColumn(t *testing.T, ctx context.Context, dsn, tabela, coluna string) bool {
	t.Helper()

	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open connection: %v", err)
	}
	defer db.Close()

	var exists bool
	err = db.QueryRowContext(ctx, `
		select exists (
			select 1 from information_schema.columns
			where table_schema = 'public' and table_name = $1 and column_name = $2
		)`, tabela, coluna).Scan(&exists)
	if err != nil {
		t.Fatalf("query column: %v", err)
	}
	return exists
}
