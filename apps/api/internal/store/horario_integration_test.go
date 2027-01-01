//go:build integration

package store

import (
	"context"
	"testing"
	"time"
)

// idDoPlaybook devolve o id da linha única do playbook — o dono das faixas desde a #100. Os testes que
// inserem faixa crua precisam dele: a `horario_do_playbook` tem FK para a `playbook`.
func idDoPlaybook(t *testing.T, ctx context.Context, db *Postgres) string {
	t.Helper()
	var id string
	if err := db.Pool.QueryRow(ctx, `select id from playbook`).Scan(&id); err != nil {
		t.Fatalf("ler o id do playbook: %v", err)
	}
	return id
}

// A migração traz o horário da escola-piloto (a dívida da v0.1, dita no próprio SQL): dez faixas,
// segunda a quinta com duas (o intervalo entre a manhã e a tarde), sexta só à tarde, sábado de
// manhã e domingo sem faixa. Desde a #100 ele mora no playbook (`horario_do_playbook`), e é de lá que
// a política o lê.
func TestHorarioDeAtendimentoDaMigracao(t *testing.T) {
	db, ctx := bancoMigrado(t)
	fuso := escola(t, "America/Sao_Paulo")

	if veio := contar(t, ctx, db, "horario_do_playbook"); veio != 10 {
		t.Fatalf("o horário da migração deveria ter 10 faixas, tem %d", veio)
	}

	politica, err := db.PoliticaDeAtendimento(ctx, fuso)
	if err != nil {
		t.Fatalf("ler o horário: %v", err)
	}
	if len(politica.Horario.Faixas()) != 10 {
		t.Fatalf("esperava 10 faixas lidas, vieram %d", len(politica.Horario.Faixas()))
	}
	porDia := map[time.Weekday]int{}
	for _, f := range politica.Horario.Faixas() {
		porDia[f.DiaDaSemana]++
	}
	if porDia[time.Monday] != 2 {
		t.Errorf("segunda deveria ter duas faixas, tem %d", porDia[time.Monday])
	}
	if porDia[time.Sunday] != 0 {
		t.Errorf("domingo deveria ser fechado (sem faixa), tem %d", porDia[time.Sunday])
	}

	// Relógio fixo, numa segunda-feira (9 de março de 2026), no fuso da escola.
	em := func(hora, minuto int) time.Time {
		return time.Date(2026, 3, 9, hora, minuto, 0, 0, fuso)
	}
	casos := []struct {
		nome   string
		quando time.Time
		aberto bool
	}{
		{"manhã de segunda", em(9, 0), true},
		{"fim exclusivo: 11h fecha a manhã", em(11, 0), false},
		{"intervalo entre manhã e tarde", em(12, 0), false},
		{"tarde de segunda", em(16, 30), true},
		{"fim exclusivo: 20h30 fecha a tarde", em(20, 30), false},
		{"domingo fechado", time.Date(2026, 3, 15, 10, 0, 0, 0, fuso), false},
		{"sábado de manhã", time.Date(2026, 3, 14, 10, 0, 0, 0, fuso), true},
	}
	for _, c := range casos {
		if veio := politica.EstaAberto(c.quando); veio != c.aberto {
			t.Errorf("%s: EstaAberto(%s) = %v; queria %v", c.nome, c.quando, veio, c.aberto)
		}
	}
}

// O fuso é a configuração de quem lê, e não uma coluna: o mesmo instante responde diferente em
// fusos diferentes. Às 14h30 UTC a segunda está no intervalo em São Paulo (11h30) e na manhã em
// Nova York (10h30).
func TestHorarioDeAtendimentoUsaOFusoDaEscola(t *testing.T) {
	db, ctx := bancoMigrado(t)
	instante := time.Date(2026, 3, 9, 14, 30, 0, 0, time.UTC)

	sp, err := db.PoliticaDeAtendimento(ctx, escola(t, "America/Sao_Paulo"))
	if err != nil {
		t.Fatalf("ler no fuso de São Paulo: %v", err)
	}
	ny, err := db.PoliticaDeAtendimento(ctx, escola(t, "America/New_York"))
	if err != nil {
		t.Fatalf("ler no fuso de Nova York: %v", err)
	}

	if sp.EstaAberto(instante) {
		t.Error("São Paulo deveria estar no intervalo (fechado)")
	}
	if !ny.EstaAberto(instante) {
		t.Error("Nova York deveria estar na manhã (aberto)")
	}
}

// As invariantes moram no banco: faixa que não começa antes de terminar, dia fora de 0..6 e faixa
// repetida são recusados. O código com bug não grava horário impossível. Desde a #100 o horário é do
// playbook, e a faixa carrega o `playbook_id` do dono.
func TestHorarioDeAtendimentoRecusaFaixaInvalida(t *testing.T) {
	db, ctx := bancoMigrado(t)
	playbookID := idDoPlaybook(t, ctx, db)

	casos := []struct {
		nome  string
		query string
		args  []any
	}{
		{"faixa que termina antes de começar",
			`insert into horario_do_playbook (playbook_id, dia_da_semana, inicio, fim) values ($1, 0, 600, 300)`,
			[]any{playbookID}},
		{"dia da semana fora de 0..6",
			`insert into horario_do_playbook (playbook_id, dia_da_semana, inicio, fim) values ($1, 7, 600, 900)`,
			[]any{playbookID}},
		{"faixa repetida",
			`insert into horario_do_playbook (playbook_id, dia_da_semana, inicio, fim) values ($1, 1, 510, 660)`,
			[]any{playbookID}},
	}
	for _, c := range casos {
		t.Run(c.nome, func(t *testing.T) {
			if _, err := db.Pool.Exec(ctx, c.query, c.args...); err == nil {
				t.Errorf("o banco deveria recusar: %s", c.nome)
			}
		})
	}
}
