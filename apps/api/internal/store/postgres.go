// Package store concentra o acesso ao PostgreSQL.
package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Postgres embrulha o pool de conexões.
type Postgres struct {
	Pool *pgxpool.Pool
}

// Conectar abre o pool e valida a conexão.
func Conectar(ctx context.Context, dsn string) (*Postgres, error) {
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, err
	}
	cfg.MaxConns = 10
	cfg.MaxConnLifetime = time.Hour

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}

	ctxPing, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := pool.Ping(ctxPing); err != nil {
		pool.Close()
		return nil, err
	}
	return &Postgres{Pool: pool}, nil
}

// Fechar libera as conexões.
func (p *Postgres) Fechar() {
	if p != nil && p.Pool != nil {
		p.Pool.Close()
	}
}
