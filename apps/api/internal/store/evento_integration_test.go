//go:build integration

package store

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/rafabene/avantpro-prospecta/apps/api/internal/whatsapp"
)

// eventosNovos devolve os eventos depois de `depois` e o novo cursor.
func eventosNovos(t *testing.T, ctx context.Context, db *Postgres, depois *int64) []Evento {
	t.Helper()
	lidos, err := db.EventosDepois(ctx, *depois, 1000)
	if err != nil {
		t.Fatalf("ler eventos: %v", err)
	}
	if len(lidos) > 0 {
		*depois = lidos[len(lidos)-1].ID
	}
	return lidos
}

func exigirEventos(t *testing.T, ctx context.Context, db *Postgres, depois *int64, passo string, esperados ...Evento) {
	t.Helper()
	lidos := eventosNovos(t, ctx, db, depois)
	if len(lidos) != len(esperados) {
		t.Fatalf("%s: esperava %d eventos, vieram %+v", passo, len(esperados), lidos)
	}
	for i, e := range esperados {
		if lidos[i].Tipo != e.Tipo || !mesmaConversa(lidos[i].ConversaID, e.ConversaID) {
			t.Fatalf("%s: evento %d, esperava %+v, veio %+v", passo, i, e, lidos[i])
		}
	}
}

// mesmaConversa compara o id por **valor**: o campo é ponteiro, e comparar o struct inteiro
// compararia o endereço, não o que ele aponta.
func mesmaConversa(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// auditoria() é o evento que **toda** linha da trilha gera (#209): sem conversa, ele só diz o tipo.
func auditoria() Evento { return Evento{Tipo: EventoAuditoriaRegistro} }

// Mensagem recebida, posse e encerramento geram evento, e só quando algo muda: entrega repetida,
// status que não anda e heartbeat não avisam ninguém.
func TestAcoesDaInboxGeramEventos(t *testing.T) {
	db, ctx := bancoMigrado(t)
	var cursor int64

	conversa := conversaNaFila(t, ctx, db, "+5511999999999")
	exigirEventos(t, ctx, db, &cursor, "mensagem recebida", Evento{Tipo: EventoConversaMensagem, ConversaID: &conversa})
	if err := db.IngerirEvento(ctx, eventoDeTexto("wamid.+5511999999999", "+5511999999999", "oi")); err != nil {
		t.Fatalf("ingerir de novo: %v", err)
	}
	exigirEventos(t, ctx, db, &cursor, "entrega repetida")

	ana := inserirUsuario(t, db, "ana@escola.test", "atendente", true)
	if _, err := db.AssumirConversa(ctx, conversa, ttlDoTeste, AuditEvent{AtorID: ana}); err != nil {
		t.Fatalf("assumir: %v", err)
	}
	exigirEventos(t, ctx, db, &cursor, "assumir", auditoria(), Evento{Tipo: EventoConversaPosse, ConversaID: &conversa})
	if _, err := db.AssumirConversa(ctx, conversa, ttlDoTeste, AuditEvent{AtorID: ana}); err != nil {
		t.Fatalf("assumir de novo: %v", err)
	}
	if _, err := db.RenovarPosse(ctx, conversa, ana, ttlDoTeste); err != nil {
		t.Fatalf("renovar: %v", err)
	}
	exigirEventos(t, ctx, db, &cursor, "renovar")

	canal := &canalDoTeste{id: "msg_1"}
	if _, _, err := db.EnviarPelaInbox(ctx, EnvioDaInbox{ConversaID: conversa, AutorID: ana, Texto: "olá", Chave: "k1"}, canal.despachar); err != nil {
		t.Fatalf("enviar: %v", err)
	}
	exigirEventos(t, ctx, db, &cursor, "envio", Evento{Tipo: EventoConversaMensagem, ConversaID: &conversa})

	status := func(s whatsapp.StatusDeEnvio) {
		t.Helper()
		if err := db.IngerirEvento(ctx, whatsapp.Evento{RecebidoEm: instanteDoTeste, Statuses: []whatsapp.StatusDeEnvio{s}}); err != nil {
			t.Fatalf("status: %v", err)
		}
	}
	status(whatsapp.StatusDeEnvio{ID: "wamid.nossa", InternalID: "msg_1", Status: whatsapp.StatusEntregue})
	exigirEventos(t, ctx, db, &cursor, "entregue", Evento{Tipo: EventoConversaMensagem, ConversaID: &conversa})
	status(whatsapp.StatusDeEnvio{ID: "wamid.nossa", Status: whatsapp.StatusEnviado})
	exigirEventos(t, ctx, db, &cursor, "status que volta")

	if _, err := db.LiberarConversa(ctx, conversa, AuditEvent{AtorID: ana}); err != nil {
		t.Fatalf("liberar: %v", err)
	}
	exigirEventos(t, ctx, db, &cursor, "liberar", auditoria(), Evento{Tipo: EventoConversaPosse, ConversaID: &conversa})

	if _, err := db.AssumirConversa(ctx, conversa, ttlDoTeste, AuditEvent{AtorID: ana}); err != nil {
		t.Fatalf("assumir: %v", err)
	}
	if _, err := db.Pool.Exec(ctx, `update conversa set posse_expira_em = now() - interval '1 second' where id = $1`, conversa); err != nil {
		t.Fatalf("vencer a posse: %v", err)
	}
	if n, err := db.ExpirarPosses(ctx); err != nil || n != 1 {
		t.Fatalf("expirar: %d %v", n, err)
	}
	exigirEventos(t, ctx, db, &cursor, "assumir e expirar",
		auditoria(), Evento{Tipo: EventoConversaPosse, ConversaID: &conversa},
		auditoria(), Evento{Tipo: EventoConversaPosse, ConversaID: &conversa})

	if _, err := db.AssumirConversa(ctx, conversa, ttlDoTeste, AuditEvent{AtorID: ana}); err != nil {
		t.Fatalf("assumir: %v", err)
	}
	if _, err := db.EncerrarConversa(ctx, conversa, AuditEvent{AtorID: ana}); err != nil {
		t.Fatalf("encerrar: %v", err)
	}
	exigirEventos(t, ctx, db, &cursor, "assumir e encerrar",
		auditoria(), Evento{Tipo: EventoConversaPosse, ConversaID: &conversa},
		auditoria(), Evento{Tipo: EventoConversaEncerrada, ConversaID: &conversa})

	// A recusa não muda nada, e não avisa.
	if _, err := db.EncerrarConversa(ctx, conversa, AuditEvent{AtorID: ana}); err == nil {
		t.Fatal("encerrar de novo devia recusar")
	}
	exigirEventos(t, ctx, db, &cursor, "recusa")
}

// Várias mensagens da mesma conversa na mesma entrega são um aviso só: o cliente busca a thread
// inteira de qualquer forma.
func TestEntregaComVariasMensagensDaMesmaConversaAvisaUmaVez(t *testing.T) {
	db, ctx := bancoMigrado(t)
	um := eventoDeTexto("wamid.1", "+5511999999999", "oi")
	dois := eventoDeTexto("wamid.2", "+5511999999999", "tudo bem?")
	um.Mensagens = append(um.Mensagens, dois.Mensagens...)
	if err := db.IngerirEvento(ctx, um); err != nil {
		t.Fatalf("ingerir: %v", err)
	}
	var cursor int64
	if lidos := eventosNovos(t, ctx, db, &cursor); len(lidos) != 1 {
		t.Fatalf("um aviso só: %+v", lidos)
	}
}

// O critério do Last-Event-ID depende disto: o id que fica visível depois de outro não pode ser
// menor que ele, senão o leitor que já passou do maior nunca vê o menor. A transação A grava o
// evento e demora a commitar; a B grava depois e commita na hora; o leitor lê no meio. Com a
// serialização, a B espera a A, e o leitor vê os dois em ordem.
func TestCursorNaoPulaEventoQueCommitaDepois(t *testing.T) {
	db, ctx := bancoMigrado(t)
	conversa := conversaNaFila(t, ctx, db, "+5511999999999")
	var cursor int64
	eventosNovos(t, ctx, db, &cursor)
	inicio := cursor

	gravar := func(depoisDeGravar func()) error {
		tx, err := db.Pool.Begin(ctx)
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback(ctx) }()
		if err := registrarEvento(ctx, tx, EventoConversaPosse, conversa); err != nil {
			return err
		}
		depoisDeGravar()
		return tx.Commit(ctx)
	}

	aGravou := make(chan struct{})
	aCommita := make(chan struct{})
	fimDeA := make(chan error, 1)
	go func() {
		fimDeA <- gravar(func() { close(aGravou); <-aCommita })
	}()
	<-aGravou

	fimDeB := make(chan error, 1)
	go func() { fimDeB <- gravar(func() {}) }()
	// Com a serialização, B espera A e não termina aqui; sem ela, B commita antes do leitor.
	var errDeB error
	bTerminou := false
	select {
	case errDeB = <-fimDeB:
		bTerminou = true
	case <-time.After(500 * time.Millisecond):
	}

	var vistos []int64
	for _, e := range eventosNovos(t, ctx, db, &cursor) {
		vistos = append(vistos, e.ID)
	}
	close(aCommita)
	if err := <-fimDeA; err != nil {
		t.Fatalf("A: %v", err)
	}
	if !bTerminou {
		errDeB = <-fimDeB
	}
	if errDeB != nil {
		t.Fatalf("B: %v", errDeB)
	}
	for _, e := range eventosNovos(t, ctx, db, &cursor) {
		vistos = append(vistos, e.ID)
	}

	var todos []int64
	rows, err := db.Pool.Query(ctx, `select id from evento where id > $1 order by id`, inicio)
	if err != nil {
		t.Fatalf("ler: %v", err)
	}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			t.Fatalf("ler: %v", err)
		}
		todos = append(todos, id)
	}
	rows.Close()
	if len(todos) != 2 || !slices.Equal(vistos, todos) {
		t.Fatalf("o cursor viu %v, o banco tem %v", vistos, todos)
	}
}

// Cada linha da trilha também vira evento de tempo real (#209), e é o que mantém a tela do admin
// viva. Vale para o ato isolado (falha de login, sem transação de negócio) e para o ato
// privilegiado (assumir, cuja linha entra na transação do ato).
func TestAuditoriaGeraEvento(t *testing.T) {
	db, ctx := bancoMigrado(t)
	var cursor int64

	if err := db.RecordAudit(ctx, AuditEvent{Acao: ActionLoginFailed, Alvo: "ana@escola.test"}); err != nil {
		t.Fatalf("registrar auditoria: %v", err)
	}
	exigirEventos(t, ctx, db, &cursor, "falha de login", auditoria())

	conversa := conversaNaFila(t, ctx, db, "+5511999999999")
	eventosNovos(t, ctx, db, &cursor) // a mensagem do contato, que abre a conversa
	ana := inserirUsuario(t, db, "ana@escola.test", "atendente", true)
	if _, err := db.AssumirConversa(ctx, conversa, ttlDoTeste, AuditEvent{AtorID: ana}); err != nil {
		t.Fatalf("assumir: %v", err)
	}
	// O ato privilegiado gera os **dois**: a linha da trilha e o evento de posse, nessa ordem.
	exigirEventos(t, ctx, db, &cursor, "assumir com auditoria",
		auditoria(), Evento{Tipo: EventoConversaPosse, ConversaID: &conversa})
}

// O LISTEN avisa o evento gravado por qualquer conexão, e avisa uma vez ao começar, para quem
// transmite conferir o que foi gravado enquanto ninguém escutava.
func TestOuvirEventosAvisaAoGravar(t *testing.T) {
	db, ctx := bancoMigrado(t)
	ouvindo, parar := context.WithCancel(ctx)
	avisos := make(chan struct{}, 10)
	fim := make(chan error, 1)
	go func() { fim <- db.OuvirEventos(ouvindo, func() { avisos <- struct{}{} }) }()

	esperar := func(passo string) {
		t.Helper()
		select {
		case <-avisos:
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: nenhum aviso", passo)
		}
	}
	esperar("ao começar")
	conversaNaFila(t, ctx, db, "+5511999999999")
	esperar("ao gravar")

	parar()
	if err := <-fim; err != nil {
		t.Fatalf("o fim do contexto não é erro: %v", err)
	}
}

func TestUltimoEventoSemNenhumEZero(t *testing.T) {
	db, ctx := bancoMigrado(t)
	if id, err := db.UltimoEvento(ctx); err != nil || id != 0 {
		t.Fatalf("sem evento: %d %v", id, err)
	}
	conversaNaFila(t, ctx, db, "+5511999999999")
	if id, err := db.UltimoEvento(ctx); err != nil || id == 0 {
		t.Fatalf("com evento: %d %v", id, err)
	}
}

// inserirEventoEm grava um evento carimbado em `quando`, para a retenção ter o que apagar: o evento
// de auditoria não tem conversa, e serve de massa sem inventar contato.
func inserirEventoEm(t *testing.T, ctx context.Context, db *Postgres, quando time.Time) int64 {
	t.Helper()
	var id int64
	if err := db.Pool.QueryRow(ctx,
		`insert into evento (tipo, created_at) values ($1, $2) returning id`,
		EventoAuditoriaRegistro, quando).Scan(&id); err != nil {
		t.Fatalf("inserir evento: %v", err)
	}
	return id
}

// A retenção apaga o que é mais antigo que o prazo e preserva o que ainda está na janela: é o que
// mantém a tabela pequena sem tirar da reconexão recente o que ela precisa (#205).
func TestLimparEventosApagaOsAntigosEPreservaOsNovos(t *testing.T) {
	db, ctx := bancoMigrado(t)
	antigo := inserirEventoEm(t, ctx, db, time.Now().Add(-48*time.Hour))
	novo := inserirEventoEm(t, ctx, db, time.Now().Add(-time.Hour))

	apagados, err := db.LimparEventos(ctx, 24*time.Hour)
	if err != nil || apagados != 1 {
		t.Fatalf("limpar: apagados=%d err=%v", apagados, err)
	}
	if veio, err := db.MenorEvento(ctx); err != nil || veio != novo {
		t.Fatalf("sobra só o novo (%d): veio %d err=%v", novo, veio, err)
	}
	var existe bool
	if err := db.Pool.QueryRow(ctx, `select exists (select 1 from evento where id = $1)`, antigo).Scan(&existe); err != nil || existe {
		t.Fatalf("o antigo deveria ter sido apagado: existe=%v err=%v", existe, err)
	}
}

// Sem nada mais antigo que a retenção, a limpeza não toca em nada.
func TestLimparEventosSemAntigosNaoApaga(t *testing.T) {
	db, ctx := bancoMigrado(t)
	inserirEventoEm(t, ctx, db, time.Now().Add(-time.Hour))

	if apagados, err := db.LimparEventos(ctx, 24*time.Hour); err != nil || apagados != 0 {
		t.Fatalf("nada velho: apagados=%d err=%v", apagados, err)
	}
}

func TestMenorEventoSemNenhumEZero(t *testing.T) {
	db, ctx := bancoMigrado(t)
	if id, err := db.MenorEvento(ctx); err != nil || id != 0 {
		t.Fatalf("sem evento: %d %v", id, err)
	}
	primeiro := inserirEventoEm(t, ctx, db, time.Now())
	if id, err := db.MenorEvento(ctx); err != nil || id != primeiro {
		t.Fatalf("com evento: %d %v (esperava %d)", id, err, primeiro)
	}
}

// O corte por `created_at` precisa do índice: sem ele, cada rodada da limpeza varreria a tabela.
func TestEventoTemIndicePorCreatedAt(t *testing.T) {
	db, ctx := bancoMigrado(t)
	var existe bool
	if err := db.Pool.QueryRow(ctx, `
		select exists (
			select 1 from pg_indexes
			where schemaname = 'public' and tablename = 'evento' and indexname = 'evento_created_at_idx'
		)`).Scan(&existe); err != nil {
		t.Fatalf("ler os índices: %v", err)
	}
	if !existe {
		t.Fatal("falta o índice evento_created_at_idx: o corte por idade precisa dele")
	}
}
