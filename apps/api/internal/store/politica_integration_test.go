//go:build integration

package store

import (
	"errors"
	"testing"
	"time"
)

// A migração traz a política da escola-piloto: o SLA de 20 min (o que a constante `SLADeAtendimento`
// valia — o #228 o tirou do binário e o trouxe para o dado) e as dez faixas do #84.
func TestPoliticaDeAtendimentoDaMigracao(t *testing.T) {
	db, ctx := bancoMigrado(t)
	fuso := escola(t, "America/Sao_Paulo")

	politica, err := db.PoliticaDeAtendimento(ctx, fuso)
	if err != nil {
		t.Fatalf("ler a política: %v", err)
	}
	if politica.SLA != 20*time.Minute {
		t.Fatalf("o SLA da migração é o da constante (20 min), veio %v", politica.SLA)
	}
	if faixas := politica.Horario.Faixas(); len(faixas) != 10 {
		t.Fatalf("esperava as 10 faixas da migração, vieram %d", len(faixas))
	}
	// O horário lido responde "está aberto?" pela faixa do dia: segunda 09:00 abre, 11:00 fecha (o
	// fim é exclusivo).
	if !politica.EstaAberto(segundaNaEscola(t, 9, 0)) {
		t.Error("segunda 09:00 deveria estar aberta")
	}
	if politica.EstaAberto(segundaNaEscola(t, 11, 0)) {
		t.Error("segunda 11:00 já fechou a manhã (fim exclusivo)")
	}
}

// O PUT do conjunto reflete na leitura **sem restart**: é a leitura de cada requisição que passa a
// valer, e não uma constante de subida.
func TestSubstituirPoliticaDeAtendimentoRefleteNaLeitura(t *testing.T) {
	db, ctx := bancoMigrado(t)
	fuso := escola(t, "America/Sao_Paulo")
	admin := inserirUsuario(t, db, "dona@escola.test", "admin", true)

	novas := []Faixa{
		{DiaDaSemana: time.Monday, Inicio: 8 * 60, Fim: 11 * 60},
		{DiaDaSemana: time.Monday, Inicio: 16 * 60, Fim: 20 * 60},
		{DiaDaSemana: time.Saturday, Inicio: 9 * 60, Fim: 12 * 60},
	}
	if err := db.SubstituirPoliticaDeAtendimento(ctx, novas, 45*time.Minute, AuditEvent{AtorID: admin}); err != nil {
		t.Fatalf("substituir a política: %v", err)
	}

	politica, err := db.PoliticaDeAtendimento(ctx, fuso)
	if err != nil {
		t.Fatalf("reler a política: %v", err)
	}
	// O conjunto foi substituído: as faixas antigas não sobraram.
	if faixas := politica.Horario.Faixas(); len(faixas) != 3 {
		t.Fatalf("esperava 3 faixas gravadas, vieram %d", len(faixas))
	}
	if politica.SLA != 45*time.Minute {
		t.Fatalf("o SLA deveria ser 45 min, veio %v", politica.SLA)
	}
	if !politica.EstaAberto(segundaNaEscola(t, 10, 30)) {
		t.Error("segunda 10:30 cai na faixa da manhã")
	}
	if politica.EstaAberto(segundaNaEscola(t, 12, 0)) {
		t.Error("o intervalo de almoço da tarde não existe mais: 12:00 fechado")
	}
}

// Um expediente inválido é recusado com texto, e o banco **não** fica meio-editado: a validação
// acontece antes de qualquer escrita, e a política antiga continua inteira.
func TestSubstituirPoliticaDeAtendimentoRecusaSobreposicaoENaoGrava(t *testing.T) {
	db, ctx := bancoMigrado(t)
	fuso := escola(t, "America/Sao_Paulo")
	admin := inserirUsuario(t, db, "dona@escola.test", "admin", true)

	sobrepostas := []Faixa{
		{DiaDaSemana: time.Monday, Inicio: 8 * 60, Fim: 12 * 60},
		{DiaDaSemana: time.Monday, Inicio: 11 * 60, Fim: 15 * 60},
	}
	err := db.SubstituirPoliticaDeAtendimento(ctx, sobrepostas, 20*time.Minute, AuditEvent{AtorID: admin})
	var invalida *PoliticaInvalida
	if !errors.As(err, &invalida) {
		t.Fatalf("esperava PoliticaInvalida, veio %v", err)
	}
	if len(invalida.Violacoes) == 0 || invalida.Violacoes[0].Codigo != "HORARIO_SOBREPOSTO" {
		t.Fatalf("a violação deveria ser de sobreposição: %+v", invalida.Violacoes)
	}

	// O banco continua com a política da migração: nada de meia-edição.
	politica, err := db.PoliticaDeAtendimento(ctx, fuso)
	if err != nil {
		t.Fatalf("reler a política: %v", err)
	}
	if faixas := politica.Horario.Faixas(); len(faixas) != 10 {
		t.Fatalf("as 10 faixas da migração deveriam continuar, vieram %d", len(faixas))
	}
	if politica.SLA != 20*time.Minute {
		t.Fatalf("o SLA deveria continuar 20 min, veio %v", politica.SLA)
	}
	// E nenhuma linha na trilha: a recusa não é um ato.
	var linhas int
	if err := db.Pool.QueryRow(ctx, `select count(*) from audit_log where action = $1`, ActionPoliticaDeAtendimentoAlterada).Scan(&linhas); err != nil {
		t.Fatalf("contar a trilha: %v", err)
	}
	if linhas != 0 {
		t.Fatalf("a recusa não pode auditar, veio %d linha(s)", linhas)
	}
}

// Mudar a política é um ato com autor (ADR-018): a linha guarda quem, e o motivo traz o antes →
// depois **compacto** — o SLA e o tamanho do horário, e não o despejo das faixas.
func TestSubstituirPoliticaDeAtendimentoRegistraAuditoria(t *testing.T) {
	db, ctx := bancoMigrado(t)
	admin := inserirUsuario(t, db, "dona@escola.test", "admin", true)

	novas := []Faixa{{DiaDaSemana: time.Monday, Inicio: 8 * 60, Fim: 12 * 60}}
	if err := db.SubstituirPoliticaDeAtendimento(ctx, novas, 30*time.Minute,
		AuditEvent{AtorID: admin, RequestID: "req-politica"}); err != nil {
		t.Fatalf("substituir a política: %v", err)
	}

	var ator, motivo, requestID string
	if err := db.Pool.QueryRow(ctx, `
		select actor_id, reason, request_id from audit_log where action = $1`,
		ActionPoliticaDeAtendimentoAlterada).Scan(&ator, &motivo, &requestID); err != nil {
		t.Fatalf("a mudança da política precisa de auditoria: %v", err)
	}
	if ator != admin {
		t.Fatalf("o ator deveria ser o admin, veio %s", ator)
	}
	if motivo != "sla 20 → 30 min; faixas 10 → 1" {
		t.Fatalf("o motivo deveria ser o antes → depois compacto, veio %q", motivo)
	}
	if requestID != "req-politica" {
		t.Fatalf("o request_id deveria cruzar a trilha com o log, veio %q", requestID)
	}

	// Um PUT idempotente (nada muda) não é um ato: não entra segunda linha.
	if err := db.SubstituirPoliticaDeAtendimento(ctx, novas, 30*time.Minute, AuditEvent{AtorID: admin}); err != nil {
		t.Fatalf("repetir a mesma política: %v", err)
	}
	var linhas int
	if err := db.Pool.QueryRow(ctx, `select count(*) from audit_log where action = $1`, ActionPoliticaDeAtendimentoAlterada).Scan(&linhas); err != nil {
		t.Fatalf("contar a trilha: %v", err)
	}
	if linhas != 1 {
		t.Fatalf("um PUT sem mudança não vira ato, esperava 1 linha, veio %d", linhas)
	}
}

// O elo com o #85/#86: mudar o SLA ou o horário muda o resultado da pendência e da varredura do
// alerta. É a prova de que a definição do SLA (SLAEstourando) passou a ler o dado.
func TestMudarAPoliticaMudaOPendenciaEOAlerta(t *testing.T) {
	db, ctx := bancoMigrado(t)
	fuso := escola(t, "America/Sao_Paulo")
	admin := inserirUsuario(t, db, "dona@escola.test", "admin", true)

	// A conversa entrou na fila às 09:00 de segunda; às 09:30 já tem 30 min de espera útil.
	conversa := mensagemDe(t, ctx, db, "wamid.pol1", "+5511900000201", segundaNaEscola(t, 9, 0))
	agora := segundaNaEscola(t, 9, 30)

	temPendencia := func() bool {
		t.Helper()
		pendencias, _, _, err := db.ListarPendencias(ctx, PendenciaFiltro{Agora: agora, Limit: 20}, fuso)
		if err != nil {
			t.Fatalf("listar pendências: %v", err)
		}
		return mesmaOrdem(idsDasPendencias(pendencias), []string{conversa})
	}

	// Com o SLA de 20 min da migração, os 30 min úteis estouram.
	if !temPendencia() {
		t.Fatal("com SLA de 20 min, a espera de 30 min deveria ser pendência")
	}

	// O SLA vira 40 min: o mesmo dado deixa de estourar. A regra é a mesma; o valor é que mudou.
	if err := db.SubstituirPoliticaDeAtendimento(ctx,
		[]Faixa{{DiaDaSemana: time.Monday, Inicio: 8 * 60, Fim: 12 * 60}}, 40*time.Minute,
		AuditEvent{AtorID: admin}); err != nil {
		t.Fatalf("mudar o SLA: %v", err)
	}
	if temPendencia() {
		t.Fatal("com SLA de 40 min, os 30 min úteis não deveriam estourar")
	}

	// Fecha a segunda (sem faixa): o relógio útil zera, e nada mais aparece, apesar do SLA curto.
	if err := db.SubstituirPoliticaDeAtendimento(ctx, nil, 20*time.Minute, AuditEvent{AtorID: admin}); err != nil {
		t.Fatalf("fechar o horário: %v", err)
	}
	if temPendencia() {
		t.Fatal("sem horário de atendimento, a espera útil é zero e não há pendência")
	}
}

// A varredura do alerta lê o mesmo dado: com o SLA acima dos 30 min úteis ela não alerta; com o
// SLA abaixo, alerta uma vez.
func TestAlertaDeSLALeoSLADaPolitica(t *testing.T) {
	db, ctx := bancoMigrado(t)
	fuso := escola(t, "America/Sao_Paulo")
	admin := inserirUsuario(t, db, "dona@escola.test", "admin", true)

	mensagemDe(t, ctx, db, "wamid.pol2", "+5511900000202", segundaNaEscola(t, 9, 0))
	agora := segundaNaEscola(t, 9, 30)

	// SLA de 40 min: a candidata nem entra (o corte por espera de parede já a exclui).
	if err := db.SubstituirPoliticaDeAtendimento(ctx,
		[]Faixa{{DiaDaSemana: time.Monday, Inicio: 8 * 60, Fim: 12 * 60}}, 40*time.Minute,
		AuditEvent{AtorID: admin}); err != nil {
		t.Fatalf("mudar o SLA: %v", err)
	}
	if n, err := db.AlertarSLAs(ctx, fuso, agora); err != nil || n != 0 {
		t.Fatalf("com SLA de 40 min nada deveria alertar: n=%d err=%v", n, err)
	}

	// SLA de 20 min: os 30 min úteis cruzam, e a varredura alerta — uma vez.
	if err := db.SubstituirPoliticaDeAtendimento(ctx,
		[]Faixa{{DiaDaSemana: time.Monday, Inicio: 8 * 60, Fim: 12 * 60}}, 20*time.Minute,
		AuditEvent{AtorID: admin}); err != nil {
		t.Fatalf("mudar o SLA: %v", err)
	}
	if n, err := db.AlertarSLAs(ctx, fuso, agora); err != nil || n != 1 {
		t.Fatalf("com SLA de 20 min a conversa deveria alertar uma vez: n=%d err=%v", n, err)
	}
}
