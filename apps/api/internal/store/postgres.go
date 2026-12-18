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

// Conectar abre o pool de conexões. DSN inválido é erro de configuração e derruba a
// subida; banco fora do ar **não** é: indisponibilidade de dependência é estado de
// prontidão (/health/ready responde 503), não motivo para o processo não subir.
func Conectar(ctx context.Context, dsn string) (*Postgres, error) {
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

// Fechar libera as conexões.
func (p *Postgres) Fechar() {
	if p != nil && p.Pool != nil {
		p.Pool.Close()
	}
}
