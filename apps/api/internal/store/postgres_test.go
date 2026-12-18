package store

import (
	"context"
	"testing"
	"time"
)

func TestConnectDoesNotRequireDatabase(t *testing.T) {
	ctx := context.Background()

	// Porta fechada de propósito: o pool abre sem conectar, então a subida não pode falhar.
	pg, err := Connect(ctx, "postgres://prospecta:prospecta@127.0.0.1:1/prospecta?sslmode=disable&connect_timeout=1")
	if err != nil {
		t.Fatalf("Connect não deveria exigir banco acessível: %v", err)
	}
	defer pg.Close()

	ctxPing, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if err := pg.Ping(ctxPing); err == nil {
		t.Fatal("Ping deveria falhar sem banco, e é isso que /health/ready reporta")
	}
}

func TestConnectFailsOnInvalidDSN(t *testing.T) {
	if _, err := Connect(context.Background(), "://sem-dsn"); err == nil {
		t.Fatal("DSN inválido é erro de configuração e precisa falhar")
	}
}
