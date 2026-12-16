package store

import "context"

// Ping verifica a saúde da conexão.
func (p *Postgres) Ping(ctx context.Context) error {
	return p.Pool.Ping(ctx)
}
