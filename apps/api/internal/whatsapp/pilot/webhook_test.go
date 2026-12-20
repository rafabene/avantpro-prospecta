package pilot

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"testing"

	"github.com/rafabene/avantpro-prospecta/apps/api/internal/whatsapp"
)

const segredoDoTeste = "segredo_de_teste"

// assinar monta o mesmo HMAC que o provedor manda no cabeçalho.
func assinar(corpo string, segredo string) string {
	mac := hmac.New(sha256.New, []byte(segredo))
	mac.Write([]byte(corpo))
	return hex.EncodeToString(mac.Sum(nil))
}

func TestReceberEntregaAssinada(t *testing.T) {
	adaptador := novoPilot(t, "https://exemplo.test")
	corpo := `{"object":"whatsapp_business_account","entry":[]}`

	cabecalho := http.Header{}
	cabecalho.Set(cabecalhoAssinatura, assinar(corpo, segredoDoTeste))
	cabecalho.Set(cabecalhoEntrega, "messages:wamid_123:text")

	entrega, err := adaptador.Receber(context.Background(), cabecalho, []byte(corpo))
	if err != nil {
		t.Fatalf("receber: %v", err)
	}
	if string(entrega.Corpo) != corpo {
		t.Fatalf("o corpo tem de chegar intacto: %q", entrega.Corpo)
	}
	// A chave é a dedupe do "ao menos uma vez", e ela vem no cabeçalho — a Meta não a põe no
	// envelope (ADR-017, regra 1).
	if entrega.Chave != "messages:wamid_123:text" {
		t.Fatalf("chave da entrega: %q", entrega.Chave)
	}
	if !entrega.RecebidoEm.Equal(momentoFixo) {
		t.Fatalf("recebido em: %v", entrega.RecebidoEm)
	}
}

func TestReceberRecusaAssinatura(t *testing.T) {
	corpo := `{"object":"whatsapp_business_account"}`

	casos := []struct {
		nome       string
		assinatura string
	}{
		{nome: "sem cabeçalho", assinatura: ""},
		{nome: "assinatura de outro corpo", assinatura: assinar(`{"outro":true}`, segredoDoTeste)},
		{nome: "assinatura de outro segredo", assinatura: assinar(corpo, "segredo_errado")},
		{nome: "lixo de mesmo tamanho", assinatura: string([]byte(assinar(corpo, segredoDoTeste))[:0]) + "0000000000000000000000000000000000000000000000000000000000000000"},
		{nome: "truncada", assinatura: assinar(corpo, segredoDoTeste)[:32]},
	}

	for _, caso := range casos {
		t.Run(caso.nome, func(t *testing.T) {
			adaptador := novoPilot(t, "https://exemplo.test")
			cabecalho := http.Header{}
			if caso.assinatura != "" {
				cabecalho.Set(cabecalhoAssinatura, caso.assinatura)
			}

			_, err := adaptador.Receber(context.Background(), cabecalho, []byte(corpo))
			if !errors.Is(err, whatsapp.ErrAssinaturaInvalida) {
				t.Fatalf("esperava assinatura inválida, veio %v", err)
			}
		})
	}
}

// O critério da issue: a assinatura é do corpo **cru**. O mesmo objeto, reescrito, tem outros
// bytes — e é por isso que o recebedor trabalha com `[]byte` e não com a struct decodificada.
func TestAssinaturaUsaOCorpoCruENaoOJSONReescrito(t *testing.T) {
	adaptador := novoPilot(t, "https://exemplo.test")

	cru := `{"object":"whatsapp_business_account","entry":[{"id":"1"}]}`
	reescrito := `{"entry":[{"id":"1"}],"object":"whatsapp_business_account"}` // mesmo objeto, outra ordem

	cabecalho := http.Header{}
	cabecalho.Set(cabecalhoAssinatura, assinar(cru, segredoDoTeste))

	if _, err := adaptador.Receber(context.Background(), cabecalho, []byte(cru)); err != nil {
		t.Fatalf("o corpo assinado deveria passar: %v", err)
	}
	if _, err := adaptador.Receber(context.Background(), cabecalho, []byte(reescrito)); !errors.Is(err, whatsapp.ErrAssinaturaInvalida) {
		t.Fatalf("JSON reescrito não pode passar: veio %v", err)
	}
}

// Sem segredo configurado não há o que conferir, e aceitar seria pior que recusar.
func TestSemSegredoNaoAceitaNada(t *testing.T) {
	semSegredo := &Pilot{cfg: Config{}}

	cabecalho := http.Header{}
	cabecalho.Set(cabecalhoAssinatura, assinar(`{}`, ""))
	if _, err := semSegredo.Receber(context.Background(), cabecalho, []byte(`{}`)); !errors.Is(err, whatsapp.ErrAssinaturaInvalida) {
		t.Fatalf("sem segredo a entrega tem de ser recusada: veio %v", err)
	}
}

// Sem `Idempotency-Key` a entrega é aceita e a chave fica vazia: quem deduplica é a ingestão,
// pelos ids que o evento nomeia.
func TestEntregaSemChaveDeDedupe(t *testing.T) {
	adaptador := novoPilot(t, "https://exemplo.test")
	corpo := `{"object":"whatsapp_business_account"}`

	cabecalho := http.Header{}
	cabecalho.Set(cabecalhoAssinatura, assinar(corpo, segredoDoTeste))

	entrega, err := adaptador.Receber(context.Background(), cabecalho, []byte(corpo))
	if err != nil {
		t.Fatalf("receber: %v", err)
	}
	if entrega.Chave != "" {
		t.Fatalf("sem cabeçalho a chave deveria ser vazia, veio %q", entrega.Chave)
	}
}

func TestNewExigeSegredoDoWebhook(t *testing.T) {
	_, err := New(Config{BaseURL: "https://exemplo.test", Token: "t", PhoneNumberID: "1"})
	if err == nil {
		t.Fatal("sem segredo do webhook a montagem deveria falhar")
	}
}
