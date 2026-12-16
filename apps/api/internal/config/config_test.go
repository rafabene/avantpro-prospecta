package config

import "testing"

func TestCarregarErrosAgregados(t *testing.T) {
	t.Setenv("DATABASE_URL", "")
	t.Setenv("SCHOOL_TIMEZONE", "BRT")
	t.Setenv("LOG_LEVEL", "verbose")

	_, err := Carregar()
	if err == nil {
		t.Fatal("esperava erro de configuração")
	}
	msg := err.Error()
	for _, esperado := range []string{"DATABASE_URL", "SCHOOL_TIMEZONE", "LOG_LEVEL"} {
		if !contem(msg, esperado) {
			t.Errorf("mensagem deveria citar %q; recebido: %s", esperado, msg)
		}
	}
}

func TestCarregarPadroes(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://local")
	t.Setenv("SCHOOL_TIMEZONE", "America/Sao_Paulo")
	t.Setenv("WA_PROVIDER", "")
	t.Setenv("WA_TOKEN", "")
	t.Setenv("WA_HMAC_SECRET", "")

	cfg, err := Carregar()
	if err != nil {
		t.Fatalf("não esperava erro: %v", err)
	}
	if cfg.Port != "8080" {
		t.Errorf("porta padrão: esperado 8080, recebido %s", cfg.Port)
	}
	if cfg.FusoEscola.String() != "America/Sao_Paulo" {
		t.Errorf("fuso: recebido %s", cfg.FusoEscola)
	}
}

func contem(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
