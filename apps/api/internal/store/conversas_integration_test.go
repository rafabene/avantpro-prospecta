//go:build integration

package store

import (
	"context"
	"testing"
	"time"
)

// mensagemDe ingere a mensagem do contato no instante pedido e devolve a conversa dele.
func mensagemDe(t *testing.T, ctx context.Context, db *Postgres, wamid, telefone string, em time.Time) string {
	t.Helper()
	evento := eventoDeTexto(wamid, telefone, "oi")
	evento.RecebidoEm = em
	evento.Mensagens[0].RecebidaEm = em
	if err := db.IngerirEvento(ctx, evento); err != nil {
		t.Fatalf("ingerir %s: %v", wamid, err)
	}
	var id string
	if err := db.Pool.QueryRow(ctx, `
		select c.id from conversa c join contato k on k.id = c.contato_id
		where k.telefone = $1 and c.estado <> 'encerrada'`, telefone).Scan(&id); err != nil {
		t.Fatalf("achar a conversa: %v", err)
	}
	return id
}

func idsDaFila(t *testing.T, ctx context.Context, db *Postgres, filtro ConversaFiltro) ([]string, int) {
	t.Helper()
	if filtro.Limit == 0 {
		filtro.Limit = 20
	}
	conversas, total, err := db.ListarConversas(ctx, filtro)
	if err != nil {
		t.Fatalf("listar: %v", err)
	}
	ids := make([]string, 0, len(conversas))
	for _, c := range conversas {
		ids = append(ids, c.ID)
	}
	return ids, total
}

func mesmaOrdem(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// A fila é por tempo de espera: quem chegou primeiro fica no topo, mesmo calado, e quem insiste
// não passa na frente. Depois da fila vêm as conversas com dono, da última mensagem mais recente;
// as encerradas só aparecem quando pedidas.
func TestFilaNaOrdemDeEsperaMesmoComMensagensNovas(t *testing.T) {
	db, ctx := bancoMigrado(t)
	primeira := mensagemDe(t, ctx, db, "wamid.a1", "+5511900000001", instanteDoTeste)
	segunda := mensagemDe(t, ctx, db, "wamid.b1", "+5511900000002", instanteDoTeste.Add(time.Minute))
	terceira := mensagemDe(t, ctx, db, "wamid.c1", "+5511900000003", instanteDoTeste.Add(2*time.Minute))
	atendida := mensagemDe(t, ctx, db, "wamid.d1", "+5511900000004", instanteDoTeste.Add(3*time.Minute))
	encerrada := mensagemDe(t, ctx, db, "wamid.e1", "+5511900000005", instanteDoTeste.Add(4*time.Minute))

	ana := inserirUsuario(t, db, "ana@escola.test", "atendente", true)
	if _, err := db.AssumirConversa(ctx, atendida, ttlDoTeste, AuditEvent{AtorID: ana}); err != nil {
		t.Fatalf("assumir: %v", err)
	}
	if _, err := db.Pool.Exec(ctx, `update conversa set estado = 'encerrada', aguardando_desde = null where id = $1`, encerrada); err != nil {
		t.Fatalf("encerrar: %v", err)
	}

	esperada := []string{primeira, segunda, terceira, atendida}
	if ids, total := idsDaFila(t, ctx, db, ConversaFiltro{}); !mesmaOrdem(ids, esperada) || total != 4 {
		t.Fatalf("a fila por espera, depois a atendida, sem a encerrada: %v (total %d), esperava %v", ids, total, esperada)
	}

	// A terceira e a segunda insistem; a primeira continua calada no topo.
	mensagemDe(t, ctx, db, "wamid.c2", "+5511900000003", instanteDoTeste.Add(10*time.Minute))
	mensagemDe(t, ctx, db, "wamid.b2", "+5511900000002", instanteDoTeste.Add(11*time.Minute))
	if ids, _ := idsDaFila(t, ctx, db, ConversaFiltro{}); !mesmaOrdem(ids, esperada) {
		t.Fatalf("mensagem nova não muda a posição na fila: %v, esperava %v", ids, esperada)
	}

	if ids, total := idsDaFila(t, ctx, db, ConversaFiltro{Estado: "encerrada"}); !mesmaOrdem(ids, []string{encerrada}) || total != 1 {
		t.Fatalf("a encerrada só com o filtro: %v (total %d)", ids, total)
	}
	if ids, total := idsDaFila(t, ctx, db, ConversaFiltro{Limit: 2, Offset: 2}); !mesmaOrdem(ids, esperada[2:]) || total != 4 {
		t.Fatalf("a segunda página continua a ordem: %v (total %d)", ids, total)
	}
}

// A conversa lida traz o contato, o dono e a última mensagem recebida — a que abre a janela —, e
// a entrega atrasada não faz esse relógio andar para trás.
func TestConversaTrazContatoDonoEUltimaMensagemRecebida(t *testing.T) {
	db, ctx := bancoMigrado(t)
	conversa := mensagemDe(t, ctx, db, "wamid.j1", "+5511999999999", instanteDoTeste)
	mensagemDe(t, ctx, db, "wamid.j2", "+5511999999999", instanteDoTeste.Add(3*time.Hour))
	mensagemDe(t, ctx, db, "wamid.j0", "+5511999999999", instanteDoTeste.Add(time.Hour))
	ana := inserirUsuario(t, db, "ana@escola.test", "atendente", true)
	if _, err := db.AssumirConversa(ctx, conversa, ttlDoTeste, AuditEvent{AtorID: ana}); err != nil {
		t.Fatalf("assumir: %v", err)
	}

	c := lerConversaDoBanco(t, ctx, db, conversa)
	if c.UltimaMensagemRecebidaEm == nil || !c.UltimaMensagemRecebidaEm.UTC().Equal(instanteDoTeste.Add(3*time.Hour)) {
		t.Fatalf("a última mensagem recebida é a mais recente: %v", c.UltimaMensagemRecebidaEm)
	}
	if c.Contato.ID != c.ContatoID || c.Contato.Nome != "Ana" || c.Contato.Telefone == nil || *c.Contato.Telefone != "+5511999999999" {
		t.Fatalf("o contato vem junto: %+v", c.Contato)
	}
	if c.DonoEmail == nil || *c.DonoEmail != "ana@escola.test" {
		t.Fatalf("o dono vem com o e-mail: %v", c.DonoEmail)
	}

	if _, err := db.Conversa(ctx, "0190a000-0000-7000-8000-0000000000ff"); err != ErrNotFound {
		t.Fatalf("conversa inexistente é ErrNotFound: %v", err)
	}
}
