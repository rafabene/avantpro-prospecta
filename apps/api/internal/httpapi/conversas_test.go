package httpapi

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/rafabene/avantpro-prospecta/apps/api/internal/api"
	"github.com/rafabene/avantpro-prospecta/apps/api/internal/store"
)

const (
	conversaDoTeste = "0190a000-0000-7000-8000-000000000001"
	contatoDoTeste  = "0190a000-0000-7000-8000-000000000002"
	outroAtendente  = "0190a000-0000-7000-8000-000000000003"
)

func conversaComDono(dono string) store.Conversa {
	expira := time.Date(2026, 12, 23, 12, 2, 0, 0, time.UTC)
	email := "dona@escola.test"
	return store.Conversa{
		ID: conversaDoTeste, ContatoID: contatoDoTeste, Estado: "humano",
		Contato: store.ContatoDaConversa{ID: contatoDoTeste, Nome: "Maria", Telefone: ptr("+5511999999999")},
		DonoID:  &dono, DonoEmail: &email, PosseExpiraEm: &expira,
	}
}

func ptr[T any](v T) *T { return &v }

// Assumir devolve a conversa com o dono e o prazo da posse, e pede ao banco a posse de quem
// está na sessão, pelo TTL da regra — nunca um ator ou prazo vindo do corpo.
func TestAssumirDevolveAConversaComODono(t *testing.T) {
	bank := bankWithRole(t, "atendente")
	bank.conversa = conversaComDono(bank.user.ID)
	cfg := sessionConfig()
	h := routerForTest(t, nil, cfg, bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	rec := login.enviar(h, http.MethodPost, "/api/v1/conversas/"+conversaDoTeste+"/assumir", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("esperava 200, veio %d (%s)", rec.Code, rec.Body.String())
	}
	var conversa api.Conversa
	if err := json.Unmarshal(rec.Body.Bytes(), &conversa); err != nil {
		t.Fatalf("resposta: %v (%s)", err, rec.Body.String())
	}
	if conversa.DonoId == nil || conversa.DonoId.String() != bank.user.ID || conversa.PosseExpiraEm == nil {
		t.Fatalf("a conversa expõe o dono e o prazo: %s", rec.Body.String())
	}
	esperado := chamadaDePosse{acao: "assumir", id: conversaDoTeste, ator: bank.user.ID, ttl: cfg.PosseTTL}
	if bank.chamadaPosse != esperado {
		t.Fatalf("pedido ao banco: %+v, esperava %+v", bank.chamadaPosse, esperado)
	}
}

// O segundo a assumir recebe 409 dizendo quem está com a conversa — no texto, para a tela
// mostrar, e no campo, para ela não ler o texto.
func TestAssumirConversaDeOutroResponde409ComODono(t *testing.T) {
	bank := bankWithRole(t, "atendente")
	bank.conversaErr = &store.PosseDeOutro{DonoID: outroAtendente, DonoEmail: "bia@escola.test"}
	h := routerForTest(t, nil, sessionConfig(), bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	rec := login.enviar(h, http.MethodPost, "/api/v1/conversas/"+conversaDoTeste+"/assumir", "")
	if rec.Code != http.StatusConflict {
		t.Fatalf("esperava 409, veio %d (%s)", rec.Code, rec.Body.String())
	}
	assertProblemCode(t, rec, "POSSE_DE_OUTRO")
	var problema api.PosseDeOutro
	if err := json.Unmarshal(rec.Body.Bytes(), &problema); err != nil {
		t.Fatalf("resposta: %v", err)
	}
	if problema.Dono == nil || problema.Dono.Id.String() != outroAtendente || string(problema.Dono.Email) != "bia@escola.test" {
		t.Fatalf("o 409 diz quem tem a posse: %s", rec.Body.String())
	}
	if problema.Detail == nil || *problema.Detail != "bia@escola.test já está com esta conversa." {
		t.Fatalf("detail: %s", rec.Body.String())
	}
}

// Com o bot, não há pessoa a nomear: o `dono` sai nulo.
func TestAssumirConversaDoBotResponde409SemDono(t *testing.T) {
	bank := bankWithRole(t, "atendente")
	bank.conversaErr = &store.PosseDeOutro{Bot: true}
	h := routerForTest(t, nil, sessionConfig(), bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	rec := login.enviar(h, http.MethodPost, "/api/v1/conversas/"+conversaDoTeste+"/assumir", "")
	assertProblemCode(t, rec, "POSSE_DE_OUTRO")
	var problema api.PosseDeOutro
	if err := json.Unmarshal(rec.Body.Bytes(), &problema); err != nil || problema.Dono != nil {
		t.Fatalf("conversa do bot não tem dono a nomear: %s", rec.Body.String())
	}
}

// Cada recusa do banco tem o seu código, em todas as ações.
func TestAcoesDePosseTraduzemAsRecusas(t *testing.T) {
	casos := []struct {
		err    error
		status int
		codigo string
	}{
		{store.ErrNotFound, http.StatusNotFound, "NOT_FOUND"},
		{store.ErrSemPosse, http.StatusConflict, "SEM_POSSE"},
		{store.ErrConversaEncerrada, http.StatusConflict, "CONVERSA_ENCERRADA"},
		{&store.PosseDeOutro{DonoID: outroAtendente, DonoEmail: "bia@escola.test"}, http.StatusConflict, "POSSE_DE_OUTRO"},
	}
	for _, acao := range []string{"assumir", "heartbeat", "liberar", "encerrar"} {
		for _, caso := range casos {
			bank := bankWithRole(t, "atendente")
			bank.conversaErr = caso.err
			h := routerForTest(t, nil, sessionConfig(), bank)
			login := loginAs(t, h, "dona@escola.test", testPassword)

			rec := login.enviar(h, http.MethodPost, "/api/v1/conversas/"+conversaDoTeste+"/"+acao, "")
			if rec.Code != caso.status {
				t.Fatalf("%s com %v: esperava %d, veio %d (%s)", acao, caso.err, caso.status, rec.Code, rec.Body.String())
			}
			assertProblemCode(t, rec, caso.codigo)
		}
	}
}

// O heartbeat, o liberar e o encerrar pedem ao banco em nome de quem está na sessão.
func TestHeartbeatLiberarEEncerrarAgemPeloDonoDaSessao(t *testing.T) {
	for acao, esperado := range map[string]string{"heartbeat": "renovar", "liberar": "liberar", "encerrar": "encerrar"} {
		bank := bankWithRole(t, "atendente")
		bank.conversa = conversaComDono(bank.user.ID)
		h := routerForTest(t, nil, sessionConfig(), bank)
		login := loginAs(t, h, "dona@escola.test", testPassword)

		rec := login.enviar(h, http.MethodPost, "/api/v1/conversas/"+conversaDoTeste+"/"+acao, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: esperava 200, veio %d (%s)", acao, rec.Code, rec.Body.String())
		}
		if bank.chamadaPosse.acao != esperado || bank.chamadaPosse.ator != bank.user.ID || bank.chamadaPosse.id != conversaDoTeste {
			t.Fatalf("%s: pedido ao banco %+v", acao, bank.chamadaPosse)
		}
	}
}

// O id que não é uuid não chega ao banco: é conversa inexistente.
func TestPosseComIdInvalidoResponde404(t *testing.T) {
	bank := bankWithRole(t, "atendente")
	h := routerForTest(t, nil, sessionConfig(), bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	rec := login.enviar(h, http.MethodPost, "/api/v1/conversas/nao-e-uuid/assumir", "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("esperava 404, veio %d (%s)", rec.Code, rec.Body.String())
	}
	if bank.chamadaPosse.acao != "" {
		t.Fatalf("id inválido não chega ao banco: %+v", bank.chamadaPosse)
	}
}

// A professora não atende conversa (ADR-018): as ações respondem 403, e o banco nem é
// consultado.
func TestPosseSemPapelDeAtendimentoResponde403(t *testing.T) {
	for _, acao := range []string{"assumir", "heartbeat", "liberar", "encerrar"} {
		bank := bankWithRole(t, "professora")
		h := routerForTest(t, nil, sessionConfig(), bank)
		login := loginAs(t, h, "dona@escola.test", testPassword)

		rec := login.enviar(h, http.MethodPost, "/api/v1/conversas/"+conversaDoTeste+"/"+acao, "")
		if rec.Code != http.StatusForbidden {
			t.Fatalf("%s: esperava 403, veio %d (%s)", acao, rec.Code, rec.Body.String())
		}
		assertProblemCode(t, rec, "FORBIDDEN")
		if bank.chamadaPosse.acao != "" {
			t.Fatalf("%s: a recusa não chega ao banco: %+v", acao, bank.chamadaPosse)
		}
	}
}

// Encerrar devolve a conversa encerrada, sem dono.
func TestEncerrarDevolveAConversaEncerrada(t *testing.T) {
	bank := bankWithRole(t, "atendente")
	bank.conversa = store.Conversa{
		ID: conversaDoTeste, ContatoID: contatoDoTeste, Estado: "encerrada",
		Contato: store.ContatoDaConversa{ID: contatoDoTeste, Nome: "Maria", Telefone: ptr("+5511999999999")},
	}
	h := routerForTest(t, nil, sessionConfig(), bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	rec := login.enviar(h, http.MethodPost, "/api/v1/conversas/"+conversaDoTeste+"/encerrar", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("esperava 200, veio %d (%s)", rec.Code, rec.Body.String())
	}
	var conversa api.Conversa
	if err := json.Unmarshal(rec.Body.Bytes(), &conversa); err != nil {
		t.Fatalf("resposta: %v (%s)", err, rec.Body.String())
	}
	if conversa.Estado != api.ConversaEstadoEncerrada || conversa.DonoId != nil || conversa.PosseExpiraEm != nil {
		t.Fatalf("encerrada e sem dono: %s", rec.Body.String())
	}
}
