package pilot

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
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

// O recebimento entrega o **evento**, não o corpo: quem conhece `entry[].changes[]` é o
// adaptador, e o domínio nunca vê o envelope (ADR-017).
func TestReceberEntregaAssinada(t *testing.T) {
	adaptador := novoPilot(t, "https://exemplo.test")
	corpo := envelopeDeTeste("Boa tarde!")

	cabecalho := http.Header{}
	cabecalho.Set(cabecalhoAssinatura, assinar(corpo, segredoDoTeste))
	cabecalho.Set(cabecalhoEntrega, "messages:wamid_123:text")

	evento, err := adaptador.Receber(context.Background(), cabecalho, []byte(corpo))
	if err != nil {
		t.Fatalf("receber: %v", err)
	}
	// A chave é a dedupe do "ao menos uma vez", e ela vem no cabeçalho — a Meta não a põe no
	// envelope (ADR-017, regra 1).
	if evento.Chave != "messages:wamid_123:text" {
		t.Fatalf("chave da entrega: %q", evento.Chave)
	}
	if !evento.RecebidoEm.Equal(momentoFixo) {
		t.Fatalf("recebido em: %v", evento.RecebidoEm)
	}
	if len(evento.Mensagens) != 1 || evento.Mensagens[0].Texto != "Boa tarde!" {
		t.Fatalf("o evento tem de vir interpretado: %+v", evento)
	}
}

// envelopeDeTeste é o mínimo que o provedor manda: uma mensagem de texto de um contato.
func envelopeDeTeste(texto string) string {
	return `{"object":"whatsapp_business_account","entry":[{"id":"1","time":1792756800,"changes":[{"field":"messages","value":{` +
		`"metadata":{"display_phone_number":"5511888888888","phone_number_id":"1"},` +
		`"contacts":[{"profile":{"name":"Ana"},"wa_id":"5511999999999"}],` +
		`"messages":[{"from":"5511999999999","id":"wamid.T","timestamp":"1792756800","type":"text","text":{"body":"` + texto + `"}}]` +
		`}}]}]}`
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

	cru := envelopeDeTeste("oi")
	reescrito := strings.Replace(cru, `"object":"whatsapp_business_account","entry"`, `"entry"`, 1) // mesmo objeto, outra ordem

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
	corpo := envelopeDeTeste("oi")

	cabecalho := http.Header{}
	cabecalho.Set(cabecalhoAssinatura, assinar(corpo, segredoDoTeste))

	evento, err := adaptador.Receber(context.Background(), cabecalho, []byte(corpo))
	if err != nil {
		t.Fatalf("receber: %v", err)
	}
	if evento.Chave != "" {
		t.Fatalf("sem cabeçalho a chave deveria ser vazia, veio %q", evento.Chave)
	}
}

func TestNewExigeSegredoDoWebhook(t *testing.T) {
	_, err := New(Config{BaseURL: "https://exemplo.test", Token: "t", PhoneNumberID: "1"})
	if err == nil {
		t.Fatal("sem segredo do webhook a montagem deveria falhar")
	}
}

// O provedor emite **um segredo por webhook** (conversas e monitoramento), e os dois entregam na
// mesma rota: a entrega assinada com qualquer um deles tem de passar — e uma de fora, não.
func TestReceberAceitaQualquerSegredoDaLista(t *testing.T) {
	adaptador := novoPilotComSegredos(t, "https://exemplo.test",
		[]string{"segredo_de_conversas", "segredo_de_monitoramento"})
	corpo := envelopeDeTeste("Boa tarde!")

	for _, segredo := range []string{"segredo_de_conversas", "segredo_de_monitoramento"} {
		cabecalho := http.Header{}
		cabecalho.Set(cabecalhoAssinatura, assinar(corpo, segredo))
		if _, err := adaptador.Receber(context.Background(), cabecalho, []byte(corpo)); err != nil {
			t.Fatalf("o segredo %q deveria passar: %v", segredo, err)
		}
	}

	cabecalho := http.Header{}
	cabecalho.Set(cabecalhoAssinatura, assinar(corpo, "segredo_de_fora"))
	if _, err := adaptador.Receber(context.Background(), cabecalho, []byte(corpo)); !errors.Is(err, whatsapp.ErrAssinaturaInvalida) {
		t.Fatalf("assinatura de fora deveria ser recusada, veio %v", err)
	}
}
