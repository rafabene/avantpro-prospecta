package httpapi

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rafabene/avantpro-prospecta/apps/api/internal/store"
)

func (f *fakeBanco) novoEvento(tipo, conversaID string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	// O id segue a identidade do Postgres: cresce com o total já criado, e a retenção que apaga o
	// começo deixa o menor sobrando longe do zero.
	f.eventos = append(f.eventos, store.Evento{ID: f.proximoID + 1, Tipo: tipo, ConversaID: idDe(conversaID)})
	f.proximoID++
}

// esquecerIniciais apaga os primeiros `n` eventos como a retenção faria: os ids que sobram começam
// mais à frente, e o `Last-Event-ID` que apontava para o começo cai no buraco.
func (f *fakeBanco) esquecerIniciais(n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if n > len(f.eventos) {
		n = len(f.eventos)
	}
	f.eventos = f.eventos[n:]
}

// idDe é o id de conversa que o evento carrega, e nulo no evento de auditoria — que não é de
// conversa nenhuma.
func idDe(conversa string) *string {
	if conversa == "" {
		return nil
	}
	return &conversa
}

// mesmoEvento compara o `data` por **valor**: o id é ponteiro, e comparar struct com ponteiro
// compara endereço, não o que ele aponta.
func mesmoEvento(dados eventoDoStream, tipo, conversa string) bool {
	if dados.Tipo != tipo {
		return false
	}
	if conversa == "" {
		return dados.ID == nil
	}
	return dados.ID != nil && *dados.ID == conversa
}

// mudarPapelDaSessao troca o papel de todas as sessões, como o banco faz ao ler o papel do usuário.
func (f *fakeBanco) mudarPapelDaSessao(papel string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for hash, s := range f.sessions {
		s.Role = papel
		f.sessions[hash] = s
	}
}

type eventoLido struct {
	id    string
	dados eventoDoStream
}

// stream é a leitura de um SSE aberto: cada bloco que traz `data` vira um evento no canal, e o
// fim da conexão fecha o canal.
type stream struct {
	resp    *http.Response
	eventos chan eventoLido
}

func abrirStream(t *testing.T, srv *httptest.Server, login credenciais, lastEventID string) *stream {
	t.Helper()
	ctx, cancelar := context.WithCancel(context.Background())
	t.Cleanup(cancelar)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/api/v1/eventos", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(login.sessao)
	if lastEventID != "" {
		req.Header.Set("Last-Event-ID", lastEventID)
	}
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatalf("abrir o stream: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		corpo, _ := io.ReadAll(resp.Body)
		t.Fatalf("esperava 200, veio %d (%s)", resp.StatusCode, corpo)
	}
	s := &stream{resp: resp, eventos: make(chan eventoLido, 512)}
	go func() {
		defer close(s.eventos)
		defer resp.Body.Close()
		leitor := bufio.NewScanner(resp.Body)
		var atual eventoLido
		var temDado bool
		for leitor.Scan() {
			linha := leitor.Text()
			switch {
			case linha == "":
				if temDado {
					s.eventos <- atual
				}
				atual, temDado = eventoLido{}, false
			case strings.HasPrefix(linha, "id: "):
				atual.id = strings.TrimPrefix(linha, "id: ")
			case strings.HasPrefix(linha, "data: "):
				if err := json.Unmarshal([]byte(strings.TrimPrefix(linha, "data: ")), &atual.dados); err != nil {
					panic(fmt.Sprintf("data que não é JSON: %q", linha))
				}
				temDado = true
			}
		}
	}()
	return s
}

func (s *stream) proximo(t *testing.T) eventoLido {
	t.Helper()
	select {
	case e, aberto := <-s.eventos:
		if !aberto {
			t.Fatal("o stream fechou antes do evento")
		}
		return e
	case <-time.After(3 * time.Second):
		t.Fatal("nenhum evento em 3s")
	}
	return eventoLido{}
}

func (s *stream) nada(t *testing.T, espera time.Duration) {
	t.Helper()
	select {
	case e, aberto := <-s.eventos:
		if aberto {
			t.Fatalf("evento que não devia chegar: %+v", e)
		}
	case <-time.After(espera):
	}
}

func servidorDeEventos(t *testing.T, papel string) (*fakeBanco, *Avisos, *httptest.Server, credenciais) {
	t.Helper()
	bank := bankWithRole(t, papel)
	avisos := NovosAvisos()
	h := NewRouter(sessionConfig(), slog.New(slog.NewTextHandler(io.Discard, nil)), bank, nil, avisos)
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return bank, avisos, srv, loginAs(t, h, "dona@escola.test", testPassword)
}

const outraConversa = "0190a000-0000-7000-8000-000000000009"

// A reconexão com `Last-Event-ID` entrega o que se perdeu, em ordem, e segue com o que chega
// depois, sem repetir nenhum.
func TestStreamComLastEventIDEntregaOsPerdidosSemDuplicar(t *testing.T) {
	bank, avisos, srv, login := servidorDeEventos(t, "atendente")
	bank.novoEvento(store.EventoConversaPosse, conversaDoTeste)
	bank.novoEvento(store.EventoConversaMensagem, conversaDoTeste)
	bank.novoEvento(store.EventoConversaEncerrada, outraConversa)

	s := abrirStream(t, srv, login, "1")
	if ct := s.resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("Content-Type: %q", ct)
	}
	if e := s.proximo(t); e.id != "2" || !mesmoEvento(e.dados, "conversa.mensagem", conversaDoTeste) {
		t.Fatalf("primeiro perdido: %+v", e)
	}
	if e := s.proximo(t); e.id != "3" || !mesmoEvento(e.dados, "conversa.encerrada", outraConversa) {
		t.Fatalf("segundo perdido: %+v", e)
	}

	bank.novoEvento(store.EventoConversaPosse, outraConversa)
	avisos.Avisar()
	if e := s.proximo(t); e.id != "4" {
		t.Fatalf("o novo vem depois dos perdidos, sem repetir: %+v", e)
	}
	avisos.Avisar()
	s.nada(t, 100*time.Millisecond)
}

// Sem `Last-Event-ID`, a conexão nova não despeja o histórico: só o que vier a partir de agora.
func TestStreamSemLastEventIDEntregaSoONovo(t *testing.T) {
	bank, avisos, srv, login := servidorDeEventos(t, "admin")
	bank.novoEvento(store.EventoConversaPosse, conversaDoTeste)
	bank.novoEvento(store.EventoConversaMensagem, conversaDoTeste)

	s := abrirStream(t, srv, login, "")
	bank.novoEvento(store.EventoConversaMensagem, outraConversa)
	avisos.Avisar()
	if e := s.proximo(t); e.id != "3" {
		t.Fatalf("só o novo: %+v", e)
	}
}

// A reconexão longa sai em lotes, sem buraco entre eles.
func TestStreamEntregaMaisDeUmLote(t *testing.T) {
	bank, _, srv, login := servidorDeEventos(t, "atendente")
	total := loteDeEventos*2 + 7
	for range total {
		bank.novoEvento(store.EventoConversaMensagem, conversaDoTeste)
	}
	s := abrirStream(t, srv, login, "0")
	for i := 1; i <= total; i++ {
		if e := s.proximo(t); e.id != fmt.Sprint(i) {
			t.Fatalf("esperava o %d, veio %+v", i, e)
		}
	}
}

// O `Last-Event-ID` à frente do banco parte do último que existe, em vez de esperar os ids o
// alcançarem.
func TestStreamComLastEventIDAFrenteDoBanco(t *testing.T) {
	bank, avisos, srv, login := servidorDeEventos(t, "atendente")
	bank.novoEvento(store.EventoConversaPosse, conversaDoTeste)

	s := abrirStream(t, srv, login, "99")
	bank.novoEvento(store.EventoConversaMensagem, conversaDoTeste)
	avisos.Avisar()
	if e := s.proximo(t); e.id != "2" {
		t.Fatalf("o próximo evento chega: %+v", e)
	}
}

// Reconectar com um `Last-Event-ID` que a retenção já apagou avisa para recarregar tudo, em vez de
// entregar só o que sobrou como se nada tivesse se perdido: é o critério da #205.
func TestStreamComLastEventIDApagadoPedeRecarga(t *testing.T) {
	bank, avisos, srv, login := servidorDeEventos(t, "atendente")
	for range 5 {
		bank.novoEvento(store.EventoConversaMensagem, conversaDoTeste)
	}
	bank.esquecerIniciais(4) // a retenção apagou os ids 1..4; sobrou o 5.

	s := abrirStream(t, srv, login, "2")
	// O aviso vem primeiro e **sem** `id`: não é um evento da sequência, e não move o cursor.
	if e := s.proximo(t); e.id != "" || e.dados != (eventoDoStream{Tipo: store.EventoRecarregar}) {
		t.Fatalf("primeiro vem o aviso de recarregar, sem id: %+v", e)
	}

	// Depois do aviso o stream segue do topo: só o que chega, sem repetir o que sobrou.
	bank.novoEvento(store.EventoConversaPosse, outraConversa)
	avisos.Avisar()
	if e := s.proximo(t); e.id != "6" || !mesmoEvento(e.dados, "conversa.posse", outraConversa) {
		t.Fatalf("depois do aviso, só o novo: %+v", e)
	}
}

// A fronteira: um `Last-Event-ID` imediatamente anterior ao menor que sobrou é contíguo — não há
// buraco, e não pede recarga.
func TestStreamComLastEventIDContiguoAoMenorNaoPedeRecarga(t *testing.T) {
	bank, _, srv, login := servidorDeEventos(t, "atendente")
	for range 5 {
		bank.novoEvento(store.EventoConversaMensagem, conversaDoTeste)
	}
	bank.esquecerIniciais(4) // menor sobrando = 5; visto 4 não perdeu nada.

	s := abrirStream(t, srv, login, "4")
	if e := s.proximo(t); e.id != "5" || !mesmoEvento(e.dados, "conversa.mensagem", conversaDoTeste) {
		t.Fatalf("visto = menor-1 entrega o menor, sem aviso: %+v", e)
	}
}

// `visto = 0` é quem ainda não viu nada, e não um buraco: não pede recarga nem com o começo do log
// já apagado.
func TestStreamComLastEventIDZeroNaoPedeRecarga(t *testing.T) {
	bank, _, srv, login := servidorDeEventos(t, "atendente")
	for range 5 {
		bank.novoEvento(store.EventoConversaMensagem, conversaDoTeste)
	}
	bank.esquecerIniciais(4)

	s := abrirStream(t, srv, login, "0")
	if e := s.proximo(t); e.id != "5" {
		t.Fatalf("zero não avisa, entrega o menor que sobrou: %+v", e)
	}
}

// Sem aviso — o LISTEN caiu —, o pulso ainda confere o banco: fica mais lento, sem perder evento.
func TestStreamSemAvisoEntregaNoPulso(t *testing.T) {
	pulsoOriginal := pulsoDoTempoReal
	pulsoDoTempoReal = 20 * time.Millisecond
	t.Cleanup(func() { pulsoDoTempoReal = pulsoOriginal })

	bank, _, srv, login := servidorDeEventos(t, "atendente")
	s := abrirStream(t, srv, login, "")
	bank.novoEvento(store.EventoConversaMensagem, conversaDoTeste)
	if e := s.proximo(t); e.id != "1" {
		t.Fatalf("o pulso entrega: %+v", e)
	}
}

// Quem perde o papel de atendimento tem o stream fechado no pulso seguinte, e não recebe mais
// evento de conversa.
func TestStreamFechaQuandoOPapelDeixaDeAtender(t *testing.T) {
	pulsoOriginal := pulsoDoTempoReal
	pulsoDoTempoReal = 20 * time.Millisecond
	t.Cleanup(func() { pulsoDoTempoReal = pulsoOriginal })

	bank, avisos, srv, login := servidorDeEventos(t, "atendente")
	s := abrirStream(t, srv, login, "")
	bank.mudarPapelDaSessao("professora")
	time.Sleep(5 * pulsoDoTempoReal)
	bank.novoEvento(store.EventoConversaMensagem, conversaDoTeste)
	avisos.Avisar()

	select {
	case e, aberto := <-s.eventos:
		if aberto {
			t.Fatalf("a professora não recebe evento de conversa: %+v", e)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("o stream continuou aberto")
	}
}

// A sessão encerrada (logout, desativação) também fecha o stream.
func TestStreamFechaQuandoASessaoAcaba(t *testing.T) {
	pulsoOriginal := pulsoDoTempoReal
	pulsoDoTempoReal = 20 * time.Millisecond
	t.Cleanup(func() { pulsoDoTempoReal = pulsoOriginal })

	bank, _, srv, login := servidorDeEventos(t, "atendente")
	s := abrirStream(t, srv, login, "")
	bank.mu.Lock()
	clear(bank.sessions)
	bank.mu.Unlock()

	select {
	case _, aberto := <-s.eventos:
		if aberto {
			t.Fatal("evento depois do fim da sessão")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("o stream continuou aberto")
	}
}

// A professora não atende conversa (ADR-018), e todo evento é de conversa: nem conecta.
func TestStreamParaProfessoraResponde403(t *testing.T) {
	bank, _, srv, login := servidorDeEventos(t, "professora")
	bank.novoEvento(store.EventoConversaMensagem, conversaDoTeste)
	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/api/v1/eventos", nil)
	req.AddCookie(login.sessao)
	req.Header.Set("Last-Event-ID", "0")
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("esperava 403, veio %d", resp.StatusCode)
	}
}

func TestStreamComLastEventIDInvalidoResponde400(t *testing.T) {
	for _, valor := range []string{"abc", "-1", "1.5"} {
		bank := bankWithRole(t, "atendente")
		h := routerForTest(t, nil, sessionConfig(), bank)
		login := loginAs(t, h, "dona@escola.test", testPassword)
		req := httptest.NewRequest(http.MethodGet, "/api/v1/eventos", nil)
		req.AddCookie(login.sessao)
		req.Header.Set("Last-Event-ID", valor)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%q: esperava 400, veio %d (%s)", valor, rec.Code, rec.Body.String())
		}
		assertProblemCode(t, rec, "VALIDATION_FAILED")
	}
}

// O evento de auditoria vai para o admin, e **sem** `id`: a trilha não é de conversa nenhuma
// (#209), e é o tipo que diz ao cliente o que recarregar.
func TestStreamEntregaAuditoriaParaOAdmin(t *testing.T) {
	bank, _, srv, login := servidorDeEventos(t, "admin")
	bank.novoEvento(store.EventoAuditoriaRegistro, "")

	s := abrirStream(t, srv, login, "0")
	if e := s.proximo(t); e.id != "1" || e.dados != (eventoDoStream{Tipo: store.EventoAuditoriaRegistro}) {
		t.Fatalf("o evento de auditoria: %+v", e)
	}
}

// A trilha é leitura do admin (ADR-018): o atendente não recebe `auditoria.registro` — mas o
// evento pulado **não** trava o cursor, e o próximo, de conversa, chega.
func TestStreamNaoEntregaAuditoriaParaOAtendente(t *testing.T) {
	bank, avisos, srv, login := servidorDeEventos(t, "atendente")
	bank.novoEvento(store.EventoAuditoriaRegistro, "")
	bank.novoEvento(store.EventoConversaMensagem, conversaDoTeste)

	s := abrirStream(t, srv, login, "0")
	if e := s.proximo(t); e.id != "2" || !mesmoEvento(e.dados, "conversa.mensagem", conversaDoTeste) {
		t.Fatalf("o atendente recebe só o de conversa: %+v", e)
	}
	avisos.Avisar()
	s.nada(t, 100*time.Millisecond)
}

// O alerta de SLA estourado é do admin (F0.7): o atendente não o recebe — o estouro é alerta do
// administrativo —, mas o cursor anda, e o próximo evento, de conversa, chega.
func TestStreamDoAlertaDeSLASoParaOAdmin(t *testing.T) {
	bank, _, srv, login := servidorDeEventos(t, "admin")
	bank.novoEvento(store.EventoConversaSLAEstourando, conversaDoTeste)

	s := abrirStream(t, srv, login, "0")
	if e := s.proximo(t); e.id != "1" || !mesmoEvento(e.dados, store.EventoConversaSLAEstourando, conversaDoTeste) {
		t.Fatalf("o admin recebe o alerta de SLA: %+v", e)
	}

	bankAtendente, avisos, srvAtendente, loginAtendente := servidorDeEventos(t, "atendente")
	bankAtendente.novoEvento(store.EventoConversaSLAEstourando, conversaDoTeste)
	bankAtendente.novoEvento(store.EventoConversaMensagem, conversaDoTeste)
	sAtendente := abrirStream(t, srvAtendente, loginAtendente, "0")
	if e := sAtendente.proximo(t); e.id != "2" || !mesmoEvento(e.dados, "conversa.mensagem", conversaDoTeste) {
		t.Fatalf("o atendente recebe só o de conversa: %+v", e)
	}
	avisos.Avisar()
	sAtendente.nada(t, 100*time.Millisecond)
}

// O admin também recebe o evento de conversa: a trilha é a mais, e não a única.
func TestStreamEntregaConversaEAuditoriaParaOAdmin(t *testing.T) {
	bank, _, srv, login := servidorDeEventos(t, "admin")
	bank.novoEvento(store.EventoConversaMensagem, conversaDoTeste)
	bank.novoEvento(store.EventoAuditoriaRegistro, "")

	s := abrirStream(t, srv, login, "0")
	if e := s.proximo(t); e.dados.Tipo != "conversa.mensagem" {
		t.Fatalf("primeiro: %+v", e)
	}
	if e := s.proximo(t); e.dados.Tipo != store.EventoAuditoriaRegistro {
		t.Fatalf("segundo: %+v", e)
	}
}

// Falha do banco antes de abrir o stream é 500 legível, e não um stream vazio.
func TestStreamComOBancoForaResponde500(t *testing.T) {
	bank := bankWithRole(t, "atendente")
	bank.eventosErr = errors.New("banco fora")
	h := routerForTest(t, nil, sessionConfig(), bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/eventos", nil)
	req.AddCookie(login.sessao)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("esperava 500, veio %d (%s)", rec.Code, rec.Body.String())
	}
}
