//go:build integration

package store

import (
	"context"
	"testing"
	"time"
)

// horarioComercialSimples troca o horário da migração por segunda a sexta, das 08h às 18h, uma
// faixa só: o teste do alerta quer bordas fáceis de dizer (fim de semana fechado, almoço fora), e
// não as duas faixas da escola-piloto. O horário é do playbook desde a #100.
func horarioComercialSimples(t *testing.T, ctx context.Context, db *Postgres) {
	t.Helper()
	playbookID := idDoPlaybook(t, ctx, db)
	if _, err := db.Pool.Exec(ctx, `delete from horario_do_playbook`); err != nil {
		t.Fatalf("limpar o horário: %v", err)
	}
	if _, err := db.Pool.Exec(ctx, `
		insert into horario_do_playbook (playbook_id, dia_da_semana, inicio, fim) values
		  ($1, 1, 480, 1080), ($1, 2, 480, 1080), ($1, 3, 480, 1080),
		  ($1, 4, 480, 1080), ($1, 5, 480, 1080)`, playbookID); err != nil {
		t.Fatalf("inserir o horário: %v", err)
	}
}

// esperaDesdeCrava fixa o início da espera da conversa: a ingestão o põe no "agora", e o teste do
// SLA precisa de um instante no passado para o relógio útil ter o que contar.
func esperaDesdeCrava(t *testing.T, ctx context.Context, db *Postgres, conversa string, quando time.Time) {
	t.Helper()
	if _, err := db.Pool.Exec(ctx, `update conversa set aguardando_desde = $2 where id = $1`, conversa, quando); err != nil {
		t.Fatalf("cravar a espera: %v", err)
	}
}

// alertar roda uma varredura do alerta e devolve quantas cruzaram o SLA naquele instante.
func alertar(t *testing.T, ctx context.Context, db *Postgres, loc *time.Location, quando time.Time) int {
	t.Helper()
	n, err := db.AlertarSLAs(ctx, loc, quando)
	if err != nil {
		t.Fatalf("alertar o SLA: %v", err)
	}
	return n
}

// O alerta sai **uma vez**, quando a espera útil cruza o SLA — e não antes, e não de madrugada nem
// no fim de semana, quando o relógio útil está parado. A conversa que entrou às 17h50 de sexta (10
// minutos úteis antes de fechar) só cruza na segunda, já de expediente.
func TestAlertaDeSLASaiUmaVezERespeitaOCalendario(t *testing.T) {
	db, ctx := bancoMigrado(t)
	fuso := escola(t, "America/Sao_Paulo")
	horarioComercialSimples(t, ctx, db)

	conversa := conversaNaFila(t, ctx, db, "+5511999999999")
	// A mensagem que abre a conversa gera um evento; o que interessa aqui é o do SLA.
	var cursor int64
	eventosNovos(t, ctx, db, &cursor)
	esperaDesdeCrava(t, ctx, db, conversa, emSP(fuso, 13, 17, 50))

	casos := []struct {
		nome   string
		quando time.Time
		quero  int
	}{
		{"ainda dentro do expediente de sexta", emSP(fuso, 13, 17, 55), 0},
		{"o fim de semana congela o relógio útil", emSP(fuso, 15, 12, 0), 0},
		{"a abertura de segunda ainda não cruzou", emSP(fuso, 16, 8, 0), 0},
		{"dezenove minutos úteis ainda não", emSP(fuso, 16, 8, 9), 0},
		{"vinte e um minutos úteis cruzam", emSP(fuso, 16, 8, 11), 1},
	}
	for _, c := range casos {
		if veio := alertar(t, ctx, db, fuso, c.quando); veio != c.quero {
			t.Fatalf("%s: alertou %d, queria %d", c.nome, veio, c.quero)
		}
	}
	exigirEventos(t, ctx, db, &cursor, "o alerta de SLA",
		Evento{Tipo: EventoConversaSLAEstourando, ConversaID: &conversa})

	// A varredura seguinte, com a conversa já alertada, não repete: é o "um evento por conversa".
	if veio := alertar(t, ctx, db, fuso, emSP(fuso, 16, 8, 30)); veio != 0 {
		t.Fatalf("a segunda varredura reparou o alerta: %d", veio)
	}
	exigirEventos(t, ctx, db, &cursor, "a segunda varredura")

	var alertado *time.Time
	if err := db.Pool.QueryRow(ctx, `select sla_alertado_em from conversa where id = $1`, conversa).Scan(&alertado); err != nil {
		t.Fatalf("ler o marcador: %v", err)
	}
	if alertado == nil {
		t.Fatal("a conversa alertada precisa ficar marcada com sla_alertado_em")
	}
}

// A espera de **parede** sozinha não estoura: o corte é a útil. Uma conversa que entrou às 17h50 e
// é varrida às 18h10 tem 20 minutos de parede e 10 de expediente — fica fora.
func TestAlertaDeSLANAOCruzaPelaEsperaDeParede(t *testing.T) {
	db, ctx := bancoMigrado(t)
	fuso := escola(t, "America/Sao_Paulo")
	horarioComercialSimples(t, ctx, db)

	conversa := conversaNaFila(t, ctx, db, "+5511999999999")
	var cursor int64
	eventosNovos(t, ctx, db, &cursor)
	esperaDesdeCrava(t, ctx, db, conversa, emSP(fuso, 13, 17, 50))

	if veio := alertar(t, ctx, db, fuso, emSP(fuso, 13, 18, 10)); veio != 0 {
		t.Fatalf("a espera de parede não estoura o SLA: alertou %d", veio)
	}
	exigirEventos(t, ctx, db, &cursor, "só a parede")
}

// Assumir e liberar não zeram a espera (ADR-005), então a conversa **já alertada** que volta à fila
// continua estourada — mas não gera um segundo evento: o cruzamento aconteceu uma vez.
func TestAlertaDeSLANaoRepeteDepoisDeAssumirELiberar(t *testing.T) {
	db, ctx := bancoMigrado(t)
	fuso := escola(t, "America/Sao_Paulo")
	horarioComercialSimples(t, ctx, db)

	conversa := conversaNaFila(t, ctx, db, "+5511999999999")
	ana := inserirUsuario(t, db, "ana@escola.test", "atendente", true)
	var cursor int64
	eventosNovos(t, ctx, db, &cursor)
	esperaDesdeCrava(t, ctx, db, conversa, emSP(fuso, 16, 8, 0))

	quando := emSP(fuso, 16, 8, 30)
	if veio := alertar(t, ctx, db, fuso, quando); veio != 1 {
		t.Fatalf("o primeiro alerta: %d", veio)
	}
	exigirEventos(t, ctx, db, &cursor, "o alerta",
		Evento{Tipo: EventoConversaSLAEstourando, ConversaID: &conversa})

	if _, err := db.AssumirConversa(ctx, conversa, ttlDoTeste, AuditEvent{AtorID: ana}); err != nil {
		t.Fatalf("assumir: %v", err)
	}
	if _, err := db.LiberarConversa(ctx, conversa, AuditEvent{AtorID: ana}); err != nil {
		t.Fatalf("liberar: %v", err)
	}
	eventosNovos(t, ctx, db, &cursor) // posse e liberação, que não são do SLA

	if veio := alertar(t, ctx, db, fuso, emSP(fuso, 16, 9, 0)); veio != 0 {
		t.Fatalf("a conversa que volta à fila não alerta de novo: %d", veio)
	}
	exigirEventos(t, ctx, db, &cursor, "depois de assumir e liberar")

	// Mas o destaque continua: a condição (espera útil acima do SLA) segue valendo na lista.
	fila, _, err := db.ListarConversas(ctx, ConversaFiltro{Limit: 20, Fuso: fuso, Agora: emSP(fuso, 16, 9, 0)})
	if err != nil {
		t.Fatalf("listar: %v", err)
	}
	if len(fila) != 1 || !fila[0].SLAEstourando {
		t.Fatalf("a conversa liberada segue estourada: %+v", fila)
	}
}

// A lista da inbox carrega o SLA estourado derivado: a conversa na fila e acima do SLA, sim; a
// recém-chegada e a que alguém assumiu, não.
func TestListarConversasDerivaOSLA(t *testing.T) {
	db, ctx := bancoMigrado(t)
	fuso := escola(t, "America/Sao_Paulo")
	horarioComercialSimples(t, ctx, db)
	ana := inserirUsuario(t, db, "ana@escola.test", "atendente", true)

	estourada := conversaNaFila(t, ctx, db, "+5511999999999")
	recente := conversaNaFila(t, ctx, db, "+5511888888888")
	assumida := conversaNaFila(t, ctx, db, "+5511777777777")
	esperaDesdeCrava(t, ctx, db, estourada, emSP(fuso, 16, 8, 0))
	esperaDesdeCrava(t, ctx, db, recente, emSP(fuso, 16, 8, 30))
	esperaDesdeCrava(t, ctx, db, assumida, emSP(fuso, 16, 8, 0))
	if _, err := db.AssumirConversa(ctx, assumida, ttlDoTeste, AuditEvent{AtorID: ana}); err != nil {
		t.Fatalf("assumir: %v", err)
	}

	fila, _, err := db.ListarConversas(ctx, ConversaFiltro{Limit: 20, Fuso: fuso, Agora: emSP(fuso, 16, 8, 30)})
	if err != nil {
		t.Fatalf("listar: %v", err)
	}
	porID := map[string]Conversa{}
	for _, c := range fila {
		porID[c.ID] = c
	}
	if !porID[estourada].SLAEstourando {
		t.Errorf("a conversa na fila há 30 minutos úteis está estourada: %+v", porID[estourada])
	}
	if porID[recente].SLAEstourando {
		t.Errorf("a recém-chegada não estourou: %+v", porID[recente])
	}
	if porID[assumida].SLAEstourando {
		t.Errorf("a que alguém assumiu não estourou: %+v", porID[assumida])
	}

	// Sem o fuso e o agora, a lista sai sem a derivação — quem não é a inbox fica fora da regra.
	semDerivacao, _, err := db.ListarConversas(ctx, ConversaFiltro{Limit: 20})
	if err != nil {
		t.Fatalf("listar sem derivação: %v", err)
	}
	for _, c := range semDerivacao {
		if c.SLAEstourando {
			t.Errorf("sem fuso/agora não há SLA derivado: %+v", c)
		}
	}
}

// emSP monta o instante no fuso da escola. O mês é março de 2026 (9 a 16 = segunda a segunda).
func emSP(fuso *time.Location, dia, hora, minuto int) time.Time {
	return time.Date(2026, 3, dia, hora, minuto, 0, 0, fuso)
}
