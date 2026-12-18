//go:build integration

package store

import (
	"context"
	"database/sql"
	"testing"
	"testing/fstest"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/testcontainers/testcontainers-go"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"
)

// As migrações de fixture existem para provar o fluxo up/down num banco descartável sem
// inventar tabela de negócio antes de o domínio ser decidido.
func migracoesDeTeste() fstest.MapFS {
	return fstest.MapFS{
		"0001_tabela_de_teste.sql": {Data: []byte(`-- +goose Up
CREATE TABLE tabela_de_teste (id integer PRIMARY KEY);

-- +goose Down
DROP TABLE tabela_de_teste;
`)},
	}
}

func TestMigracoesUpEDownEmContainerDescartavel(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	container, err := tcpostgres.Run(ctx, "postgres:17-alpine",
		tcpostgres.WithDatabase("prospecta"),
		tcpostgres.WithUsername("prospecta"),
		tcpostgres.WithPassword("prospecta"),
		tcpostgres.BasicWaitStrategies(),
	)
	if err != nil {
		t.Fatalf("subir container: %v", err)
	}
	testcontainers.CleanupContainer(t, container)

	dsn, err := container.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		t.Fatalf("connection string: %v", err)
	}

	migracoes := migracoesDeTeste()

	if err := Aplicar(ctx, dsn, migracoes, "up"); err != nil {
		t.Fatalf("up: %v", err)
	}
	if !existeTabela(t, ctx, dsn, "tabela_de_teste") {
		t.Fatal("up deveria ter criado a tabela")
	}

	// up de novo é no-op: a versão já aplicada é registrada pelo goose.
	if err := Aplicar(ctx, dsn, migracoes, "up"); err != nil {
		t.Fatalf("up repetido: %v", err)
	}

	if err := Aplicar(ctx, dsn, migracoes, "down"); err != nil {
		t.Fatalf("down: %v", err)
	}
	if existeTabela(t, ctx, dsn, "tabela_de_teste") {
		t.Fatal("down deveria ter removido a tabela")
	}
}

func TestComandoInvalidoEhRecusado(t *testing.T) {
	if err := Aplicar(context.Background(), "", migracoesDeTeste(), "drop"); err == nil {
		t.Fatal("comando desconhecido deveria falhar antes de tocar no banco")
	}
}

func existeTabela(t *testing.T, ctx context.Context, dsn, nome string) bool {
	t.Helper()

	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("abrir conexão: %v", err)
	}
	defer db.Close()

	var existe bool
	err = db.QueryRowContext(ctx, `
		select exists (
			select 1 from information_schema.tables
			where table_schema = 'public' and table_name = $1
		)`, nome).Scan(&existe)
	if err != nil {
		t.Fatalf("consultar tabela: %v", err)
	}
	return existe
}
