//go:build integration

package store

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

const ttlDoTeste = 2 * time.Minute

// conversaNaFila ingere a mensagem de um contato novo e devolve a conversa que ela abriu, na
// fila desde `instanteDoTeste`.
func conversaNaFila(t *testing.T, ctx context.Context, db *Postgres, telefone string) string {
	t.Helper()
	if err := db.IngerirEvento(ctx, eventoDeTexto("wamid."+telefone, telefone, "oi")); err != nil {
		t.Fatalf("ingerir: %v", err)
	}
	var id string
	if err := db.Pool.QueryRow(ctx, `
		select c.id from conversa c join contato k on k.id = c.contato_id where k.telefone = $1`, telefone).Scan(&id); err != nil {
		t.Fatalf("achar a conversa: %v", err)
	}
	return id
}

func lerConversaDoBanco(t *testing.T, ctx context.Context, db *Postgres, id string) Conversa {
	t.Helper()
	c, err := db.Conversa(ctx, id)
	if err != nil {
		t.Fatalf("ler a conversa: %v", err)
	}
	return c
}

func eventosDaAcao(t *testing.T, ctx context.Context, db *Postgres, acao string) []AuditEntry {
	t.Helper()
	eventos, _, _, err := db.ListAudit(ctx, AuditFiltro{Acao: acao, Limit: 100})
	if err != nil {
		t.Fatalf("ler a auditoria: %v", err)
	}
	return eventos
}

// O critério da ADR-005: vários atendentes assumindo a mesma conversa ao mesmo tempo, no banco
// de verdade, dão uma posse só. Os outros recebem quem ganhou, e a trilha registra um ato. A
// disputa se repete em várias conversas, porque uma rodada só pode sair em fila por acaso.
func TestAtendentesAssumindoAoMesmoTempoDaoUmaPosseSo(t *testing.T) {
	db, ctx := bancoMigrado(t)

	const atendentes, rodadas = 8, 10
	ids := make([]string, atendentes)
	for i := range ids {
		ids[i] = inserirUsuario(t, db, fmt.Sprintf("atendente%d@escola.test", i), "atendente", true)
	}
	aquecerPool(t, ctx, db, atendentes)

	for rodada := range rodadas {
		conversa := conversaNaFila(t, ctx, db, fmt.Sprintf("+55119999999%02d", rodada))

		// A largada é a mesma para todos: sem ela, as goroutines sairiam em sequência e o teste
		// provaria só que o segundo pedido vê o primeiro.
		largada := make(chan struct{})
		erros := make([]error, atendentes)
		var wg sync.WaitGroup
		for i, ator := range ids {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-largada
				_, erros[i] = db.AssumirConversa(ctx, conversa, ttlDoTeste, AuditEvent{AtorID: ator})
			}()
		}
		close(largada)
		wg.Wait()

		var vencedor string
		for i, err := range erros {
			var deOutro *PosseDeOutro
			switch {
			case err == nil:
				if vencedor != "" {
					t.Fatalf("rodada %d: duas posses, %s e %s", rodada, vencedor, ids[i])
				}
				vencedor = ids[i]
			case errors.As(err, &deOutro):
			default:
				t.Fatalf("rodada %d, atendente %d: erro inesperado: %v", rodada, i, err)
			}
		}
		if vencedor == "" {
			t.Fatalf("rodada %d: ninguém assumiu", rodada)
		}
		for i, err := range erros {
			var deOutro *PosseDeOutro
			if errors.As(err, &deOutro) && deOutro.DonoID != vencedor {
				t.Fatalf("rodada %d, atendente %d: o 409 nomeia quem ganhou (%s), veio %s", rodada, i, vencedor, deOutro.DonoID)
			}
		}
		if c := lerConversaDoBanco(t, ctx, db, conversa); c.DonoID == nil || *c.DonoID != vencedor {
			t.Fatalf("rodada %d: o dono gravado é quem ganhou: %+v", rodada, c)
		}
	}

	if eventos := eventosDaAcao(t, ctx, db, ActionConversationClaimed); len(eventos) != rodadas {
		t.Fatalf("um ato por conversa na trilha: esperava %d, vieram %d", rodadas, len(eventos))
	}
}

// aquecerPool abre as conexões antes da largada: sem isso, o primeiro pedido termina enquanto
// os outros ainda conectam, e a disputa vira fila.
func aquecerPool(t *testing.T, ctx context.Context, db *Postgres, n int) {
	t.Helper()
	conexoes := make([]*pgxpool.Conn, 0, n)
	for range min(n, int(db.Pool.Config().MaxConns)) {
		conn, err := db.Pool.Acquire(ctx)
		if err != nil {
			t.Fatalf("aquecer o pool: %v", err)
		}
		conexoes = append(conexoes, conn)
	}
	for _, conn := range conexoes {
		conn.Release()
	}
}

// Assumir tira a conversa da fila para o dono, pelo prazo da posse, e não mexe no início da
// espera: é ele que a liberação devolve.
func TestAssumirGravaDonoEPrazoEAudita(t *testing.T) {
	db, ctx := bancoMigrado(t)
	conversa := conversaNaFila(t, ctx, db, "+5511999999999")
	ana := inserirUsuario(t, db, "ana@escola.test", "atendente", true)

	antes := time.Now()
	assumida, err := db.AssumirConversa(ctx, conversa, ttlDoTeste, AuditEvent{AtorID: ana, RequestID: "req-1"})
	if err != nil {
		t.Fatalf("assumir: %v", err)
	}
	if assumida.Estado != "humano" || assumida.DonoID == nil || *assumida.DonoID != ana {
		t.Fatalf("a conversa passa a ser da Ana: %+v", assumida)
	}
	if assumida.PosseExpiraEm == nil || assumida.PosseExpiraEm.Before(antes.Add(ttlDoTeste-time.Second)) ||
		assumida.PosseExpiraEm.After(time.Now().Add(ttlDoTeste+time.Second)) {
		t.Fatalf("a posse vale o TTL: %v", assumida.PosseExpiraEm)
	}
	if assumida.AguardandoDesde == nil || !assumida.AguardandoDesde.UTC().Equal(instanteDoTeste) {
		t.Fatalf("o início da espera fica: %v", assumida.AguardandoDesde)
	}

	eventos := eventosDaAcao(t, ctx, db, ActionConversationClaimed)
	if len(eventos) != 1 || eventos[0].AtorID == nil || *eventos[0].AtorID != ana || eventos[0].Alvo != conversa {
		t.Fatalf("a trilha registra quem assumiu qual conversa: %+v", eventos)
	}
}

// Assumir de novo o que já é seu (o clique duplo, a tela reaberta) só renova: não é ato novo.
func TestDonoAssumindoDeNovoSoRenova(t *testing.T) {
	db, ctx := bancoMigrado(t)
	conversa := conversaNaFila(t, ctx, db, "+5511999999999")
	ana := inserirUsuario(t, db, "ana@escola.test", "atendente", true)

	if _, err := db.AssumirConversa(ctx, conversa, time.Second, AuditEvent{AtorID: ana}); err != nil {
		t.Fatalf("assumir: %v", err)
	}
	renovada, err := db.AssumirConversa(ctx, conversa, ttlDoTeste, AuditEvent{AtorID: ana})
	if err != nil {
		t.Fatalf("assumir de novo: %v", err)
	}
	if renovada.PosseExpiraEm.Before(time.Now().Add(ttlDoTeste - time.Second)) {
		t.Fatalf("a posse foi renovada: %v", renovada.PosseExpiraEm)
	}
	if eventos := eventosDaAcao(t, ctx, db, ActionConversationClaimed); len(eventos) != 1 {
		t.Fatalf("renovar não é ato novo na trilha: %d", len(eventos))
	}
}

// Quem respondeu pelo celular deixou a conversa humana sem dono na inbox: um atendente pode
// assumi-la — senão ela ficaria fora do alcance da inbox até encerrar.
func TestAssumirConversaRespondidaPeloApp(t *testing.T) {
	db, ctx := bancoMigrado(t)
	if err := db.IngerirEvento(ctx, ecoDeTexto("wamid.eco", "+5511999999999", "Oi!")); err != nil {
		t.Fatalf("ingerir o eco: %v", err)
	}
	var conversa string
	if err := db.Pool.QueryRow(ctx, `select id from conversa`).Scan(&conversa); err != nil {
		t.Fatalf("achar a conversa: %v", err)
	}
	ana := inserirUsuario(t, db, "ana@escola.test", "atendente", true)

	assumida, err := db.AssumirConversa(ctx, conversa, ttlDoTeste, AuditEvent{AtorID: ana})
	if err != nil {
		t.Fatalf("assumir a conversa do app: %v", err)
	}
	if assumida.DonoID == nil || *assumida.DonoID != ana {
		t.Fatalf("a conversa passa a ser da Ana: %+v", assumida)
	}

	// Ela nunca esperou na fila; ao ser liberada, passa a esperar agora.
	antes := time.Now()
	liberada, err := db.LiberarConversa(ctx, conversa, AuditEvent{AtorID: ana})
	if err != nil {
		t.Fatalf("liberar: %v", err)
	}
	if liberada.AguardandoDesde == nil || liberada.AguardandoDesde.Before(antes.Add(-time.Second)) {
		t.Fatalf("a conversa do app passa a esperar na liberação: %v", liberada.AguardandoDesde)
	}
}

// Conversa encerrada e conversa com o bot não se assumem.
func TestNaoSeAssumeConversaEncerradaNemDoBot(t *testing.T) {
	db, ctx := bancoMigrado(t)
	conversa := conversaNaFila(t, ctx, db, "+5511999999999")
	ana := inserirUsuario(t, db, "ana@escola.test", "atendente", true)

	if _, err := db.Pool.Exec(ctx, `update conversa set estado = 'bot' where id = $1`, conversa); err != nil {
		t.Fatalf("pôr no bot: %v", err)
	}
	var deOutro *PosseDeOutro
	if _, err := db.AssumirConversa(ctx, conversa, ttlDoTeste, AuditEvent{AtorID: ana}); !errors.As(err, &deOutro) || !deOutro.Bot {
		t.Fatalf("conversa do bot: esperava PosseDeOutro do bot, veio %v", err)
	}

	if _, err := db.Pool.Exec(ctx, `update conversa set estado = 'encerrada' where id = $1`, conversa); err != nil {
		t.Fatalf("encerrar: %v", err)
	}
	if _, err := db.AssumirConversa(ctx, conversa, ttlDoTeste, AuditEvent{AtorID: ana}); !errors.Is(err, ErrConversaEncerrada) {
		t.Fatalf("conversa encerrada: esperava ErrConversaEncerrada, veio %v", err)
	}
	if _, err := db.AssumirConversa(ctx, "0190a000-0000-7000-8000-0000000000aa", ttlDoTeste, AuditEvent{AtorID: ana}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("conversa inexistente: esperava ErrNotFound, veio %v", err)
	}
}

// Liberar devolve à fila com o início da espera de antes, e só o dono libera.
func TestLiberarDevolveAFilaPreservandoAEspera(t *testing.T) {
	db, ctx := bancoMigrado(t)
	conversa := conversaNaFila(t, ctx, db, "+5511999999999")
	ana := inserirUsuario(t, db, "ana@escola.test", "atendente", true)
	bia := inserirUsuario(t, db, "bia@escola.test", "atendente", true)

	if _, err := db.LiberarConversa(ctx, conversa, AuditEvent{AtorID: ana}); !errors.Is(err, ErrSemPosse) {
		t.Fatalf("liberar o que ninguém tem: esperava ErrSemPosse, veio %v", err)
	}
	if _, err := db.AssumirConversa(ctx, conversa, ttlDoTeste, AuditEvent{AtorID: ana}); err != nil {
		t.Fatalf("assumir: %v", err)
	}

	var deOutro *PosseDeOutro
	if _, err := db.LiberarConversa(ctx, conversa, AuditEvent{AtorID: bia}); !errors.As(err, &deOutro) || deOutro.DonoEmail != "ana@escola.test" {
		t.Fatalf("a Bia não libera a conversa da Ana: %v", err)
	}

	liberada, err := db.LiberarConversa(ctx, conversa, AuditEvent{AtorID: ana})
	if err != nil {
		t.Fatalf("liberar: %v", err)
	}
	if liberada.Estado != "aguardando_humano" || liberada.DonoID != nil || liberada.PosseExpiraEm != nil {
		t.Fatalf("a conversa volta à fila, sem dono: %+v", liberada)
	}
	if liberada.AguardandoDesde == nil || !liberada.AguardandoDesde.UTC().Equal(instanteDoTeste) {
		t.Fatalf("o início da espera é o de antes: %v", liberada.AguardandoDesde)
	}
	eventos := eventosDaAcao(t, ctx, db, ActionConversationReleased)
	if len(eventos) != 1 || eventos[0].AtorID == nil || *eventos[0].AtorID != ana || eventos[0].Alvo != conversa {
		t.Fatalf("a trilha registra quem liberou: %+v", eventos)
	}
}

// O heartbeat estende a posse do dono, e só dele; a de outro não se renova.
func TestHeartbeatRenovaSoAPosseDoDono(t *testing.T) {
	db, ctx := bancoMigrado(t)
	conversa := conversaNaFila(t, ctx, db, "+5511999999999")
	ana := inserirUsuario(t, db, "ana@escola.test", "atendente", true)
	bia := inserirUsuario(t, db, "bia@escola.test", "atendente", true)

	if _, err := db.RenovarPosse(ctx, conversa, ana, ttlDoTeste); !errors.Is(err, ErrSemPosse) {
		t.Fatalf("renovar o que ninguém tem: esperava ErrSemPosse, veio %v", err)
	}
	if _, err := db.AssumirConversa(ctx, conversa, time.Second, AuditEvent{AtorID: ana}); err != nil {
		t.Fatalf("assumir: %v", err)
	}

	renovada, err := db.RenovarPosse(ctx, conversa, ana, ttlDoTeste)
	if err != nil {
		t.Fatalf("renovar: %v", err)
	}
	if renovada.PosseExpiraEm.Before(time.Now().Add(ttlDoTeste - time.Second)) {
		t.Fatalf("o heartbeat estende a posse: %v", renovada.PosseExpiraEm)
	}

	var deOutro *PosseDeOutro
	if _, err := db.RenovarPosse(ctx, conversa, bia, ttlDoTeste); !errors.As(err, &deOutro) || deOutro.DonoID != ana {
		t.Fatalf("a Bia não renova a posse da Ana: %v", err)
	}
	if _, err := db.RenovarPosse(ctx, "0190a000-0000-7000-8000-0000000000aa", ana, ttlDoTeste); !errors.Is(err, ErrNotFound) {
		t.Fatalf("conversa inexistente: esperava ErrNotFound, veio %v", err)
	}
}

// Sem heartbeat além do prazo, a varredura devolve a conversa à fila com a espera de antes e
// grava a expiração sem ator, com o dono no motivo. A posse em dia fica onde está, e a tela que
// volta a mandar heartbeat descobre que a perdeu.
func TestPosseSemHeartbeatExpiraEVoltaAFila(t *testing.T) {
	db, ctx := bancoMigrado(t)
	vencida := conversaNaFila(t, ctx, db, "+5511999999999")
	emDia := conversaNaFila(t, ctx, db, "+5511888888888")
	ana := inserirUsuario(t, db, "ana@escola.test", "atendente", true)
	bia := inserirUsuario(t, db, "bia@escola.test", "atendente", true)

	if _, err := db.AssumirConversa(ctx, vencida, ttlDoTeste, AuditEvent{AtorID: ana}); err != nil {
		t.Fatalf("assumir a que vai vencer: %v", err)
	}
	if _, err := db.AssumirConversa(ctx, emDia, ttlDoTeste, AuditEvent{AtorID: bia}); err != nil {
		t.Fatalf("assumir a que fica em dia: %v", err)
	}
	// O último heartbeat da Ana foi há mais que o TTL.
	if _, err := db.Pool.Exec(ctx, `update conversa set posse_expira_em = now() - interval '1 second' where id = $1`, vencida); err != nil {
		t.Fatalf("vencer a posse: %v", err)
	}

	expiradas, err := db.ExpirarPosses(ctx)
	if err != nil {
		t.Fatalf("expirar: %v", err)
	}
	if expiradas != 1 {
		t.Fatalf("só a posse vencida expira: %d", expiradas)
	}

	c := lerConversaDoBanco(t, ctx, db, vencida)
	if c.Estado != "aguardando_humano" || c.DonoID != nil || c.PosseExpiraEm != nil {
		t.Fatalf("a conversa vencida volta à fila, sem dono: %+v", c)
	}
	if c.AguardandoDesde == nil || !c.AguardandoDesde.UTC().Equal(instanteDoTeste) {
		t.Fatalf("com o início da espera de antes: %v", c.AguardandoDesde)
	}
	if c := lerConversaDoBanco(t, ctx, db, emDia); c.DonoID == nil || *c.DonoID != bia {
		t.Fatalf("a posse em dia fica: %+v", c)
	}

	eventos := eventosDaAcao(t, ctx, db, ActionConversationClaimExpired)
	if len(eventos) != 1 || eventos[0].AtorID != nil || eventos[0].Alvo != vencida || eventos[0].Motivo != ana {
		t.Fatalf("a expiração não tem ator, e o motivo diz de quem era: %+v", eventos)
	}
	if eventos[0].MotivoEmail == nil || *eventos[0].MotivoEmail != "ana@escola.test" {
		t.Fatalf("a leitura resolve o dono para o e-mail: %+v", eventos[0])
	}

	if _, err := db.RenovarPosse(ctx, vencida, ana, ttlDoTeste); !errors.Is(err, ErrSemPosse) {
		t.Fatalf("o heartbeat depois da expiração diz que a posse acabou: %v", err)
	}
	// E a conversa está livre para outro.
	if _, err := db.AssumirConversa(ctx, vencida, ttlDoTeste, AuditEvent{AtorID: bia}); err != nil {
		t.Fatalf("a conversa expirada se assume de novo: %v", err)
	}
}

// O banco recusa posse sem prazo — ela nunca expiraria — e dono em conversa que não é humana.
func TestBancoRecusaPosseIncoerente(t *testing.T) {
	db, ctx := bancoMigrado(t)
	conversa := conversaNaFila(t, ctx, db, "+5511999999999")
	ana := inserirUsuario(t, db, "ana@escola.test", "atendente", true)

	if _, err := db.Pool.Exec(ctx, `update conversa set estado = 'humano', dono_id = $2 where id = $1`, conversa, ana); err == nil {
		t.Fatal("dono sem prazo deveria ser recusado")
	}
	if _, err := db.Pool.Exec(ctx, `
		update conversa set dono_id = $2, posse_expira_em = now() where id = $1`, conversa, ana); err == nil {
		t.Fatal("dono em conversa da fila deveria ser recusado")
	}
}

// Só o dono encerra, com a posse em dia. A encerrada sai da inbox aberta sem perder mensagem, e a
// próxima mensagem do contato abre outra conversa, na fila.
func TestEncerrarFechaAConversaEAProximaMensagemAbreOutra(t *testing.T) {
	db, ctx := bancoMigrado(t)
	conversa := conversaNaFila(t, ctx, db, "+5511999999999")
	ana := inserirUsuario(t, db, "ana@escola.test", "atendente", true)
	bia := inserirUsuario(t, db, "bia@escola.test", "atendente", true)

	if _, err := db.EncerrarConversa(ctx, conversa, AuditEvent{AtorID: ana}); !errors.Is(err, ErrSemPosse) {
		t.Fatalf("encerrar a conversa da fila: esperava ErrSemPosse, veio %v", err)
	}
	if _, err := db.AssumirConversa(ctx, conversa, ttlDoTeste, AuditEvent{AtorID: ana}); err != nil {
		t.Fatalf("assumir: %v", err)
	}
	var deOutro *PosseDeOutro
	if _, err := db.EncerrarConversa(ctx, conversa, AuditEvent{AtorID: bia}); !errors.As(err, &deOutro) || deOutro.DonoEmail != "ana@escola.test" {
		t.Fatalf("a Bia não encerra a conversa da Ana: %v", err)
	}

	encerrada, err := db.EncerrarConversa(ctx, conversa, AuditEvent{AtorID: ana, RequestID: "req-1"})
	if err != nil {
		t.Fatalf("encerrar: %v", err)
	}
	if encerrada.Estado != "encerrada" || encerrada.DonoID != nil || encerrada.PosseExpiraEm != nil || encerrada.AguardandoDesde != nil {
		t.Fatalf("encerrada, sem dono e fora da fila: %+v", encerrada)
	}
	eventos := eventosDaAcao(t, ctx, db, ActionConversationClosed)
	if len(eventos) != 1 || eventos[0].AtorID == nil || *eventos[0].AtorID != ana || eventos[0].Alvo != conversa {
		t.Fatalf("a trilha registra quem encerrou: %+v", eventos)
	}
	if _, err := db.EncerrarConversa(ctx, conversa, AuditEvent{AtorID: ana}); !errors.Is(err, ErrConversaEncerrada) {
		t.Fatalf("encerrar de novo: esperava ErrConversaEncerrada, veio %v", err)
	}
	if aberta, _, err := db.ListarConversas(ctx, ConversaFiltro{Limit: 20}); err != nil || len(aberta) != 0 {
		t.Fatalf("a encerrada sai da inbox aberta: %v %+v", err, aberta)
	}
	if n := mensagensDaConversa(t, ctx, db, conversa); n != 1 {
		t.Fatalf("encerrar não apaga mensagem: %d", n)
	}

	if err := db.IngerirEvento(ctx, eventoDeTexto("wamid.depois", "+5511999999999", "voltei")); err != nil {
		t.Fatalf("ingerir: %v", err)
	}
	fila, _, err := db.ListarConversas(ctx, ConversaFiltro{Limit: 20})
	if err != nil || len(fila) != 1 {
		t.Fatalf("a mensagem nova abre uma conversa: %v %+v", err, fila)
	}
	nova := fila[0]
	if nova.ID == conversa || nova.Estado != "aguardando_humano" || nova.AguardandoDesde == nil || nova.ContatoID != encerrada.ContatoID {
		t.Fatalf("a conversa nova é outra, do mesmo contato, na fila: %+v", nova)
	}
	if n := mensagensDaConversa(t, ctx, db, conversa); n != 1 {
		t.Fatalf("a mensagem nova não entra na encerrada: %d", n)
	}
	if velha := lerConversaDoBanco(t, ctx, db, conversa); velha.Estado != "encerrada" {
		t.Fatalf("a encerrada continua encerrada: %+v", velha)
	}
}

// A posse vencida que a varredura ainda não recolheu já não é de ninguém: não encerra.
func TestEncerrarComPosseVencidaRecusa(t *testing.T) {
	db, ctx := bancoMigrado(t)
	conversa := conversaNaFila(t, ctx, db, "+5511999999999")
	ana := inserirUsuario(t, db, "ana@escola.test", "atendente", true)
	if _, err := db.AssumirConversa(ctx, conversa, ttlDoTeste, AuditEvent{AtorID: ana}); err != nil {
		t.Fatalf("assumir: %v", err)
	}
	if _, err := db.Pool.Exec(ctx, `update conversa set posse_expira_em = now() - interval '1 second' where id = $1`, conversa); err != nil {
		t.Fatalf("vencer a posse: %v", err)
	}
	if _, err := db.EncerrarConversa(ctx, conversa, AuditEvent{AtorID: ana}); !errors.Is(err, ErrSemPosse) {
		t.Fatalf("posse vencida: esperava ErrSemPosse, veio %v", err)
	}
	if atual := lerConversaDoBanco(t, ctx, db, conversa); atual.Estado != "humano" {
		t.Fatalf("a recusa não muda nada: %+v", atual)
	}
}
