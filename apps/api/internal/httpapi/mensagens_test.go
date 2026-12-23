package httpapi

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/rafabene/avantpro-prospecta/apps/api/internal/api"
	"github.com/rafabene/avantpro-prospecta/apps/api/internal/store"
)

const (
	mensagemRecebida = "0190a000-0000-7000-8000-0000000000a1"
	mensagemNossa    = "0190a000-0000-7000-8000-0000000000a2"
	mensagemApagada  = "0190a000-0000-7000-8000-0000000000a3"
	mensagemDeMidia  = "0190a000-0000-7000-8000-0000000000a4"
)

var instanteDaThread = time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)

func lerThread(t *testing.T, corpo []byte) paginaDeMensagens {
	t.Helper()
	var pagina paginaDeMensagens
	if err := json.Unmarshal(corpo, &pagina); err != nil {
		t.Fatalf("resposta: %v (%s)", err, corpo)
	}
	return pagina
}

func threadDoTeste() []store.Mensagem {
	reagida := instanteDaThread.Add(time.Minute)
	editada := instanteDaThread.Add(3 * time.Minute)
	apagada := instanteDaThread.Add(4 * time.Minute)
	return []store.Mensagem{
		{
			ID: mensagemRecebida, Direcao: "entrada", Tipo: "text", Corpo: ptr("oi, quero saber da matrícula"),
			OcorridaEm: instanteDaThread, ReacaoEmoji: ptr("👍"), ReacaoEm: &reagida,
		},
		{
			ID: mensagemNossa, Direcao: "saida", Origem: ptr("app"), Tipo: "text", Corpo: ptr("Olá! Para qual série?"),
			Status: ptr("read"), RespondeA: ptr(mensagemRecebida), OcorridaEm: instanteDaThread.Add(2 * time.Minute),
			EditadaEm: &editada,
		},
		{
			// Linha gravada com o texto ainda lá: a resposta não pode mostrá-lo.
			ID: mensagemApagada, Direcao: "entrada", Tipo: "text", Corpo: ptr("texto que o contato apagou"),
			MidiaTipo: ptr("image"), OcorridaEm: instanteDaThread.Add(4 * time.Minute), ApagadaEm: &apagada,
		},
		{
			ID: mensagemDeMidia, Direcao: "entrada", Tipo: "voice", MidiaTipo: ptr("voice"),
			OcorridaEm: instanteDaThread.Add(5 * time.Minute),
		},
	}
}

// A thread fala o nosso vocabulário: direção, origem, tipo e status traduzidos, a reação e a
// edição como estado, a citação pelo nosso id e a mídia como marcador.
func TestThreadTraduzEMostraAlteracoesComoEstado(t *testing.T) {
	bank := bankWithRole(t, "atendente")
	bank.mensagens = threadDoTeste()
	h := routerForTest(t, nil, sessionConfig(), bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	rec := login.enviar(h, http.MethodGet, "/api/v1/conversas/"+conversaDoTeste+"/mensagens", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("esperava 200, veio %d (%s)", rec.Code, rec.Body.String())
	}
	pagina := lerThread(t, rec.Body.Bytes())
	if len(pagina.Data) != 4 || pagina.Meta.Anterior != nil || pagina.Meta.PerPage != 20 {
		t.Fatalf("a página inteira, sem anterior: %s", rec.Body.String())
	}
	if bank.conversaDaThread != conversaDoTeste || *bank.filtroDaThread != (store.MensagemFiltro{Limit: 20}) {
		t.Fatalf("sem cursor, as mais recentes da conversa: %s %+v", bank.conversaDaThread, *bank.filtroDaThread)
	}

	recebida, nossa, apagada, midia := pagina.Data[0], pagina.Data[1], pagina.Data[2], pagina.Data[3]
	if recebida.Direcao != api.Entrada || recebida.Origem != nil || recebida.Status != nil || recebida.Tipo != api.MensagemTipoTexto {
		t.Fatalf("entrada sem origem nem status: %+v", recebida)
	}
	if recebida.Reacao == nil || recebida.Reacao.Emoji != "👍" || recebida.Autor != nil {
		t.Fatalf("a reação é estado da mensagem: %+v", recebida)
	}
	if nossa.Origem == nil || *nossa.Origem != api.App || nossa.Status == nil || *nossa.Status != api.Lida {
		t.Fatalf("a saída diz a origem e a entrega: %+v", nossa)
	}
	if nossa.EditadaEm == nil || nossa.RespondeA == nil || nossa.RespondeA.String() != mensagemRecebida {
		t.Fatalf("a edição é estado, e a citação é o nosso id: %+v", nossa)
	}
	if apagada.ApagadaEm == nil || apagada.Corpo != nil || apagada.Midia != nil {
		t.Fatalf("a mensagem apagada não mostra o conteúdo: %+v", apagada)
	}
	if midia.Tipo != api.MensagemTipoAudio || midia.Midia == nil || midia.Midia.Tipo != api.MidiaDaMensagemTipoVoz || midia.Corpo != nil {
		t.Fatalf("a mídia é marcador: %+v", midia)
	}
	if strings.Contains(rec.Body.String(), "texto que o contato apagou") {
		t.Fatalf("o texto apagado saiu: %s", rec.Body.String())
	}
}

// Tipo e status que o canal inventar amanhã não quebram a thread.
func TestThreadComTipoDesconhecidoViraOutro(t *testing.T) {
	m := recursoDaMensagem(store.Mensagem{
		ID: mensagemRecebida, Direcao: "entrada", Tipo: "order", MidiaTipo: ptr("hologram"), Status: ptr("teleported"),
		OcorridaEm: instanteDaThread,
	})
	if m.Tipo != api.MensagemTipoOutro || m.Midia == nil || m.Midia.Tipo != api.MidiaDaMensagemTipoOutro || m.Status != nil {
		t.Fatalf("o desconhecido vira outro: %+v", m)
	}
}

// O cursor que sai em `meta.anterior` é o que volta em `antes`, e leva a posição inteira.
func TestThreadPaginaPeloCursorDaPaginaLida(t *testing.T) {
	bank := bankWithRole(t, "atendente")
	bank.mensagens = threadDoTeste()[2:]
	posicao := store.PosicaoNaThread{OcorridaEm: instanteDaThread.Add(4*time.Minute + 123456*time.Microsecond), ID: mensagemApagada}
	bank.mensagemAnterior = &posicao
	h := routerForTest(t, nil, sessionConfig(), bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	pagina := lerThread(t, login.enviar(h, http.MethodGet, "/api/v1/conversas/"+conversaDoTeste+"/mensagens?per_page=2", "").Body.Bytes())
	if pagina.Meta.Anterior == nil || pagina.Meta.PerPage != 2 {
		t.Fatalf("há página anterior: %+v", pagina.Meta)
	}

	rec := login.enviar(h, http.MethodGet, "/api/v1/conversas/"+conversaDoTeste+"/mensagens?per_page=2&antes="+url.QueryEscape(*pagina.Meta.Anterior), "")
	if rec.Code != http.StatusOK {
		t.Fatalf("esperava 200, veio %d (%s)", rec.Code, rec.Body.String())
	}
	antes := bank.filtroDaThread.Antes
	if antes == nil || antes.ID != posicao.ID || !antes.OcorridaEm.Equal(posicao.OcorridaEm) || bank.filtroDaThread.Limit != 2 {
		t.Fatalf("o cursor volta como a posição que saiu: %+v", *bank.filtroDaThread)
	}

	login.enviar(h, http.MethodGet, "/api/v1/conversas/"+conversaDoTeste+"/mensagens?per_page=500", "")
	if bank.filtroDaThread.Limit != 100 {
		t.Fatalf("a página tem teto: %d", bank.filtroDaThread.Limit)
	}
}

// Cursor que não é nosso, ou página que não é número, é pedido errado e não chega ao banco.
func TestThreadRecusaCursorInvalido(t *testing.T) {
	bank := bankWithRole(t, "atendente")
	h := routerForTest(t, nil, sessionConfig(), bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	for _, consulta := range []string{
		"?antes=@@@", "?antes=" + escreverCursorBruto("sem-separador"), "?antes=" + escreverCursorBruto("ontem|"+mensagemRecebida),
		"?antes=" + escreverCursorBruto(instanteDaThread.Format(time.RFC3339Nano)+"|nao-e-uuid"), "?per_page=muitas",
	} {
		rec := login.enviar(h, http.MethodGet, "/api/v1/conversas/"+conversaDoTeste+"/mensagens"+consulta, "")
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: esperava 400, veio %d (%s)", consulta, rec.Code, rec.Body.String())
		}
		assertProblemCode(t, rec, "VALIDATION_FAILED")
	}
	if bank.filtroDaThread != nil {
		t.Fatalf("o pedido errado não chega ao banco: %+v", *bank.filtroDaThread)
	}
}

// Conversa que não existe, ou id que não é uuid, é 404; a professora não vê a thread (ADR-018).
func TestThreadDeConversaInvisivel(t *testing.T) {
	bank := bankWithRole(t, "atendente")
	bank.conversaErr = store.ErrNotFound
	h := routerForTest(t, nil, sessionConfig(), bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)
	for _, id := range []string{conversaDoTeste, "nao-e-uuid"} {
		rec := login.enviar(h, http.MethodGet, "/api/v1/conversas/"+id+"/mensagens", "")
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s: esperava 404, veio %d (%s)", id, rec.Code, rec.Body.String())
		}
		assertProblemCode(t, rec, "NOT_FOUND")
	}

	professora := bankWithRole(t, "professora")
	h = routerForTest(t, nil, sessionConfig(), professora)
	login = loginAs(t, h, "dona@escola.test", testPassword)
	rec := login.enviar(h, http.MethodGet, "/api/v1/conversas/"+conversaDoTeste+"/mensagens", "")
	if rec.Code != http.StatusForbidden || professora.filtroDaThread != nil {
		t.Fatalf("a professora recebe 403 sem chegar ao banco: %d (%s)", rec.Code, rec.Body.String())
	}
}

func escreverCursorBruto(conteudo string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(conteudo))
}
