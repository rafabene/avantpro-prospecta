package httpapi

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/rafabene/avantpro-prospecta/apps/api/internal/api"
	"github.com/rafabene/avantpro-prospecta/apps/api/internal/store"
)

const contatoDaPendencia = "0190a000-0000-7000-8000-0000000000c2"

// pendenciaDaFila monta o item derivado que o fake devolve: uma conversa na fila, entrou no
// instante dado, com a espera útil que o teste escolher.
func pendenciaDaFila(id string, desde time.Time, espera time.Duration) store.Pendencia {
	return store.Pendencia{
		Conversa: store.Conversa{
			ID: id, ContatoID: contatoDaPendencia, Estado: "aguardando_humano",
			Contato:         store.ContatoDaConversa{ID: contatoDaPendencia, Nome: "Ana", Telefone: ptr("+5511999999999")},
			AguardandoDesde: &desde,
		},
		Tipo:       store.TipoSLAEstourando,
		EsperaUtil: espera,
	}
}

// A lista diz o tipo, a ação que resolve e o texto, aponta a conversa e a espera útil — o que a
// tela do #87 mostra sem outra chamada.
func TestListaDePendenciasTraduzOItem(t *testing.T) {
	bank := bankWithRole(t, "atendente")
	bank.pendencias = []store.Pendencia{pendenciaDaFila(conversaDoTeste, time.Date(2026, 3, 9, 9, 0, 0, 0, fusoDaEscola), 34*time.Minute)}
	h := routerForTest(t, nil, sessionConfig(), bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	rec := login.enviar(h, http.MethodGet, "/api/v1/pendencias", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("esperava 200, veio %d (%s)", rec.Code, rec.Body.String())
	}
	var resposta paginaPorChaveResposta[api.Pendencia]
	if err := json.Unmarshal(rec.Body.Bytes(), &resposta); err != nil {
		t.Fatalf("resposta deveria ser lista de pendências: %v (%s)", err, rec.Body.String())
	}
	if len(resposta.Data) != 1 || resposta.Meta.Total != 1 {
		t.Fatalf("uma pendência na página: %s", rec.Body.String())
	}

	p := resposta.Data[0]
	if p.Tipo != store.TipoSLAEstourando || p.Acao != "assumir" || p.OQueFazer != "Assumir a conversa" {
		t.Fatalf("o tipo e a ação que resolve vêm ditos: %+v", p)
	}
	if p.Id != store.TipoSLAEstourando+":"+conversaDoTeste {
		t.Fatalf("o id é derivado do tipo e da conversa: %q", p.Id)
	}
	if p.EsperaUtilSegundos != 34*60 {
		t.Fatalf("a espera útil em segundos: %d", p.EsperaUtilSegundos)
	}
	if p.Conversa.Id.String() != conversaDoTeste || p.Conversa.Contato.Nome != "Ana" {
		t.Fatalf("a conversa que resolve vem junto: %+v", p.Conversa)
	}
	if resposta.Meta.Proximo != nil {
		t.Fatalf("sem mais páginas, o proximo é nulo: %s", rec.Body.String())
	}
	if resposta.Meta.PerPage != paginaPadrao {
		t.Fatalf("per_page padrão deveria ser %d, veio %d", paginaPadrao, resposta.Meta.PerPage)
	}
}

// A espera útil mede no fuso da escola: o handler entrega ao store o `SCHOOL_TIMEZONE`, e não o
// fuso da máquina (ADR-005).
func TestListaDePendenciasUsaOFusoDaEscola(t *testing.T) {
	bank := bankWithRole(t, "atendente")
	cfg := sessionConfig()
	h := routerForTest(t, nil, cfg, bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	if rec := login.enviar(h, http.MethodGet, "/api/v1/pendencias", ""); rec.Code != http.StatusOK {
		t.Fatalf("esperava 200, veio %d (%s)", rec.Code, rec.Body.String())
	}
	if bank.fusoDePendencias != cfg.SchoolTimezone {
		t.Fatalf("o store espera medir no fuso da escola: %v", bank.fusoDePendencias)
	}
	if !bank.filtroDePendencias.Agora.After(time.Now().Add(-time.Minute)) {
		t.Fatalf("o filtro carrega o agora: %v", bank.filtroDePendencias.Agora)
	}
}

// O cursor vai e volta: o `meta.proximo` de uma página vira o `apos` da seguinte e é decodificado
// para a posição da fila, como nas outras listas por chave (#213).
func TestListaDePendenciasDevolveEDevolveOCursor(t *testing.T) {
	bank := bankWithRole(t, "atendente")
	desde := time.Date(2026, 3, 9, 9, 0, 0, 0, fusoDaEscola)
	bank.pendencias = []store.Pendencia{pendenciaDaFila(conversaDoTeste, desde, 30*time.Minute)}
	bank.pendenciasProximo = &store.PosicaoNaFila{AguardandoDesde: desde, ID: conversaDoTeste}
	h := routerForTest(t, nil, sessionConfig(), bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	rec := login.enviar(h, http.MethodGet, "/api/v1/pendencias", "")
	var resposta paginaPorChaveResposta[api.Pendencia]
	if err := json.Unmarshal(rec.Body.Bytes(), &resposta); err != nil {
		t.Fatalf("resposta: %v", err)
	}
	if resposta.Meta.Proximo == nil {
		t.Fatalf("havendo mais, o proximo é o cursor: %s", rec.Body.String())
	}

	rec = login.enviar(h, http.MethodGet, "/api/v1/pendencias?apos="+*resposta.Meta.Proximo, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("esperava 200, veio %d (%s)", rec.Code, rec.Body.String())
	}
	apos := bank.filtroDePendencias.Apos
	if apos == nil || apos.ID != conversaDoTeste || !apos.AguardandoDesde.Equal(desde) {
		t.Fatalf("o cursor volta à posição da fila: %+v", apos)
	}
}

func TestListaDePendenciasRecusaCursorInvalido(t *testing.T) {
	bank := bankWithRole(t, "atendente")
	h := routerForTest(t, nil, sessionConfig(), bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	rec := login.enviar(h, http.MethodGet, "/api/v1/pendencias?apos=nao-e-cursor", "")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("esperava 400, veio %d (%s)", rec.Code, rec.Body.String())
	}
	assertProblemCode(t, rec, "VALIDATION_FAILED")
}

// Ver o que o sistema espera de alguém é de quem atende: a professora não alcança.
func TestListaDePendenciasEhDeQuemAtende(t *testing.T) {
	bank := bankWithRole(t, "professora")
	h := routerForTest(t, nil, sessionConfig(), bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	rec := login.enviar(h, http.MethodGet, "/api/v1/pendencias", "")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("professora deveria receber 403, veio %d (%s)", rec.Code, rec.Body.String())
	}
}

// Pendência não é tarefa: não existe rota de escrita. O caminho não está declarado com verbo de
// mutação, e um POST não acha handler.
func TestNaoExisteRotaDeEscritaDePendencia(t *testing.T) {
	for _, r := range tabelaDeTeste(t) {
		if r.caminho == "/api/v1/pendencias" && r.metodo != http.MethodGet {
			t.Fatalf("pendência só se lê: %s %s", r.metodo, r.caminho)
		}
	}

	bank := bankWithRole(t, "atendente")
	h := routerForTest(t, nil, sessionConfig(), bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)
	rec := login.enviar(h, http.MethodPost, "/api/v1/pendencias", "{}")
	if rec.Code == http.StatusOK || rec.Code == http.StatusCreated || rec.Code == http.StatusNoContent {
		t.Fatalf("não pode existir escrita de pendência, veio %d (%s)", rec.Code, rec.Body.String())
	}
	if bank.filtroDePendencias != nil {
		t.Fatal("o POST não pode alcançar o handler de leitura de pendências")
	}
}
