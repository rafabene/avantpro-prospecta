//go:build integration

package store

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rafabene/avantpro-prospecta/apps/api/internal/whatsapp"
)

// canalDoTeste é o despacho: conta as chamadas e devolve o aceite com o id que o teste pede, ou
// o erro.
type canalDoTeste struct {
	chamadas atomic.Int32
	espera   time.Duration
	err      error
	id       string
}

func (c *canalDoTeste) despachar(context.Context, Conversa) (whatsapp.Comprovante, error) {
	c.chamadas.Add(1)
	time.Sleep(c.espera)
	if c.err != nil {
		return whatsapp.Comprovante{}, c.err
	}
	return whatsapp.Comprovante{InternalID: c.id, AceitoEm: instanteDoTeste.Add(time.Hour)}, nil
}

// conversaDoDono abre a conversa de um contato e a dá à Ana.
func conversaDoDono(t *testing.T, ctx context.Context, db *Postgres) (conversa, ana string) {
	t.Helper()
	conversa = conversaNaFila(t, ctx, db, "+5511999999999")
	ana = inserirUsuario(t, db, "ana@escola.test", "atendente", true)
	if _, err := db.AssumirConversa(ctx, conversa, ttlDoTeste, AuditEvent{AtorID: ana}); err != nil {
		t.Fatalf("assumir: %v", err)
	}
	return conversa, ana
}

func mensagensDaConversa(t *testing.T, ctx context.Context, db *Postgres, conversa string) int {
	t.Helper()
	var n int
	if err := db.Pool.QueryRow(ctx, `select count(*) from mensagem where conversa_id = $1`, conversa).Scan(&n); err != nil {
		t.Fatalf("contar: %v", err)
	}
	return n
}

// O envio grava autor, origem e o id do aceite; o wamid chega com a primeira entrega, que casa
// pelo id do aceite, e as seguintes casam pelo wamid.
func TestEnvioGravaAutorEOWamidChegaComAEntrega(t *testing.T) {
	db, ctx := bancoMigrado(t)
	conversa, ana := conversaDoDono(t, ctx, db)
	canal := &canalDoTeste{id: "msg_abc"}

	enviada, repetida, err := db.EnviarPelaInbox(ctx, EnvioDaInbox{ConversaID: conversa, AutorID: ana, Texto: "sexta às 18h", Chave: "k1"}, canal.despachar)
	if err != nil || repetida {
		t.Fatalf("enviar: %v (repetida %v)", err, repetida)
	}
	if enviada.Direcao != "saida" || enviada.Origem == nil || *enviada.Origem != whatsapp.OrigemAPI ||
		enviada.AutorID == nil || *enviada.AutorID != ana || enviada.AutorEmail == nil || *enviada.AutorEmail != "ana@escola.test" {
		t.Fatalf("a mensagem é nossa, da Ana: %+v", enviada)
	}
	if enviada.Status != nil || enviada.Corpo == nil || *enviada.Corpo != "sexta às 18h" || !enviada.OcorridaEm.Equal(instanteDoTeste.Add(time.Hour)) {
		t.Fatalf("sem status até a entrega, no instante do aceite: %+v", enviada)
	}

	var wamid, provedor *string
	if err := db.Pool.QueryRow(ctx, `select wamid, provedor_id from mensagem where id = $1`, enviada.ID).Scan(&wamid, &provedor); err != nil {
		t.Fatalf("ler: %v", err)
	}
	if wamid != nil || provedor == nil || *provedor != "msg_abc" {
		t.Fatalf("sem wamid, com o id do aceite: %v %v", wamid, provedor)
	}

	status := func(s whatsapp.StatusDeEnvio) {
		t.Helper()
		if err := db.IngerirEvento(ctx, whatsapp.Evento{RecebidoEm: instanteDoTeste, Statuses: []whatsapp.StatusDeEnvio{s}}); err != nil {
			t.Fatalf("status: %v", err)
		}
	}
	status(whatsapp.StatusDeEnvio{ID: "wamid.nossa", InternalID: "msg_abc", Status: whatsapp.StatusEnviado})
	status(whatsapp.StatusDeEnvio{ID: "wamid.nossa", Status: whatsapp.StatusEntregue})

	var estado *string
	if err := db.Pool.QueryRow(ctx, `select wamid, status from mensagem where id = $1`, enviada.ID).Scan(&wamid, &estado); err != nil {
		t.Fatalf("ler: %v", err)
	}
	if wamid == nil || *wamid != "wamid.nossa" || estado == nil || *estado != whatsapp.StatusEntregue {
		t.Fatalf("o wamid veio com a primeira entrega, e a seguinte casou por ele: %v %v", wamid, estado)
	}

	// O eco do nosso envio, se vier, não vira mensagem do app nem muda o dono.
	if err := db.IngerirEvento(ctx, ecoDeTexto("wamid.nossa", "+5511999999999", "sexta às 18h")); err != nil {
		t.Fatalf("eco: %v", err)
	}
	if n := mensagensDaConversa(t, ctx, db, conversa); n != 2 {
		t.Fatalf("a entrada e o envio, sem o eco: %d", n)
	}
	thread, _, err := db.ListarMensagens(ctx, conversa, MensagemFiltro{Limit: 20})
	if err != nil || len(thread) != 2 || thread[1].ID != enviada.ID || thread[1].AutorID == nil {
		t.Fatalf("a thread mostra o envio com o autor: %v %+v", err, thread)
	}
}

// A mesma chave devolve a mesma mensagem sem chamar o canal; com outro texto, é conflito. Dois
// pedidos ao mesmo tempo com a mesma chave chamam o canal uma vez só.
func TestEnvioIdempotentePelaChave(t *testing.T) {
	db, ctx := bancoMigrado(t)
	conversa, ana := conversaDoDono(t, ctx, db)
	canal := &canalDoTeste{id: "msg_1"}
	envio := EnvioDaInbox{ConversaID: conversa, AutorID: ana, Texto: "oi", Chave: "k1"}

	primeira, _, err := db.EnviarPelaInbox(ctx, envio, canal.despachar)
	if err != nil {
		t.Fatalf("enviar: %v", err)
	}
	segunda, repetida, err := db.EnviarPelaInbox(ctx, envio, canal.despachar)
	if err != nil || !repetida || segunda.ID != primeira.ID {
		t.Fatalf("a repetição devolve a mesma: %v %v %s × %s", err, repetida, segunda.ID, primeira.ID)
	}
	if canal.chamadas.Load() != 1 {
		t.Fatalf("o canal é chamado uma vez: %d", canal.chamadas.Load())
	}
	outroTexto := envio
	outroTexto.Texto = "olá"
	if _, _, err := db.EnviarPelaInbox(ctx, outroTexto, canal.despachar); !errors.Is(err, ErrConflitoDeIdempotencia) {
		t.Fatalf("a mesma chave com outro texto: esperava ErrConflitoDeIdempotencia, veio %v", err)
	}

	// O duplo clique de verdade: os dois pedidos chegam enquanto o canal ainda responde.
	aquecerPool(t, ctx, db, 4)
	lento := &canalDoTeste{id: "msg_2", espera: 300 * time.Millisecond}
	duplo := EnvioDaInbox{ConversaID: conversa, AutorID: ana, Texto: "segunda", Chave: "k2"}
	var wg sync.WaitGroup
	ids := make([]string, 2)
	erros := make([]error, 2)
	for i := range ids {
		wg.Add(1)
		go func() {
			defer wg.Done()
			m, _, err := db.EnviarPelaInbox(ctx, duplo, lento.despachar)
			ids[i], erros[i] = m.ID, err
		}()
	}
	wg.Wait()
	if erros[0] != nil || erros[1] != nil || ids[0] != ids[1] {
		t.Fatalf("os dois recebem a mesma mensagem: %v %v", ids, erros)
	}
	if lento.chamadas.Load() != 1 {
		t.Fatalf("o duplo clique chama o canal uma vez: %d", lento.chamadas.Load())
	}
	if n := mensagensDaConversa(t, ctx, db, conversa); n != 3 {
		t.Fatalf("a entrada e os dois envios: %d", n)
	}
}

// A recusa do canal não deixa nada na thread, e a mesma chave pode tentar de novo.
func TestFalhaDoCanalNaoGravaELiberaAChave(t *testing.T) {
	db, ctx := bancoMigrado(t)
	conversa, ana := conversaDoDono(t, ctx, db)
	recusa := &whatsapp.ProviderError{Status: 502, Transient: true}
	canal := &canalDoTeste{id: "msg_1", err: recusa}
	envio := EnvioDaInbox{ConversaID: conversa, AutorID: ana, Texto: "oi", Chave: "k1"}

	if _, _, err := db.EnviarPelaInbox(ctx, envio, canal.despachar); !errors.Is(err, recusa) {
		t.Fatalf("a recusa do canal volta como veio: %v", err)
	}
	if n := mensagensDaConversa(t, ctx, db, conversa); n != 1 {
		t.Fatalf("nada fica na thread: %d", n)
	}

	canal.err = nil
	if _, repetida, err := db.EnviarPelaInbox(ctx, envio, canal.despachar); err != nil || repetida {
		t.Fatalf("a mesma chave envia de novo: %v %v", err, repetida)
	}
	if canal.chamadas.Load() != 2 || mensagensDaConversa(t, ctx, db, conversa) != 2 {
		t.Fatalf("a segunda tentativa chamou o canal e gravou: %d", canal.chamadas.Load())
	}
}

// Só o dono atual, com a posse em dia, envia; o resto é recusado antes do canal.
func TestSoODonoEnvia(t *testing.T) {
	db, ctx := bancoMigrado(t)
	conversa, ana := conversaDoDono(t, ctx, db)
	bia := inserirUsuario(t, db, "bia@escola.test", "atendente", true)
	canal := &canalDoTeste{id: "msg_1"}
	enviar := func(autor string) error {
		_, _, err := db.EnviarPelaInbox(ctx, EnvioDaInbox{ConversaID: conversa, AutorID: autor, Texto: "oi", Chave: autor}, canal.despachar)
		return err
	}
	mudar := func(sql string) {
		t.Helper()
		if _, err := db.Pool.Exec(ctx, sql, conversa); err != nil {
			t.Fatalf("mudar a conversa: %v", err)
		}
	}

	var deOutro *PosseDeOutro
	if err := enviar(bia); !errors.As(err, &deOutro) || deOutro.DonoID != ana || deOutro.DonoEmail != "ana@escola.test" {
		t.Fatalf("outro atendente: esperava PosseDeOutro da Ana, veio %v", err)
	}
	mudar(`update conversa set posse_expira_em = now() - interval '1 second' where id = $1`)
	if err := enviar(ana); !errors.Is(err, ErrSemPosse) {
		t.Fatalf("posse vencida: esperava ErrSemPosse, veio %v", err)
	}
	mudar(`update conversa set estado = 'aguardando_humano', dono_id = null, posse_expira_em = null where id = $1`)
	if err := enviar(ana); !errors.Is(err, ErrSemPosse) {
		t.Fatalf("conversa na fila: esperava ErrSemPosse, veio %v", err)
	}
	mudar(`update conversa set estado = 'bot' where id = $1`)
	if err := enviar(ana); !errors.As(err, &deOutro) || !deOutro.Bot {
		t.Fatalf("conversa do bot: esperava PosseDeOutro do bot, veio %v", err)
	}
	mudar(`update conversa set estado = 'encerrada' where id = $1`)
	if err := enviar(ana); !errors.Is(err, ErrConversaEncerrada) {
		t.Fatalf("conversa encerrada: esperava ErrConversaEncerrada, veio %v", err)
	}
	if _, _, err := db.EnviarPelaInbox(ctx, EnvioDaInbox{ConversaID: "0190a000-0000-7000-8000-0000000000aa", AutorID: ana, Texto: "oi", Chave: "k"}, canal.despachar); !errors.Is(err, ErrNotFound) {
		t.Fatalf("conversa inexistente: esperava ErrNotFound, veio %v", err)
	}
	if canal.chamadas.Load() != 0 || mensagensDaConversa(t, ctx, db, conversa) != 1 {
		t.Fatalf("nenhuma recusa chama o canal nem grava: %d", canal.chamadas.Load())
	}
}

// Só o envio nosso nasce sem wamid: a entrada e o eco do app sempre o trazem.
func TestBancoExigeWamidForaDoEnvio(t *testing.T) {
	db, ctx := bancoMigrado(t)
	conversa := conversaNaFila(t, ctx, db, "+5511999999999")
	if _, err := db.Pool.Exec(ctx, `
		insert into mensagem (id, conversa_id, direcao, tipo, ocorrida_em)
		values ('0190a000-0000-7000-8000-0000000000b1', $1, 'entrada', 'text', now())`, conversa); err == nil {
		t.Fatal("entrada sem wamid deveria ser recusada")
	}
	if _, err := db.Pool.Exec(ctx, `
		insert into mensagem (id, conversa_id, direcao, origem, tipo, ocorrida_em)
		values ('0190a000-0000-7000-8000-0000000000b2', $1, 'saida', 'app', 'text', now())`, conversa); err == nil {
		t.Fatal("eco do app sem wamid deveria ser recusado")
	}
}

// O template grava o nome e a categoria, que medem o custo, e o texto preenchido; a repetição
// compara nome e variáveis, e a mesma chave com outro template ou com texto livre é conflito.
func TestEnvioDeTemplateGravaTemplateECategoria(t *testing.T) {
	db, ctx := bancoMigrado(t)
	conversa, ana := conversaDoDono(t, ctx, db)
	canal := &canalDoTeste{id: "msg_tpl"}
	envio := EnvioDaInbox{
		ConversaID: conversa, AutorID: ana, Texto: "Olá Ana, a visita de sexta continua de pé?", Chave: "k1",
		Template: &TemplateDoEnvio{Nome: "retomar_visita", Categoria: "UTILITY", Variaveis: map[string]string{"nome": "Ana", "dia": "sexta"}},
	}

	enviada, _, err := db.EnviarPelaInbox(ctx, envio, canal.despachar)
	if err != nil {
		t.Fatalf("enviar: %v", err)
	}
	if enviada.Tipo != "template" || enviada.TemplateNome == nil || *enviada.TemplateNome != "retomar_visita" ||
		enviada.TemplateCategoria == nil || *enviada.TemplateCategoria != "UTILITY" ||
		enviada.Corpo == nil || *enviada.Corpo != envio.Texto || enviada.AutorID == nil || *enviada.AutorID != ana {
		t.Fatalf("autor, template, categoria e texto: %+v", enviada)
	}

	// As variáveis em outra ordem são o mesmo pedido.
	mesmo := envio
	mesmo.Template = &TemplateDoEnvio{Nome: "retomar_visita", Categoria: "UTILITY", Variaveis: map[string]string{"dia": "sexta", "nome": "Ana"}}
	if segunda, repetida, err := db.EnviarPelaInbox(ctx, mesmo, canal.despachar); err != nil || !repetida || segunda.ID != enviada.ID {
		t.Fatalf("a repetição devolve a mesma: %v %v", err, repetida)
	}
	outraVariavel := envio
	outraVariavel.Template = &TemplateDoEnvio{Nome: "retomar_visita", Categoria: "UTILITY", Variaveis: map[string]string{"nome": "Bia", "dia": "sexta"}}
	if _, _, err := db.EnviarPelaInbox(ctx, outraVariavel, canal.despachar); !errors.Is(err, ErrConflitoDeIdempotencia) {
		t.Fatalf("a mesma chave com outra variável: esperava conflito, veio %v", err)
	}
	comoTexto := EnvioDaInbox{ConversaID: conversa, AutorID: ana, Texto: envio.Texto, Chave: "k1"}
	if _, _, err := db.EnviarPelaInbox(ctx, comoTexto, canal.despachar); !errors.Is(err, ErrConflitoDeIdempotencia) {
		t.Fatalf("a mesma chave com texto livre: esperava conflito, veio %v", err)
	}
	if canal.chamadas.Load() != 1 {
		t.Fatalf("o canal é chamado uma vez: %d", canal.chamadas.Load())
	}

	// O esquema não deixa template sem categoria nem template na entrada.
	if _, err := db.Pool.Exec(ctx, `update mensagem set template_categoria = null where id = $1`, enviada.ID); err == nil {
		t.Fatalf("template sem categoria deveria ser recusado")
	}
	if _, err := db.Pool.Exec(ctx, `update mensagem set template_nome = 'x', template_categoria = 'UTILITY' where direcao = 'entrada'`); err == nil {
		t.Fatalf("template na entrada deveria ser recusado")
	}
}
