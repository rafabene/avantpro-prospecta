package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rafabene/avantpro-prospecta/apps/api/internal/api"
	"github.com/rafabene/avantpro-prospecta/apps/api/internal/store"
	"github.com/rafabene/avantpro-prospecta/apps/api/internal/whatsapp"
)

var aceiteDoTeste = time.Date(2026, 12, 23, 12, 0, 1, 0, time.UTC)

// envioDeTeste é a porta de envio: devolve o aceite ou o erro que o teste pede, e guarda o envio.
type envioDeTeste struct {
	err       error
	pedidos   []whatsapp.Envio
	templates []whatsapp.EnvioTemplate
}

func (e *envioDeTeste) EnviarTemplate(_ context.Context, envio whatsapp.EnvioTemplate) (whatsapp.Comprovante, error) {
	e.templates = append(e.templates, envio)
	if e.err != nil {
		return whatsapp.Comprovante{}, e.err
	}
	return whatsapp.Comprovante{InternalID: "msg_tpl", AceitoEm: aceiteDoTeste}, nil
}

func (e *envioDeTeste) Enviar(_ context.Context, envio whatsapp.Envio) (whatsapp.Comprovante, error) {
	e.pedidos = append(e.pedidos, envio)
	if e.err != nil {
		return whatsapp.Comprovante{}, e.err
	}
	return whatsapp.Comprovante{InternalID: "msg_abc", AceitoEm: aceiteDoTeste}, nil
}

func routerDeEnvio(t *testing.T, bank *fakeBanco, janela ConsultaDeJanela, envio EnvioDoCanal) http.Handler {
	t.Helper()
	return NewRouter(sessionConfig(), slog.New(slog.NewTextHandler(io.Discard, nil)), bank, &Canal{Janela: janela, Envio: envio}, nil)
}

func (c credenciais) enviarComChave(h http.Handler, chave, corpo string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/v1/conversas/"+conversaDoTeste+"/mensagens", strings.NewReader(corpo))
	req.Header.Set("Content-Type", "application/json")
	if chave != "" {
		req.Header.Set("Idempotency-Key", chave)
	}
	req.AddCookie(c.sessao)
	req.Header.Set(csrfHeaderName, c.csrf)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func lerMensagemEnviada(t *testing.T, rec *httptest.ResponseRecorder) api.Mensagem {
	t.Helper()
	var m api.Mensagem
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatalf("resposta: %v (%s)", err, rec.Body.String())
	}
	return m
}

func janelaAberta() *janelaDeTeste {
	return &janelaDeTeste{janela: whatsapp.Janela{Aberta: true, DoProvedor: true}}
}

// O dono envia: a mensagem sai pelo canal com a chave derivada da conversa, e volta como nossa,
// do autor da sessão e pendente até a primeira entrega.
func TestEnvioDoDonoSaiPeloCanal(t *testing.T) {
	bank := bankWithRole(t, "atendente")
	bank.conversa = conversaComDono(bank.user.ID)
	canal := &envioDeTeste{}
	h := routerDeEnvio(t, bank, janelaAberta(), canal)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	rec := login.enviarComChave(h, "composta-1", `{"texto":"Temos vaga na sexta às 18h."}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("esperava 201, veio %d (%s)", rec.Code, rec.Body.String())
	}
	m := lerMensagemEnviada(t, rec)
	if m.Direcao != api.Saida || m.Origem == nil || *m.Origem != api.Api {
		t.Fatalf("a mensagem é nossa, pela api: %s", rec.Body.String())
	}
	if m.Status == nil || *m.Status != api.Pendente {
		t.Fatalf("pendente até a primeira entrega: %s", rec.Body.String())
	}
	if m.Autor == nil || m.Autor.Id.String() != bank.user.ID || string(m.Autor.Email) != "dona@escola.test" {
		t.Fatalf("o autor é quem está na sessão: %s", rec.Body.String())
	}
	if m.Corpo == nil || *m.Corpo != "Temos vaga na sexta às 18h." || !m.OcorridaEm.Equal(aceiteDoTeste) {
		t.Fatalf("o texto, no instante do aceite: %s", rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "msg_abc") {
		t.Fatalf("o id do provedor não sai: %s", rec.Body.String())
	}

	if len(canal.pedidos) != 1 {
		t.Fatalf("um envio ao canal: %d", len(canal.pedidos))
	}
	pedido := canal.pedidos[0]
	esperada := store.EnvioDaInbox{ConversaID: conversaDoTeste, Chave: "composta-1"}.ChaveNoCanal()
	if pedido.ChaveDeIdempotencia != esperada || pedido.ChaveDeIdempotencia == "composta-1" {
		t.Fatalf("a chave do canal deriva da conversa e da chave do cliente: %q", pedido.ChaveDeIdempotencia)
	}
	if pedido.Destino.Telefone != "+5511999999999" || pedido.Texto != "Temos vaga na sexta às 18h." {
		t.Fatalf("o envio ao contato da conversa: %+v", pedido)
	}
	if got := bank.pedidosDeEnvio[0]; got.AutorID != bank.user.ID || got.ConversaID != conversaDoTeste {
		t.Fatalf("o banco grava o autor da sessão: %+v", got)
	}
}

// O duplo clique repete a chave: a mesma mensagem volta, e o canal não é chamado de novo.
func TestEnvioRepetidoComAMesmaChaveDevolveAMesmaMensagem(t *testing.T) {
	bank := bankWithRole(t, "atendente")
	bank.conversa = conversaComDono(bank.user.ID)
	canal := &envioDeTeste{}
	h := routerDeEnvio(t, bank, janelaAberta(), canal)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	primeira := login.enviarComChave(h, "composta-1", `{"texto":"oi"}`)
	segunda := login.enviarComChave(h, "composta-1", `{"texto":"oi"}`)
	if primeira.Code != http.StatusCreated || segunda.Code != http.StatusCreated {
		t.Fatalf("as duas respondem 201: %d %d", primeira.Code, segunda.Code)
	}
	if lerMensagemEnviada(t, primeira).Id != lerMensagemEnviada(t, segunda).Id {
		t.Fatalf("a mesma mensagem: %s × %s", primeira.Body.String(), segunda.Body.String())
	}
	if len(canal.pedidos) != 1 {
		t.Fatalf("o canal só é chamado uma vez: %d", len(canal.pedidos))
	}
}

// Fora da janela, a recusa vem antes do canal.
func TestEnvioForaDaJanelaNaoChamaOCanal(t *testing.T) {
	bank := bankWithRole(t, "atendente")
	bank.conversa = conversaComDono(bank.user.ID)
	canal := &envioDeTeste{}
	h := routerDeEnvio(t, bank, &janelaDeTeste{janela: whatsapp.Janela{Aberta: false, DoProvedor: true}}, canal)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	rec := login.enviarComChave(h, "composta-1", `{"texto":"oi"}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("esperava 409, veio %d (%s)", rec.Code, rec.Body.String())
	}
	assertProblemCode(t, rec, "JANELA_FECHADA")
	if len(canal.pedidos) != 0 {
		t.Fatalf("o canal não pode ser chamado fora da janela: %+v", canal.pedidos)
	}
}

// A falha do canal vira erro do catálogo, e nada fica gravado: a mesma chave pode tentar de novo.
func TestFalhaDoCanalViraErroDoCatalogo(t *testing.T) {
	casos := []struct {
		nome   string
		err    error
		status int
		codigo string
	}{
		{"janela fechada no provedor", &whatsapp.ProviderError{Status: 422, Codigo: "META_OUTSIDE_24H_WINDOW"}, http.StatusConflict, "JANELA_FECHADA"},
		{"número desconectado", &whatsapp.ProviderError{Status: 422, Codigo: "WHATSAPP_INSTANCE_NOT_CONNECTED"}, http.StatusServiceUnavailable, "CHANNEL_UNAVAILABLE"},
		{"queda do provedor", &whatsapp.ProviderError{Status: 502, Transient: true}, http.StatusServiceUnavailable, "PROVIDER_UNAVAILABLE"},
		{"recusa sem tradução", &whatsapp.ProviderError{Status: 401, Codigo: "UNAUTHORIZED"}, http.StatusServiceUnavailable, "PROVIDER_UNAVAILABLE"},
		{"rede", errors.New("dial tcp: connection refused"), http.StatusServiceUnavailable, "PROVIDER_UNAVAILABLE"},
		{"pedido inválido para a porta", whatsapp.ErrEmptyDestination, http.StatusInternalServerError, "INTERNAL"},
	}
	for _, caso := range casos {
		t.Run(caso.nome, func(t *testing.T) {
			bank := bankWithRole(t, "atendente")
			bank.conversa = conversaComDono(bank.user.ID)
			canal := &envioDeTeste{err: caso.err}
			h := routerDeEnvio(t, bank, janelaAberta(), canal)
			login := loginAs(t, h, "dona@escola.test", testPassword)

			rec := login.enviarComChave(h, "composta-1", `{"texto":"oi"}`)
			if rec.Code != caso.status {
				t.Fatalf("esperava %d, veio %d (%s)", caso.status, rec.Code, rec.Body.String())
			}
			assertProblemCode(t, rec, caso.codigo)
			if len(bank.enviadas) != 0 {
				t.Fatalf("a falha não grava a mensagem: %+v", bank.enviadas)
			}

			// A chave fica livre: com o canal de volta, a mesma chave envia.
			canal.err = nil
			if rec := login.enviarComChave(h, "composta-1", `{"texto":"oi"}`); rec.Code != http.StatusCreated {
				t.Fatalf("a mesma chave tenta de novo: %d (%s)", rec.Code, rec.Body.String())
			}
			if len(canal.pedidos) != 2 {
				t.Fatalf("a segunda tentativa chama o canal: %d", len(canal.pedidos))
			}
		})
	}
}

// O que a posse e a chave recusam, o handler traduz sem chamar o canal.
func TestEnvioRecusadoPelaPosse(t *testing.T) {
	casos := []struct {
		nome   string
		err    error
		status int
		codigo string
	}{
		{"outro dono", &store.PosseDeOutro{DonoID: outroAtendente, DonoEmail: "outra@escola.test"}, http.StatusConflict, "POSSE_DE_OUTRO"},
		{"com o bot", &store.PosseDeOutro{Bot: true}, http.StatusConflict, "POSSE_DE_OUTRO"},
		{"sem dono", store.ErrSemPosse, http.StatusConflict, "SEM_POSSE"},
		{"encerrada", store.ErrConversaEncerrada, http.StatusConflict, "CONVERSA_ENCERRADA"},
		{"chave com outro texto", store.ErrConflitoDeIdempotencia, http.StatusConflict, "IDEMPOTENCY_CONFLICT"},
		{"inexistente", store.ErrNotFound, http.StatusNotFound, "NOT_FOUND"},
	}
	for _, caso := range casos {
		t.Run(caso.nome, func(t *testing.T) {
			bank := bankWithRole(t, "atendente")
			bank.envioErr = caso.err
			canal := &envioDeTeste{}
			h := routerDeEnvio(t, bank, janelaAberta(), canal)
			login := loginAs(t, h, "dona@escola.test", testPassword)

			rec := login.enviarComChave(h, "composta-1", `{"texto":"oi"}`)
			if rec.Code != caso.status {
				t.Fatalf("esperava %d, veio %d (%s)", caso.status, rec.Code, rec.Body.String())
			}
			assertProblemCode(t, rec, caso.codigo)
			if len(canal.pedidos) != 0 {
				t.Fatalf("o canal não é chamado: %+v", canal.pedidos)
			}
		})
	}

	// O 409 diz quem tem a conversa.
	bank := bankWithRole(t, "atendente")
	bank.envioErr = &store.PosseDeOutro{DonoID: outroAtendente, DonoEmail: "outra@escola.test"}
	h := routerDeEnvio(t, bank, janelaAberta(), &envioDeTeste{})
	rec := loginAs(t, h, "dona@escola.test", testPassword).enviarComChave(h, "composta-1", `{"texto":"oi"}`)
	var problema api.PosseDeOutro
	if err := json.Unmarshal(rec.Body.Bytes(), &problema); err != nil || problema.Dono == nil || problema.Dono.Id.String() != outroAtendente {
		t.Fatalf("o 409 nomeia o dono: %v %s", err, rec.Body.String())
	}
}

// O pedido malformado não chega ao banco nem ao canal.
func TestEnvioValidaOPedido(t *testing.T) {
	casos := []struct {
		nome, chave, corpo string
		status             int
		codigo             string
	}{
		{"sem chave", "", `{"texto":"oi"}`, http.StatusBadRequest, "VALIDATION_FAILED"},
		{"chave longa demais", strings.Repeat("k", 256), `{"texto":"oi"}`, http.StatusBadRequest, "VALIDATION_FAILED"},
		{"json inválido", "k", `{"texto":`, http.StatusBadRequest, "VALIDATION_FAILED"},
		{"texto em branco", "k", `{"texto":"   "}`, http.StatusUnprocessableEntity, "REQUIRED_FIELD"},
		{"texto longo demais", "k", `{"texto":"` + strings.Repeat("á", 4097) + `"}`, http.StatusBadRequest, "VALIDATION_FAILED"},
	}
	for _, caso := range casos {
		t.Run(caso.nome, func(t *testing.T) {
			bank := bankWithRole(t, "atendente")
			bank.conversa = conversaComDono(bank.user.ID)
			canal := &envioDeTeste{}
			h := routerDeEnvio(t, bank, janelaAberta(), canal)
			login := loginAs(t, h, "dona@escola.test", testPassword)

			rec := login.enviarComChave(h, caso.chave, caso.corpo)
			if rec.Code != caso.status {
				t.Fatalf("esperava %d, veio %d (%s)", caso.status, rec.Code, rec.Body.String())
			}
			assertProblemCode(t, rec, caso.codigo)
			if len(bank.pedidosDeEnvio) != 0 || len(canal.pedidos) != 0 {
				t.Fatalf("nada chega ao banco nem ao canal")
			}
		})
	}
}

// Sem canal ligado não há envio; a professora não envia (ADR-018).
func TestEnvioSemCanalEPorPapel(t *testing.T) {
	bank := bankWithRole(t, "atendente")
	bank.conversa = conversaComDono(bank.user.ID)
	h := routerForTest(t, nil, sessionConfig(), bank)
	rec := loginAs(t, h, "dona@escola.test", testPassword).enviarComChave(h, "k", `{"texto":"oi"}`)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("sem canal, 503: %d (%s)", rec.Code, rec.Body.String())
	}
	assertProblemCode(t, rec, "CHANNEL_UNAVAILABLE")

	professora := bankWithRole(t, "professora")
	h = routerDeEnvio(t, professora, janelaAberta(), &envioDeTeste{})
	rec = loginAs(t, h, "dona@escola.test", testPassword).enviarComChave(h, "k", `{"texto":"oi"}`)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("professora recebe 403: %d (%s)", rec.Code, rec.Body.String())
	}
	if len(professora.pedidosDeEnvio) != 0 {
		t.Fatalf("a professora não chega ao banco")
	}
}
