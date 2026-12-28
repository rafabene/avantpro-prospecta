//go:build integration

package store

import (
	"testing"
	"time"
)

// Horário da escola-piloto (a migração do #84): segunda a quinta em 08:30–11:00 e 16:00–20:30,
// sexta só à tarde, sábado de manhã e domingo fechado. 9 de março de 2026 é segunda-feira.
func segundaNaEscola(t *testing.T, hora, minuto int) time.Time {
	t.Helper()
	return time.Date(2026, 3, 9, hora, minuto, 0, 0, escola(t, "America/Sao_Paulo"))
}

func idsDasPendencias(pendencias []Pendencia) []string {
	ids := make([]string, 0, len(pendencias))
	for _, p := range pendencias {
		ids = append(ids, p.Conversa.ID)
	}
	return ids
}

// A conversa na fila cuja espera **útil** cruzou o SLA de 20 min aparece; a que não cruzou, e a
// que está exatamente no limite, não. A espera conta de `aguardando_desde`, que a ingestão grava
// como o instante da mensagem do contato.
func TestPendenciaSLAEstourandoApareceSoQuandoCruzaOUtil(t *testing.T) {
	db, ctx := bancoMigrado(t)
	fuso := escola(t, "America/Sao_Paulo")

	cruzou := mensagemDe(t, ctx, db, "wamid.p1", "+5511900000001", segundaNaEscola(t, 9, 0))
	naoCruzou := mensagemDe(t, ctx, db, "wamid.p2", "+5511900000002", segundaNaEscola(t, 9, 20))
	noLimite := mensagemDe(t, ctx, db, "wamid.p3", "+5511900000003", segundaNaEscola(t, 9, 15))

	// Às 09:35: o que entrou às 09:00 esperou 35 min (cruza); o que entrou às 09:20, 15 min; e o
	// que entrou às 09:15 bate 20 min exatos — o SLA é "acima de", então fica de fora.
	pendencias, total, proximo, err := db.ListarPendencias(ctx, PendenciaFiltro{Agora: segundaNaEscola(t, 9, 35), Limit: 20}, fuso)
	if err != nil {
		t.Fatalf("listar pendências: %v", err)
	}
	if ids := idsDasPendencias(pendencias); !mesmaOrdem(ids, []string{cruzou}) {
		t.Fatalf("só a que cruzou o útil aparece: %v (não-cruzou=%s limite=%s)", ids, naoCruzou, noLimite)
	}
	if total != 1 || proximo != nil {
		t.Fatalf("uma pendência e sem próxima página: total=%d proximo=%v", total, proximo)
	}
	if espera := pendencias[0].EsperaUtil; espera != 35*time.Minute {
		t.Fatalf("a espera útil é de 35 min: %v", espera)
	}
	if pendencias[0].Tipo != TipoSLAEstourando {
		t.Fatalf("o tipo da v0.1: %q", pendencias[0].Tipo)
	}
}

// O relógio da pendência é o **útil**: a conversa que dorme o fim de semana ou o almoço fechados
// não ganha espera nesse tempo — o de parede já teria estourado o SLA muitas vezes —, e o que
// atravessa o almoço soma só os trechos abertos.
func TestPendenciaNaoContaOFimDeSemanaNemOAlmoco(t *testing.T) {
	db, ctx := bancoMigrado(t)
	fuso := escola(t, "America/Sao_Paulo")

	// Sábado 14/03 às 11:50 (o sábado abre das 09:00 às 12:00 = 10 min) e segunda 16/03 às 08:35
	// (a segunda abre 08:30 = 5 min): 15 min úteis, apesar de quase dois dias de parede.
	fimDeSemana := mensagemDe(t, ctx, db, "wamid.p4", "+5511900000004",
		time.Date(2026, 3, 14, 11, 50, 0, 0, fuso))
	// Segunda 10:55 (5 min até 11:00) e 16:05 (5 min desde 16:00): 10 min úteis, 5h de parede.
	almoco := mensagemDe(t, ctx, db, "wamid.p5", "+5511900000005", segundaNaEscola(t, 10, 55))
	// Segunda 10:50 (10 min) e 16:20 (20 min): 30 min úteis, somando os dois trechos abertos.
	atravessa := mensagemDe(t, ctx, db, "wamid.p6", "+5511900000006", segundaNaEscola(t, 10, 50))

	// O fim de semana, medido na segunda 08:35.
	pendencias, _, _, err := db.ListarPendencias(ctx, PendenciaFiltro{Agora: segundaNaEscola(t, 8, 35), Limit: 20}, fuso)
	if err != nil {
		t.Fatalf("listar pendências: %v", err)
	}
	if ids := idsDasPendencias(pendencias); len(ids) != 0 {
		t.Fatalf("o fim de semana fechado não conta: %v", ids)
	}

	// O almoço e a travessia, medidos na segunda 16:12: o almoço (5 + 12 = 17 min) fica de fora, a
	// travessia (10 + 12 = 22 min) aparece com os trechos abertos somados.
	agora := segundaNaEscola(t, 16, 12)
	pendencias, _, _, err = db.ListarPendencias(ctx, PendenciaFiltro{Agora: agora, Limit: 20}, fuso)
	if err != nil {
		t.Fatalf("listar pendências: %v", err)
	}
	if ids := idsDasPendencias(pendencias); !mesmaOrdem(ids, []string{atravessa}) {
		t.Fatalf("só a que atravessa o almoço aparece: %v (almoco=%s fimDeSemana=%s)", ids, almoco, fimDeSemana)
	}
	if espera := pendencias[0].EsperaUtil; espera != 22*time.Minute {
		t.Fatalf("a espera soma os dois trechos abertos (10 + 12): %v", espera)
	}
}

// A maior espera útil primeiro — é a gravidade e a ordem na v0.1, e equivale à ordem de chegada,
// porque quem entrou antes esperou ao menos tanto quanto quem entrou depois.
func TestPendenciasSaoOrdenadasPelaMaiorEsperaUtil(t *testing.T) {
	db, ctx := bancoMigrado(t)
	fuso := escola(t, "America/Sao_Paulo")

	antiga := mensagemDe(t, ctx, db, "wamid.p7", "+5511900000007", segundaNaEscola(t, 8, 45))
	recente := mensagemDe(t, ctx, db, "wamid.p8", "+5511900000008", segundaNaEscola(t, 9, 0))

	pendencias, _, _, err := db.ListarPendencias(ctx, PendenciaFiltro{Agora: segundaNaEscola(t, 9, 40), Limit: 20}, fuso)
	if err != nil {
		t.Fatalf("listar pendências: %v", err)
	}
	if ids := idsDasPendencias(pendencias); !mesmaOrdem(ids, []string{antiga, recente}) {
		t.Fatalf("a mais antiga (maior espera útil) primeiro: %v", ids)
	}
}

// Assumir tira a pendência da lista, sem ação extra; liberar a devolve, e a espera continua
// contando de quando a conversa entrou na fila — assumir e soltar não zera a espera (ADR-005).
func TestAssumirTiraPendenciaELiberarADevolve(t *testing.T) {
	db, ctx := bancoMigrado(t)
	fuso := escola(t, "America/Sao_Paulo")
	ana := inserirUsuario(t, db, "ana@escola.test", "atendente", true)

	conversa := mensagemDe(t, ctx, db, "wamid.p9", "+5511900000009", segundaNaEscola(t, 9, 0))
	agora := segundaNaEscola(t, 9, 35)

	esperaAgora := func() []string {
		t.Helper()
		pendencias, _, _, err := db.ListarPendencias(ctx, PendenciaFiltro{Agora: agora, Limit: 20}, fuso)
		if err != nil {
			t.Fatalf("listar pendências: %v", err)
		}
		return idsDasPendencias(pendencias)
	}

	if ids := esperaAgora(); !mesmaOrdem(ids, []string{conversa}) {
		t.Fatalf("a conversa na fila e sem dono é pendência: %v", ids)
	}

	if _, err := db.AssumirConversa(ctx, conversa, ttlDoTeste, AuditEvent{AtorID: ana}); err != nil {
		t.Fatalf("assumir: %v", err)
	}
	if ids := esperaAgora(); len(ids) != 0 {
		t.Fatalf("assumir tira a pendência, sem ação extra: %v", ids)
	}

	if _, err := db.LiberarConversa(ctx, conversa, AuditEvent{AtorID: ana}); err != nil {
		t.Fatalf("liberar: %v", err)
	}
	pendencias, _, _, err := db.ListarPendencias(ctx, PendenciaFiltro{Agora: agora, Limit: 20}, fuso)
	if err != nil {
		t.Fatalf("listar pendências: %v", err)
	}
	if ids := idsDasPendencias(pendencias); !mesmaOrdem(ids, []string{conversa}) {
		t.Fatalf("liberar devolve a pendência à lista: %v", ids)
	}
	if espera := pendencias[0].EsperaUtil; espera != 35*time.Minute {
		t.Fatalf("a espera continua de quando entrou na fila, sem zerar: %v", espera)
	}
}

// A página é por **chave**: o cursor cobre (aguardando_desde, id), a segunda página começa depois
// dele, e é o `limit+1` que diz se há mais — o total é do filtro inteiro, nas duas páginas.
func TestPendenciasPaginamPorChave(t *testing.T) {
	db, ctx := bancoMigrado(t)
	fuso := escola(t, "America/Sao_Paulo")

	primeira := mensagemDe(t, ctx, db, "wamid.pa", "+5511900000010", segundaNaEscola(t, 8, 30))
	segunda := mensagemDe(t, ctx, db, "wamid.pb", "+5511900000011", segundaNaEscola(t, 8, 35))
	terceira := mensagemDe(t, ctx, db, "wamid.pc", "+5511900000012", segundaNaEscola(t, 8, 40))
	agora := segundaNaEscola(t, 9, 10)

	pagina1, total, proximo, err := db.ListarPendencias(ctx, PendenciaFiltro{Agora: agora, Limit: 2}, fuso)
	if err != nil {
		t.Fatalf("listar pendências: %v", err)
	}
	if ids := idsDasPendencias(pagina1); !mesmaOrdem(ids, []string{primeira, segunda}) || total != 3 {
		t.Fatalf("primeira página: %v (total %d)", ids, total)
	}
	if proximo == nil {
		t.Fatal("havendo mais, o próximo é o cursor")
	}

	pagina2, total, proximo2, err := db.ListarPendencias(ctx, PendenciaFiltro{Agora: agora, Limit: 2, Apos: proximo}, fuso)
	if err != nil {
		t.Fatalf("listar pendências: %v", err)
	}
	if ids := idsDasPendencias(pagina2); !mesmaOrdem(ids, []string{terceira}) || total != 3 {
		t.Fatalf("segunda página: %v (total %d)", ids, total)
	}
	if proximo2 != nil {
		t.Fatalf("na última página o próximo é nulo: %+v", proximo2)
	}
}

// Sem conversa esperando, a lista é vazia — o estado bom do F0.7 —, e não um erro.
func TestSemPendenciasAListaEhVazia(t *testing.T) {
	db, ctx := bancoMigrado(t)
	fuso := escola(t, "America/Sao_Paulo")

	pendencias, total, proximo, err := db.ListarPendencias(ctx, PendenciaFiltro{Agora: segundaNaEscola(t, 9, 0), Limit: 20}, fuso)
	if err != nil {
		t.Fatalf("listar pendências: %v", err)
	}
	if len(pendencias) != 0 || total != 0 || proximo != nil {
		t.Fatalf("lista vazia: %d item(ns), total %d, próximo %v", len(pendencias), total, proximo)
	}
}

// A conversa com dono não é pendência, e a encerrada também não: o filtro é o estado da fila.
func TestPendenciaNaoTrazConversaComDonoNemEncerrada(t *testing.T) {
	db, ctx := bancoMigrado(t)
	fuso := escola(t, "America/Sao_Paulo")
	ana := inserirUsuario(t, db, "ana@escola.test", "atendente", true)

	comDono := mensagemDe(t, ctx, db, "wamid.pd", "+5511900000013", segundaNaEscola(t, 8, 45))
	encerrada := mensagemDe(t, ctx, db, "wamid.pe", "+5511900000014", segundaNaEscola(t, 8, 45))
	if _, err := db.AssumirConversa(ctx, comDono, ttlDoTeste, AuditEvent{AtorID: ana}); err != nil {
		t.Fatalf("assumir: %v", err)
	}
	if _, err := db.Pool.Exec(ctx, `update conversa set estado = 'encerrada', dono_id = null, aguardando_desde = null where id = $1`, encerrada); err != nil {
		t.Fatalf("encerrar: %v", err)
	}

	pendencias, _, _, err := db.ListarPendencias(ctx, PendenciaFiltro{Agora: segundaNaEscola(t, 9, 30), Limit: 20}, fuso)
	if err != nil {
		t.Fatalf("listar pendências: %v", err)
	}
	if len(pendencias) != 0 {
		t.Fatalf("só a fila sem dono é pendência: %v", idsDasPendencias(pendencias))
	}
}
