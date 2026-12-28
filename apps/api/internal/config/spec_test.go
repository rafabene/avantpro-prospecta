package config

import (
	"strings"
	"testing"

	"github.com/joho/godotenv"
)

const caminhoExemplo = "../../../../.env.example"

func exemplo(t *testing.T) map[string]string {
	t.Helper()
	valores, err := godotenv.Read(caminhoExemplo)
	if err != nil {
		t.Fatalf("não consegui ler %s: %v", caminhoExemplo, err)
	}
	return valores
}

func limparAmbiente(t *testing.T) {
	t.Helper()
	for _, v := range Spec {
		t.Setenv(v.Name, "")
	}
}

func TestExemploCobreTodaAEspecificacao(t *testing.T) {
	valores := exemplo(t)

	noExemplo := map[string]bool{}
	for nome := range valores {
		noExemplo[nome] = true
	}

	for _, v := range Spec {
		if !noExemplo[v.Name] {
			t.Errorf("%s está no Spec e não no .env.example: o exemplo precisa documentar toda variável", v.Name)
		}
		delete(noExemplo, v.Name)
	}

	for nome := range noExemplo {
		t.Errorf("%s está no .env.example e não no Spec: variável não validada não existe", nome)
	}
}

func TestExemploEValido(t *testing.T) {
	limparAmbiente(t)
	for nome, valor := range exemplo(t) {
		t.Setenv(nome, valor)
	}

	cfg, err := Load()
	if err != nil {
		t.Fatalf(".env.example precisa passar na própria validação: %v", err)
	}
	if cfg.Environment != "development" || cfg.SchoolTimezone == nil {
		t.Fatalf("configuração do exemplo inesperada: %+v", cfg)
	}
}

func TestSemDefaultNoCodigo(t *testing.T) {
	limparAmbiente(t)

	_, err := Load()
	if err == nil {
		t.Fatal("ambiente vazio precisa falhar: sem default no código")
	}

	msg := err.Error()
	for _, v := range Spec {
		if v.Required(&Config{}) && !strings.Contains(msg, v.Name) {
			t.Errorf("erro agregado deveria citar %s: %s", v.Name, msg)
		}
	}
}

// A retenção dos eventos é configuração: prazo não-positivo é erro de configuração, dito na
// subida, e não uma limpeza que apaga tudo (ou nada).
func TestRetencaoDeEventosRecusaPrazoNaoPositivo(t *testing.T) {
	limparAmbiente(t)
	for nome, valor := range exemplo(t) {
		t.Setenv(nome, valor)
	}

	for _, invalido := range []string{"0", "-1h"} {
		t.Setenv("EVENTO_RETENCAO", invalido)
		if _, err := Load(); err == nil || !strings.Contains(err.Error(), "EVENTO_RETENCAO") {
			t.Fatalf("%q deveria ser recusado com a variável citada: %v", invalido, err)
		}
	}
}

func TestHelpNaoFalhaComAmbienteInvalido(t *testing.T) {
	limparAmbiente(t)

	var saida strings.Builder
	PrintHelp(&saida, caminhoExemplo)

	for _, esperado := range []string{"ENVIRONMENT", "development|staging|production", "Exemplo (dev)"} {
		if !strings.Contains(saida.String(), esperado) {
			t.Errorf("help deveria mostrar %q", esperado)
		}
	}
}

func TestHelpEscondeSegredo(t *testing.T) {
	limparAmbiente(t)
	t.Setenv("WA_TOKEN", "token-secreto")

	var saida strings.Builder
	PrintHelp(&saida, caminhoExemplo)

	if strings.Contains(saida.String(), "token-secreto") {
		t.Fatal("help não pode imprimir valor de segredo")
	}
	if !strings.Contains(saida.String(), "***") {
		t.Fatal("segredo deveria aparecer mascarado")
	}
}
