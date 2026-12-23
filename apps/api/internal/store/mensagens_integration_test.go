//go:build integration

package store

import (
	"context"
	"testing"
	"time"

	"github.com/rafabene/avantpro-prospecta/apps/api/internal/whatsapp"
)

func paginaDaThread(t *testing.T, ctx context.Context, db *Postgres, conversa string, f MensagemFiltro) ([]Mensagem, *PosicaoNaThread) {
	t.Helper()
	mensagens, anterior, err := db.ListarMensagens(ctx, conversa, f)
	if err != nil {
		t.Fatalf("listar mensagens: %v", err)
	}
	return mensagens, anterior
}

func corpos(mensagens []Mensagem) []string {
	saida := make([]string, 0, len(mensagens))
	for _, m := range mensagens {
		if m.Corpo == nil {
			saida = append(saida, "")
			continue
		}
		saida = append(saida, *m.Corpo)
	}
	return saida
}

func alterarMensagem(t *testing.T, ctx context.Context, db *Postgres, alteracao whatsapp.AlteracaoDeMensagem) {
	t.Helper()
	if err := db.IngerirEvento(ctx, whatsapp.Evento{RecebidoEm: instanteDoTeste, Alteracoes: []whatsapp.AlteracaoDeMensagem{alteracao}}); err != nil {
		t.Fatalf("alterar: %v", err)
	}
}

// Página por cursor, do fim para trás: mensagem nova chegando entre uma página e outra não repete
// nem pula nada, e as do mesmo instante se separam pelo id sem se perder.
func TestThreadPaginaEstavelComMensagensChegando(t *testing.T) {
	db, ctx := bancoMigrado(t)
	telefone := "+5511999999999"
	textos := []struct {
		texto string
		em    time.Time
	}{
		{"m1", instanteDoTeste},
		{"m2", instanteDoTeste.Add(time.Minute)},
		{"m3", instanteDoTeste.Add(2 * time.Minute)},
		{"m4", instanteDoTeste.Add(2 * time.Minute)}, // mesmo instante da m3
		{"m5", instanteDoTeste.Add(3 * time.Minute)},
	}
	var conversa string
	for _, m := range textos {
		conversa = mensagemDe(t, ctx, db, "wamid."+m.texto, telefone, m.em)
		if _, err := db.Pool.Exec(ctx, `update mensagem set corpo = $1 where wamid = $2`, m.texto, "wamid."+m.texto); err != nil {
			t.Fatalf("corpo: %v", err)
		}
	}

	recentes, anterior := paginaDaThread(t, ctx, db, conversa, MensagemFiltro{Limit: 2})
	if got := corpos(recentes); len(got) != 2 || anterior == nil {
		t.Fatalf("a primeira página são as duas mais recentes, com anterior: %v %v", got, anterior)
	}
	vistas := corpos(recentes)

	// Chegam duas novas, depois do fim, enquanto a tela pagina para trás.
	for _, wamid := range []string{"wamid.n1", "wamid.n2"} {
		mensagemDe(t, ctx, db, wamid, telefone, instanteDoTeste.Add(10*time.Minute))
	}

	for anterior != nil {
		var pagina []Mensagem
		pagina, anterior = paginaDaThread(t, ctx, db, conversa, MensagemFiltro{Antes: anterior, Limit: 2})
		vistas = append(corpos(pagina), vistas...)
	}
	esperadas := []string{"m1", "m2", "m3", "m4", "m5"}
	if len(vistas) != len(esperadas) {
		t.Fatalf("nem repete nem pula: %v, esperava %v", vistas, esperadas)
	}
	visto := map[string]bool{}
	for i, corpo := range vistas {
		if visto[corpo] {
			t.Fatalf("%q apareceu duas vezes: %v", corpo, vistas)
		}
		visto[corpo] = true
		// m3 e m4 são do mesmo instante: a ordem entre elas é a do id, as duas aparecem.
		if (i < 2 || i > 3) && corpo != esperadas[i] {
			t.Fatalf("ordem de ocorrência: %v, esperava %v", vistas, esperadas)
		}
	}

	// As novas estão no fim, para quem recarrega a primeira página.
	if fim, _ := paginaDaThread(t, ctx, db, conversa, MensagemFiltro{Limit: 2}); !fim[1].OcorridaEm.Equal(instanteDoTeste.Add(10 * time.Minute)) {
		t.Fatalf("as recém-chegadas fecham a thread: %+v", fim)
	}
}

// Edição, exclusão e reação são estado da mensagem, e não linha nova; a apagada não guarda o
// texto antigo; a citação aponta para o id nosso.
func TestThreadMostraAlteracoesComoEstado(t *testing.T) {
	db, ctx := bancoMigrado(t)
	telefone := "+5511999999999"
	conversa := mensagemDe(t, ctx, db, "wamid.pergunta", telefone, instanteDoTeste)
	mensagemDe(t, ctx, db, "wamid.apagada", telefone, instanteDoTeste.Add(time.Minute))

	eco := ecoDeTexto("wamid.resposta", telefone, "sexta às 18h")
	eco.Ecos[0].EnviadaEm = instanteDoTeste.Add(2 * time.Minute)
	eco.Ecos[0].Responde = "wamid.pergunta"
	if err := db.IngerirEvento(ctx, eco); err != nil {
		t.Fatalf("eco: %v", err)
	}
	if err := db.IngerirEvento(ctx, whatsapp.Evento{RecebidoEm: instanteDoTeste, Statuses: []whatsapp.StatusDeEnvio{
		{ID: "wamid.resposta", Status: whatsapp.StatusLido},
	}}); err != nil {
		t.Fatalf("status: %v", err)
	}

	alterarMensagem(t, ctx, db, whatsapp.AlteracaoDeMensagem{Alvo: "wamid.resposta", Tipo: whatsapp.MensagemEditada, TipoDoConteudo: "text", Texto: "sexta às 19h", Quando: instanteDoTeste})
	alterarMensagem(t, ctx, db, whatsapp.AlteracaoDeMensagem{Alvo: "wamid.apagada", Tipo: whatsapp.MensagemExcluida, Quando: instanteDoTeste})
	alterarMensagem(t, ctx, db, whatsapp.AlteracaoDeMensagem{Alvo: "wamid.resposta", Tipo: whatsapp.MensagemReagida, Emoji: "👍", Quando: instanteDoTeste.Add(5 * time.Minute)})
	alterarMensagem(t, ctx, db, whatsapp.AlteracaoDeMensagem{Alvo: "wamid.pergunta", Tipo: whatsapp.MensagemReagida, Emoji: "❤️", Quando: instanteDoTeste.Add(5 * time.Minute)})
	alterarMensagem(t, ctx, db, whatsapp.AlteracaoDeMensagem{Alvo: "wamid.pergunta", Tipo: whatsapp.MensagemReagida, Quando: instanteDoTeste.Add(6 * time.Minute)})

	thread, anterior := paginaDaThread(t, ctx, db, conversa, MensagemFiltro{Limit: 20})
	if len(thread) != 3 || anterior != nil {
		t.Fatalf("três mensagens, sem linha nova pelas alterações: %d %v", len(thread), anterior)
	}
	pergunta, apagada, resposta := thread[0], thread[1], thread[2]

	if apagada.ApagadaEm == nil || apagada.Corpo != nil || apagada.MidiaTipo != nil {
		t.Fatalf("a apagada não guarda o texto antigo: %+v", apagada)
	}
	if resposta.Direcao != "saida" || resposta.Origem == nil || *resposta.Origem != "app" || resposta.Status == nil || *resposta.Status != "read" {
		t.Fatalf("o eco do app com a entrega: %+v", resposta)
	}
	if resposta.Corpo == nil || *resposta.Corpo != "sexta às 19h" || resposta.EditadaEm == nil {
		t.Fatalf("a edição troca o corpo e marca: %+v", resposta)
	}
	if resposta.RespondeA == nil || *resposta.RespondeA != pergunta.ID {
		t.Fatalf("a citação é o id nosso da pergunta: %v, esperava %s", resposta.RespondeA, pergunta.ID)
	}
	if resposta.ReacaoEmoji == nil || *resposta.ReacaoEmoji != "👍" || resposta.ReacaoEm == nil {
		t.Fatalf("a reação vem com a mensagem: %+v", resposta)
	}
	if pergunta.ReacaoEmoji != nil || pergunta.ReacaoEm != nil {
		t.Fatalf("a reação tirada não aparece: %+v", pergunta)
	}
}

// Conversa sem mensagem é página vazia; conversa que não existe é ErrNotFound.
func TestThreadDeConversaVaziaOuInexistente(t *testing.T) {
	db, ctx := bancoMigrado(t)
	conversa := mensagemDe(t, ctx, db, "wamid.unica", "+5511999999999", instanteDoTeste)
	if _, err := db.Pool.Exec(ctx, `delete from mensagem`); err != nil {
		t.Fatalf("esvaziar: %v", err)
	}
	if thread, anterior := paginaDaThread(t, ctx, db, conversa, MensagemFiltro{Limit: 20}); len(thread) != 0 || anterior != nil {
		t.Fatalf("sem mensagem, página vazia: %v %v", thread, anterior)
	}
	if _, _, err := db.ListarMensagens(ctx, "0190a000-0000-7000-8000-0000000000ff", MensagemFiltro{Limit: 20}); err != ErrNotFound {
		t.Fatalf("conversa inexistente é ErrNotFound: %v", err)
	}
}
