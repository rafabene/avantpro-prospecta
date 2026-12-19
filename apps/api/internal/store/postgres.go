// Package store concentra o acesso ao PostgreSQL.
package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// ErrNotFound é ausência de linha, não falha de banco. Fica no arquivo base do pacote
// para não pertencer a nenhum arquivo de agregado.
var ErrNotFound = errors.New("record not found")

// Postgres embrulha o pool de conexões.
type Postgres struct {
	Pool *pgxpool.Pool
}

// Connect abre o pool de conexões. DSN inválido é erro de configuração e derruba a
// subida; banco fora do ar **não** é: indisponibilidade de dependência é estado de
// prontidão (/health/ready responde 503), não motivo para o processo não subir.
func Connect(ctx context.Context, dsn string) (*Postgres, error) {
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, err
	}
	cfg.MaxConns = 10
	cfg.MaxConnLifetime = time.Hour

	// NewWithConfig não abre conexão: o pool conecta sob demanda, o que permite subir
	// antes de o banco existir e se recuperar sozinho quando ele voltar.
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	return &Postgres{Pool: pool}, nil
}

// Close libera as conexões.
func (p *Postgres) Close() {
	if p != nil && p.Pool != nil {
		p.Pool.Close()
	}
}
