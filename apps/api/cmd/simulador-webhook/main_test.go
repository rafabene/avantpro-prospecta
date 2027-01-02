package main

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rafabene/avantpro-prospecta/apps/api/internal/whatsapp/pilot"
)

const (
	fixturesDoTeste = "../../" + diretorioDasFixtures
	segredoDoTeste  = "segredo-do-teste"
)

func TestDestinoPermitido(t *testing.T) {
	homologacao := []string{"homologacao.escola.test"}
	casos := []struct {
		nome, base, quer string
	}{
		{"local", "http://localhost:8080", "http://localhost:8080/webhooks/whatsapp"},
		{"local por ip", "http://127.0.0.1:8080/", "http://127.0.0.1:8080/webhooks/whatsapp"},
		{"local ipv6", "http://[::1]:8080", "http://[::1]:8080/webhooks/whatsapp"},
		{"homologação", "https://Homologacao.escola.test", "https://Homologacao.escola.test/webhooks/whatsapp"},
		{"homologação sem tls", "http://homologacao.escola.test", ""},
		{"produção", "https://app.escola.test", ""},
		{"produção que começa com localhost", "https://localhost.escola.test", ""},
		{"produção que termina com o host de homologação", "https://x-homologacao.escola.test", ""},
		{"produção com homologação no usuário", "https://homologacao.escola.test@app.escola.test", ""},
		{"sem esquema", "localhost:8080", ""},
		{"outro esquema", "ftp://localhost", ""},
	}
	for _, c := range casos {
		t.Run(c.nome, func(t *testing.T) {
			destino, err := destinoPermitido(c.base, homologacao)
			if c.quer == "" {
				if err == nil {
					t.Fatalf("deveria recusar %q, e devolveu %q", c.base, destino)
				}
				return
			}
			if err != nil || destino != c.quer {
				t.Fatalf("queria %q, veio %q (%v)", c.quer, destino, err)
			}
		})
	}
}

// A assinatura é conferida pelo adaptador de verdade: uma cópia da conta aqui provaria só que o
// simulador concorda consigo mesmo.
func TestEntregaPassaPeloAdaptador(t *testing.T) {
	adaptador, err := pilot.New(pilot.Config{
		BaseURL: "http://localhost", Token: "token", PhoneNumberID: "1",
		WebhookSecrets: []string{segredoDoTeste},
		Logger:         slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatalf("montar o adaptador: %v", err)
	}
	agora := time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)

	var ids, chaves []string
	servidor := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		corpo, _ := io.ReadAll(r.Body)
		evento, err := adaptador.Receber(r.Context(), r.Header, corpo)
		if err != nil {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		ids = append(ids, evento.Mensagens[0].ID)
		chaves = append(chaves, evento.Chave)
		if !evento.Mensagens[0].RecebidaEm.Equal(agora) {
			t.Errorf("o horário deveria ser o do envio, veio %v", evento.Mensagens[0].RecebidaEm)
		}
	}))
	defer servidor.Close()

	s := simulador{destino: servidor.URL, segredo: segredoDoTeste, agora: func() time.Time { return agora }}
	arquivo := filepath.Join(fixturesDoTeste, "mensagem_texto.json")
	for range 2 {
		if err := s.entregarArquivo(context.Background(), arquivo); err != nil {
			t.Fatalf("entregar: %v", err)
		}
	}
	if ids[0] == ids[1] || chaves[0] == chaves[1] {
		t.Fatalf("cada envio precisa de id e chave próprios: %v %v", ids, chaves)
	}

	s.segredo = "outro"
	if err := s.entregarArquivo(context.Background(), arquivo); err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("segredo errado deveria falhar com 401, veio %v", err)
	}
}

func TestExataEnviaOArquivoComoEsta(t *testing.T) {
	arquivo := filepath.Join(fixturesDoTeste, "mensagem_texto.json")
	quer, err := os.ReadFile(arquivo)
	if err != nil {
		t.Fatal(err)
	}
	var veio []byte
	servidor := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		veio, _ = io.ReadAll(r.Body)
	}))
	defer servidor.Close()

	s := simulador{destino: servidor.URL, segredo: segredoDoTeste, exata: true, agora: time.Now}
	if err := s.entregarArquivo(context.Background(), arquivo); err != nil {
		t.Fatalf("entregar: %v", err)
	}
	if string(veio) != string(quer) {
		t.Fatal("o modo exato não pode mudar o arquivo")
	}
}

func TestRedirecionamentoNaoEhSeguido(t *testing.T) {
	chegou := false
	producao := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { chegou = true }))
	defer producao.Close()
	permitido := httptest.NewServer(http.RedirectHandler(producao.URL, http.StatusTemporaryRedirect))
	defer permitido.Close()

	s := simulador{destino: permitido.URL, segredo: segredoDoTeste, agora: time.Now}
	err := s.entregarArquivo(context.Background(), filepath.Join(fixturesDoTeste, "mensagem_texto.json"))
	if err == nil || chegou {
		t.Fatalf("o redirecionamento deveria falhar sem sair do destino: err=%v chegou=%v", err, chegou)
	}
}

func TestEscolherFixtures(t *testing.T) {
	todas, err := escolherFixtures(fixturesDoTeste, "")
	if err != nil || len(todas) < 2 {
		t.Fatalf("sem nome, todas: %v (%v)", todas, err)
	}
	uma, err := escolherFixtures(fixturesDoTeste, "status_entregue")
	if err != nil || len(uma) != 1 || nomeDaFixture(uma[0]) != "status_entregue" {
		t.Fatalf("com nome, só ela: %v (%v)", uma, err)
	}
	for _, nome := range []string{"nao_existe", "../webhook/status_entregue"} {
		if _, err := escolherFixtures(fixturesDoTeste, nome); err == nil || !strings.Contains(err.Error(), "mensagem_texto") {
			t.Fatalf("%q deveria falhar listando as que existem, veio %v", nome, err)
		}
	}
}
