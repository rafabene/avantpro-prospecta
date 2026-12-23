package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"testing"
	"time"

	"github.com/rafabene/avantpro-prospecta/apps/api/internal/api"
	"github.com/rafabene/avantpro-prospecta/apps/api/internal/store"
	"github.com/rafabene/avantpro-prospecta/apps/api/internal/whatsapp"
)

// janelaDeTeste é o canal: devolve a janela ou o erro que o teste pede, e guarda o destino.
type janelaDeTeste struct {
	janela      whatsapp.Janela
	err         error
	semJanela   bool
	destino     whatsapp.Destino
	ultima      time.Time
	consultadas int
}

func (j *janelaDeTeste) JanelaAberta(_ context.Context, destino whatsapp.Destino, ultima time.Time) (whatsapp.Janela, error) {
	j.consultadas++
	j.destino, j.ultima = destino, ultima
	return j.janela, j.err
}

func (j *janelaDeTeste) Capabilities(context.Context) (whatsapp.Capabilities, error) {
	return whatsapp.Capabilities{Janela: !j.semJanela, Templates: true}, nil
}

func routerComCanal(t *testing.T, bank *fakeBanco, janela ConsultaDeJanela) http.Handler {
	t.Helper()
	return NewRouter(sessionConfig(), slog.New(slog.NewTextHandler(io.Discard, nil)), bank, &Canal{Janela: janela}, nil)
}

func lerDetalhe(t *testing.T, rec interface{ Bytes() []byte }) api.ConversaDetalhe {
	t.Helper()
	var detalhe api.ConversaDetalhe
	if err := json.Unmarshal(rec.Bytes(), &detalhe); err != nil {
		t.Fatalf("resposta: %v (%s)", err, rec.Bytes())
	}
	return detalhe
}

// A lista nomeia o contato e o dono sem outra chamada, e pede ao banco a inbox aberta: sem
// filtro de estado, na primeira página.
func TestListaDeConversasNomeiaContatoEDono(t *testing.T) {
	bank := bankWithRole(t, "atendente")
	bank.fila = []store.Conversa{conversaComDono(bank.user.ID)}
	h := routerForTest(t, nil, sessionConfig(), bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	rec := login.enviar(h, http.MethodGet, "/api/v1/conversas", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("esperava 200, veio %d (%s)", rec.Code, rec.Body.String())
	}
	var resposta listaResposta[api.Conversa]
	if err := json.Unmarshal(rec.Body.Bytes(), &resposta); err != nil {
		t.Fatalf("resposta: %v", err)
	}
	if len(resposta.Data) != 1 || resposta.Meta.Total != 1 {
		t.Fatalf("uma conversa na página: %s", rec.Body.String())
	}
	c := resposta.Data[0]
	if c.Contato.Nome != "Maria" || c.Contato.Telefone == nil || *c.Contato.Telefone != "+5511999999999" {
		t.Fatalf("o contato vem nomeado: %+v", c.Contato)
	}
	if c.Dono == nil || string(c.Dono.Email) != "dona@escola.test" {
		t.Fatalf("o dono vem com o e-mail: %s", rec.Body.String())
	}
	if *bank.filtroDaFila != (store.ConversaFiltro{Limit: 20}) {
		t.Fatalf("sem filtro, a inbox aberta na primeira página: %+v", *bank.filtroDaFila)
	}

	login.enviar(h, http.MethodGet, "/api/v1/conversas?estado=encerrada&page=2&per_page=10", "")
	if *bank.filtroDaFila != (store.ConversaFiltro{Estado: "encerrada", Limit: 10, Offset: 10}) {
		t.Fatalf("o filtro de estado e a página chegam ao banco: %+v", *bank.filtroDaFila)
	}
}

// Estado fora do enum e página que não é número são pedido errado, não erro do servidor.
func TestListaDeConversasRecusaFiltroInvalido(t *testing.T) {
	bank := bankWithRole(t, "atendente")
	h := routerForTest(t, nil, sessionConfig(), bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	for _, consulta := range []string{"?estado=fechada", "?page=um"} {
		rec := login.enviar(h, http.MethodGet, "/api/v1/conversas"+consulta, "")
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: esperava 400, veio %d (%s)", consulta, rec.Code, rec.Body.String())
		}
		assertProblemCode(t, rec, "VALIDATION_FAILED")
	}
	if bank.filtroDaFila != nil {
		t.Fatalf("filtro inválido não chega ao banco: %+v", *bank.filtroDaFila)
	}
}

// A professora não vê inbox (ADR-018): lista e detalhe respondem 403.
func TestLeituraDeConversasSemPapelDeAtendimentoResponde403(t *testing.T) {
	for _, caminho := range []string{"/api/v1/conversas", "/api/v1/conversas/" + conversaDoTeste} {
		bank := bankWithRole(t, "professora")
		h := routerForTest(t, nil, sessionConfig(), bank)
		login := loginAs(t, h, "dona@escola.test", testPassword)

		rec := login.enviar(h, http.MethodGet, caminho, "")
		if rec.Code != http.StatusForbidden {
			t.Fatalf("%s: esperava 403, veio %d (%s)", caminho, rec.Code, rec.Body.String())
		}
		if bank.filtroDaFila != nil || bank.chamadaPosse.acao != "" {
			t.Fatalf("%s: a recusa não chega ao banco", caminho)
		}
	}
}

// Conversa que não existe, ou id que não é uuid, é 404.
func TestDetalheDeConversaInexistenteResponde404(t *testing.T) {
	bank := bankWithRole(t, "atendente")
	bank.conversaErr = store.ErrNotFound
	h := routerForTest(t, nil, sessionConfig(), bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	for _, id := range []string{conversaDoTeste, "nao-e-uuid"} {
		rec := login.enviar(h, http.MethodGet, "/api/v1/conversas/"+id, "")
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s: esperava 404, veio %d (%s)", id, rec.Code, rec.Body.String())
		}
		assertProblemCode(t, rec, "NOT_FOUND")
	}
}

// Sem canal ligado, a janela é a regra local: 24 horas desde a última mensagem recebida, e
// fechada quando o contato nunca falou.
func TestDetalheSemCanalUsaAUltimaMensagemRecebida(t *testing.T) {
	bank := bankWithRole(t, "atendente")
	recebida := time.Now().Add(-time.Hour).UTC().Truncate(time.Second)
	bank.conversa = conversaComDono(bank.user.ID)
	bank.conversa.UltimaMensagemRecebidaEm = &recebida
	h := routerForTest(t, nil, sessionConfig(), bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	rec := login.enviar(h, http.MethodGet, "/api/v1/conversas/"+conversaDoTeste, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("esperava 200, veio %d (%s)", rec.Code, rec.Body.String())
	}
	detalhe := lerDetalhe(t, rec.Body)
	if !detalhe.JanelaAberta || detalhe.JanelaExpiraEm == nil || !detalhe.JanelaExpiraEm.Equal(recebida.Add(24*time.Hour)) {
		t.Fatalf("a janela bate com a última mensagem recebida: %s", rec.Body.String())
	}
	if detalhe.UltimaMensagemEm == nil || !detalhe.UltimaMensagemEm.Equal(recebida) || detalhe.Dono == nil {
		t.Fatalf("o detalhe traz a conversa inteira: %s", rec.Body.String())
	}

	bank.conversa.UltimaMensagemRecebidaEm = nil
	detalhe = lerDetalhe(t, login.enviar(h, http.MethodGet, "/api/v1/conversas/"+conversaDoTeste, "").Body)
	if detalhe.JanelaAberta || detalhe.JanelaExpiraEm != nil {
		t.Fatalf("sem mensagem recebida, a janela está fechada: %+v", detalhe)
	}
}

// Com canal ligado, a janela é a dele, perguntada pelo endereço do contato e com a última
// mensagem recebida para o fallback.
func TestDetalheComCanalUsaAJanelaDoCanal(t *testing.T) {
	bank := bankWithRole(t, "atendente")
	recebida := time.Now().Add(-30 * time.Hour).UTC().Truncate(time.Second)
	bank.conversa = conversaComDono(bank.user.ID)
	bank.conversa.UltimaMensagemRecebidaEm = &recebida
	expira := time.Now().Add(2 * time.Hour).UTC().Truncate(time.Second)
	canal := &janelaDeTeste{janela: whatsapp.Janela{Aberta: true, Expira: expira, DoProvedor: true}}
	h := routerComCanal(t, bank, canal)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	detalhe := lerDetalhe(t, login.enviar(h, http.MethodGet, "/api/v1/conversas/"+conversaDoTeste, "").Body)
	if !detalhe.JanelaAberta || detalhe.JanelaExpiraEm == nil || !detalhe.JanelaExpiraEm.Equal(expira) {
		t.Fatalf("a janela é a do canal, e não a regra local: %+v", detalhe)
	}
	if canal.destino.Telefone != "+5511999999999" || !canal.ultima.Equal(recebida) {
		t.Fatalf("o canal é consultado pelo contato, com a última entrada: %+v %v", canal.destino, canal.ultima)
	}
}

// A recusa do canal não derruba o detalhe: vale a regra local.
func TestDetalheComCanalRecusandoCaiNaRegraLocal(t *testing.T) {
	bank := bankWithRole(t, "atendente")
	recebida := time.Now().Add(-time.Hour).UTC().Truncate(time.Second)
	bank.conversa = conversaComDono(bank.user.ID)
	bank.conversa.UltimaMensagemRecebidaEm = &recebida
	canal := &janelaDeTeste{err: &whatsapp.ProviderError{Status: 401, Codigo: "UNAUTHORIZED"}}
	h := routerComCanal(t, bank, canal)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	rec := login.enviar(h, http.MethodGet, "/api/v1/conversas/"+conversaDoTeste, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("esperava 200, veio %d (%s)", rec.Code, rec.Body.String())
	}
	detalhe := lerDetalhe(t, rec.Body)
	if !detalhe.JanelaAberta || !detalhe.JanelaExpiraEm.Equal(recebida.Add(24*time.Hour)) || canal.consultadas != 1 {
		t.Fatalf("a recusa cai na regra local: %+v", detalhe)
	}
}

// Canal que não aplica janela a declara: o texto livre vale sempre, sem prazo a contar.
func TestDetalheComCanalSemJanelaFicaAberta(t *testing.T) {
	bank := bankWithRole(t, "atendente")
	bank.conversa = conversaComDono(bank.user.ID)
	canal := &janelaDeTeste{semJanela: true, err: errors.New("não deveria ser consultado")}
	h := routerComCanal(t, bank, canal)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	detalhe := lerDetalhe(t, login.enviar(h, http.MethodGet, "/api/v1/conversas/"+conversaDoTeste, "").Body)
	if !detalhe.JanelaAberta || detalhe.JanelaExpiraEm != nil || canal.consultadas != 0 {
		t.Fatalf("sem janela no canal, o texto livre vale sempre: %+v", detalhe)
	}
}
