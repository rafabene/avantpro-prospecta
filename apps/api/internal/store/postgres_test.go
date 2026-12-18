package store

import (
	"context"
	"testing"
	"time"
)

func TestConectarNaoExigeBancoNoAr(t *testing.T) {
	ctx := context.Background()

	// Porta fechada de propósito: o pool abre sem conectar, então a subida não pode falhar.
	pg, err := Conectar(ctx, "postgres://prospecta:prospecta@127.0.0.1:1/prospecta?sslmode=disable&connect_timeout=1")
	if err != nil {
		t.Fatalf("Conectar não deveria exigir banco acessível: %v", err)
	}
	defer pg.Fechar()

	ctxPing, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if err := pg.Ping(ctxPing); err == nil {
		t.Fatal("Ping deveria falhar sem banco, e é isso que /health/ready reporta")
	}
}

func TestConectarDSNInvalidoFalhaNaSubida(t *testing.T) {
	if _, err := Conectar(context.Background(), "://sem-dsn"); err == nil {
		t.Fatal("DSN inválido é erro de configuração e precisa falhar")
	}
}
