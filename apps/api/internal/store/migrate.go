package store

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"io/fs"
	"strings"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
)

//go:embed all:migrations
var migrationsFS embed.FS

// Migracoes devolve as migrações embutidas no binário. O diretório existe desde já para
// o //go:embed compilar; a primeira migração de negócio entra com a primeira tabela.
func Migracoes() fs.FS {
	sub, err := fs.Sub(migrationsFS, "migrations")
	if err != nil {
		panic("embutir migrações: " + err.Error())
	}
	return sub
}

// TemMigracoes informa se o FS tem algum .sql. Diretório vazio não é erro: up/down sem
// migração é no-op, e é assim que o projeto começa.
func TemMigracoes(base fs.FS) (bool, error) {
	encontrou := false
	err := fs.WalkDir(base, ".", func(caminho string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && strings.HasSuffix(caminho, ".sql") {
			encontrou = true
		}
		return nil
	})
	return encontrou, err
}

// Aplicar roda `up`, `down` ou `status` sobre as migrações do FS dado. O FS é parâmetro
// para o teste de integração provar o fluxo com migrações de fixture, sem inventar tabela
// de negócio antes da hora.
func Aplicar(ctx context.Context, dsn string, base fs.FS, comando string) error {
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return fmt.Errorf("abrir conexão: %w", err)
	}
	defer db.Close()

	if err := db.PingContext(ctx); err != nil {
		return fmt.Errorf("conectar no banco: %w", err)
	}

	goose.SetBaseFS(base)
	if err := goose.SetDialect("postgres"); err != nil {
		return fmt.Errorf("dialeto: %w", err)
	}

	switch comando {
	case "up":
		return goose.UpContext(ctx, db, ".")
	case "down":
		return goose.DownContext(ctx, db, ".")
	case "status":
		return goose.StatusContext(ctx, db, ".")
	default:
		return fmt.Errorf("comando %q: use up, down ou status", comando)
	}
}
