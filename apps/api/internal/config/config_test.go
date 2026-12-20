package config

import (
	"strings"
	"testing"
)

func TestLoadAgregaTodosOsErros(t *testing.T) {
	limparAmbiente(t)
	t.Setenv("SCHOOL_TIMEZONE", "BRT")
	t.Setenv("LOG_LEVEL", "verbose")
	t.Setenv("FOLLOWUP_WORKER_ENABLED", "sim")

	_, err := Load()
	if err == nil {
		t.Fatal("esperava erro de configuração")
	}

	msg := err.Error()
	for _, esperado := range []string{"DATABASE_URL", "SCHOOL_TIMEZONE", "LOG_LEVEL", "FOLLOWUP_WORKER_ENABLED"} {
		if !strings.Contains(msg, esperado) {
			t.Errorf("mensagem deveria citar %q; recebido: %s", esperado, msg)
		}
	}
}

func TestLoadValorOfensorNaMensagem(t *testing.T) {
	limparAmbiente(t)
	for nome, valor := range exemplo(t) {
		t.Setenv(nome, valor)
	}
	t.Setenv("PORT", "oitenta")

	_, err := Load()
	if err == nil || !strings.Contains(err.Error(), `"oitenta"`) {
		t.Fatalf("erro deveria citar o valor ofensor; recebido: %v", err)
	}
}

func TestCanalExigeCredenciaisQuandoLigado(t *testing.T) {
	limparAmbiente(t)
	for nome, valor := range exemplo(t) {
		t.Setenv(nome, valor)
	}
	t.Setenv("WA_PROVIDER", "pilot")

	_, err := Load()
	if err == nil {
		t.Fatal("canal ligado sem token deveria falhar")
	}
	for _, esperado := range []string{"WA_TOKEN", "WA_HMAC_SECRETS", "WA_PHONE_NUMBER_ID", "WA_WABA_ID"} {
		if !strings.Contains(err.Error(), esperado) {
			t.Errorf("erro deveria citar %s: %v", esperado, err)
		}
	}
}

func TestIALigaAsDuasOuNenhuma(t *testing.T) {
	limparAmbiente(t)
	for nome, valor := range exemplo(t) {
		t.Setenv(nome, valor)
	}
	t.Setenv("LLM_API_KEY", "chave")

	_, err := Load()
	if err == nil || !strings.Contains(err.Error(), "LLM_MODEL") {
		t.Fatalf("chave sem modelo deveria falhar; recebido: %v", err)
	}
}
