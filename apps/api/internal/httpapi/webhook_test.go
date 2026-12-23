package httpapi

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rafabene/avantpro-prospecta/apps/api/internal/config"
	"github.com/rafabene/avantpro-prospecta/apps/api/internal/store"
	"github.com/rafabene/avantpro-prospecta/apps/api/internal/whatsapp"
)

// recebedorFalso faz o papel do adaptador: guarda o que recebeu e devolve o que o teste mandar.
// É ele que decide "evento desconhecido" e "payload inválido" — o parser mora do lado dele.
type recebedorFalso struct {
	evento   whatsapp.Evento
	err      error
	corpo    []byte
	chamadas int
}

func (f *recebedorFalso) Receber(_ context.Context, cabecalho http.Header, corpo []byte) (whatsapp.Evento, error) {
	f.chamadas++
	f.corpo = corpo
	if f.err != nil {
		return whatsapp.Evento{}, f.err
	}
	evento := f.evento
	evento.Chave = cabecalho.Get("Idempotency-Key")
	return evento, nil
}

type processadorFalso struct {
	err     error
	eventos []whatsapp.Evento
}

func (f *processadorFalso) Processar(_ context.Context, evento whatsapp.Evento) error {
	f.eventos = append(f.eventos, evento)
	return f.err
}

func routerDoWebhook(t *testing.T, bank Banco, canal *Canal) http.Handler {
	t.Helper()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	return NewRouter(&config.Config{CORSOrigin: "http://localhost:5173"}, log, bank, canal, nil)
}

// entregar faz o POST como o provedor faz: corpo cru e a assinatura no cabeçalho.
func entregar(h http.Handler, corpo, assinatura string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/webhooks/whatsapp", strings.NewReader(corpo))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-pilot-status-signature", assinatura)
	req.Header.Set("Idempotency-Key", "messages:wamid_1:text")

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestEntregaAssinadaEhProcessadaNaRequisicao(t *testing.T) {
	bank := bankWithRole(t, "admin")
	recebedor := &recebedorFalso{}
	processador := &processadorFalso{}
	h := routerDoWebhook(t, bank, &Canal{Recebedor: recebedor, Processador: processador})

	// Corpo com espaçamento e ordem "feios" de propósito: o que chega ao recebedor tem de ser
	// byte a byte o que foi assinado, senão a assinatura não confere.
	corpo := `{"object": "whatsapp_business_account",  "entry":[]}`
	rec := entregar(h, corpo, "assinatura_do_provedor")

	if rec.Code != http.StatusOK {
		t.Fatalf("esperava 200, veio %d (%s)", rec.Code, rec.Body.String())
	}
	if string(recebedor.corpo) != corpo {
		t.Fatalf("o corpo tem de chegar cru:\n  queria %q\n  veio   %q", corpo, recebedor.corpo)
	}
	if len(processador.eventos) != 1 {
		t.Fatalf("o evento tem de ser processado na requisição: %d chamada(s)", len(processador.eventos))
	}
	if processador.eventos[0].Chave != "messages:wamid_1:text" {
		t.Fatalf("chave da entrega: %q", processador.eventos[0].Chave)
	}
}

func TestAssinaturaInvalidaResponde401SemProcessar(t *testing.T) {
	bank := bankWithRole(t, "admin")
	recebedor := &recebedorFalso{err: whatsapp.ErrAssinaturaInvalida}
	processador := &processadorFalso{}
	h := routerDoWebhook(t, bank, &Canal{Recebedor: recebedor, Processador: processador})

	rec := entregar(h, `{"object":"whatsapp_business_account"}`, "assinatura_errada")

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("esperava 401, veio %d (%s)", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "INVALID_SIGNATURE") {
		t.Fatalf("o código do catálogo é `INVALID_SIGNATURE`: %s", rec.Body.String())
	}
	if len(processador.eventos) != 0 {
		t.Fatal("entrega com assinatura inválida não pode ser processada")
	}

	// Falha de assinatura é evento auditado (padrão de integração), e sem ator: quem entrega
	// não é usuário nosso. O alvo é de onde veio.
	evento, ok := eventoDe(bank, store.ActionWebhookSignatureInvalid)
	if !ok {
		t.Fatal("falha de assinatura precisa de auditoria")
	}
	if evento.AtorID != "" {
		t.Fatalf("não há ator numa entrega do provedor: %+v", evento)
	}
	if evento.Alvo == "" {
		t.Fatalf("o alvo diz de onde veio: %+v", evento)
	}
}

// Evento que o produto não trata responde `200` com log: recusar evento novo faria o provedor
// repetir oito vezes o que nunca vai mudar.
func TestEventoDesconhecidoResponde200(t *testing.T) {
	bank := bankWithRole(t, "admin")
	recebedor := &recebedorFalso{err: whatsapp.ErrEventoDesconhecido}
	processador := &processadorFalso{}
	h := routerDoWebhook(t, bank, &Canal{Recebedor: recebedor, Processador: processador})

	rec := entregar(h, `{"object":"whatsapp_business_account","entry":[]}`, "ok")

	if rec.Code != http.StatusOK {
		t.Fatalf("evento não tratado responde 200: veio %d (%s)", rec.Code, rec.Body.String())
	}
	if len(processador.eventos) != 0 {
		t.Fatal("evento não tratado não chega ao processador")
	}
}

// Payload malformado também é recusa definitiva: `200` com `warn`, porque repetir não conserta.
func TestPayloadInvalidoResponde200(t *testing.T) {
	bank := bankWithRole(t, "admin")
	h := routerDoWebhook(t, bank, &Canal{
		Recebedor:   &recebedorFalso{err: whatsapp.ErrPayloadInvalido},
		Processador: &processadorFalso{},
	})

	rec := entregar(h, `{"object":`, "ok")

	if rec.Code != http.StatusOK {
		t.Fatalf("payload inválido responde 200: veio %d (%s)", rec.Code, rec.Body.String())
	}
}

// Falha nossa ao gravar é `5xx`: o provedor repete, e é isso que impede perder evento.
func TestFalhaAoProcessarResponde5xx(t *testing.T) {
	bank := bankWithRole(t, "admin")
	processador := &processadorFalso{err: context.DeadlineExceeded}
	h := routerDoWebhook(t, bank, &Canal{Recebedor: &recebedorFalso{}, Processador: processador})

	rec := entregar(h, `{"object":"whatsapp_business_account"}`, "ok")

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("esperava 500, veio %d (%s)", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "INTERNAL") {
		t.Fatalf("o código do catálogo é `INTERNAL`: %s", rec.Body.String())
	}
}

func TestEntregaAcimaDoLimiteResponde413(t *testing.T) {
	bank := bankWithRole(t, "admin")
	recebedor := &recebedorFalso{}
	h := routerDoWebhook(t, bank, &Canal{Recebedor: recebedor, Processador: &processadorFalso{}})

	rec := entregar(h, strings.Repeat("x", limiteDaEntrega+1), "ok")

	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("esperava 413, veio %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "PAYLOAD_TOO_LARGE") {
		t.Fatalf("o código do catálogo é `PAYLOAD_TOO_LARGE`: %s", rec.Body.String())
	}
	if recebedor.chamadas != 0 {
		t.Fatal("corpo acima do limite não chega a ser validado")
	}
}

// Sem quem processe a entrega, a rota não é registrada: aceitar entrega que ninguém processa
// seria `200` mentiroso, e o provedor não repete o que ele acha que foi aceito.
func TestSemProcessadorARotaNaoEhRegistrada(t *testing.T) {
	bank := bankWithRole(t, "admin")
	h := routerDoWebhook(t, bank, &Canal{Recebedor: &recebedorFalso{}})

	rec := entregar(h, `{"object":"whatsapp_business_account"}`, "ok")

	if rec.Code != http.StatusNotFound {
		t.Fatalf("sem processador a entrega tem de ser recusada: veio %d", rec.Code)
	}
}
