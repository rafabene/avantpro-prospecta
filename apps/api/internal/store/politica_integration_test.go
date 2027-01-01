//go:build integration

package store

import (
	"context"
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

// A #100 troca o dado de lugar: o SLA e o horário saem das tabelas provisórias (`politica_atendimento`,
// `horario_atendimento`) e passam para o playbook. A prova é o ciclo inteiro — o `up` **move o dado** (os
// 20 min e as dez faixas) e derruba as tabelas antigas, o `up` repetido é no-op, e o `down` **devolve o
// dado** para as tabelas antigas. O `down` importa tanto quanto o `up`: mover sem voltar perderia a
// política da escola no `up → down → up`.
func TestHorarioESLANoPlaybookMigracaoSobeReaplicaEDesce(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	dsn := startPostgres(t)

	if err := Aplicar(ctx, dsn, Migracoes(), "up"); err != nil {
		t.Fatalf("up: %v", err)
	}
	db, err := Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("conectar: %v", err)
	}
	t.Cleanup(db.Close)

	slaDoPlaybook := func() int {
		t.Helper()
		var sla int
		if err := db.Pool.QueryRow(ctx, `select sla_minutos from playbook`).Scan(&sla); err != nil {
			t.Fatalf("ler o SLA do playbook: %v", err)
		}
		return sla
	}

	// O dado migrou: as dez faixas e os 20 min estão no playbook.
	if veio := contar(t, ctx, db, "horario_do_playbook"); veio != 10 {
		t.Fatalf("o horário deveria ter ido para o playbook com 10 faixas, veio %d", veio)
	}
	if sla := slaDoPlaybook(); sla != 20 {
		t.Fatalf("o SLA de 20 min deveria ter migrado, veio %d", sla)
	}
	// E as tabelas provisórias saíram.
	for _, tabela := range []string{"horario_atendimento", "politica_atendimento"} {
		if existsTable(t, ctx, dsn, tabela) {
			t.Fatalf("a tabela provisória %s não deveria mais existir", tabela)
		}
	}

	// `up` de novo é no-op: a migração não duplica as faixas nem reescreve o SLA.
	if err := Aplicar(ctx, dsn, Migracoes(), "up"); err != nil {
		t.Fatalf("up repetido: %v", err)
	}
	if veio := contar(t, ctx, db, "horario_do_playbook"); veio != 10 {
		t.Fatalf("o up repetido não podia duplicar as faixas, veio %d", veio)
	}

	// O `down` devolve as tabelas antigas **com o dado**: as dez faixas e os 20 min voltam. Ele reverte
	// **uma** migração por vez, a última aplicada; as que vierem depois da 0013 (hoje, a 0015 dos
	// marcadores) saem antes, e o laço para quando a `horario_atendimento` volta. É o que mantém o teste
	// alheio ao número de migrações — foi o que a 0011, e agora a 0015, quebraram nele.
	for i := 0; !existsTable(t, ctx, dsn, "horario_atendimento"); i++ {
		if i > 10 {
			t.Fatal("o `down` não chegou à 0013")
		}
		if err := Aplicar(ctx, dsn, Migracoes(), "down"); err != nil {
			t.Fatalf("down %d: %v", i+1, err)
		}
	}
	for _, tabela := range []string{"horario_atendimento", "politica_atendimento"} {
		if !existsTable(t, ctx, dsn, tabela) {
			t.Fatalf("o down deveria recriar %s", tabela)
		}
	}
	if veio := contar(t, ctx, db, "horario_atendimento"); veio != 10 {
		t.Fatalf("o down deveria devolver as 10 faixas, veio %d", veio)
	}
	var slaDeVolta int
	if err := db.Pool.QueryRow(ctx, `select sla_minutos from politica_atendimento where id = 1`).Scan(&slaDeVolta); err != nil {
		t.Fatalf("ler o SLA devolvido: %v", err)
	}
	if slaDeVolta != 20 {
		t.Fatalf("o down deveria devolver os 20 min, veio %d", slaDeVolta)
	}
	if existsTable(t, ctx, dsn, "horario_do_playbook") {
		t.Fatal("o down deveria derrubar a horario_do_playbook")
	}
	if existsColumn(t, ctx, dsn, "playbook", "sla_minutos") {
		t.Fatal("o down deveria tirar a coluna sla_minutos do playbook")
	}

	// Reaplicar: o ciclo fecha, e o dado volta para o playbook.
	if err := Aplicar(ctx, dsn, Migracoes(), "up"); err != nil {
		t.Fatalf("reaplicar: %v", err)
	}
	if veio := contar(t, ctx, db, "horario_do_playbook"); veio != 10 {
		t.Fatalf("reaplicar deveria devolver as 10 faixas ao playbook, veio %d", veio)
	}
	if sla := slaDoPlaybook(); sla != 20 {
		t.Fatalf("reaplicar deveria devolver os 20 min, veio %d", sla)
	}
}

// O critério de aceite da #100: o horário é **dado do playbook**, e mexer nele muda o **relógio do SLA**.
// A faixa é trocada na própria `horario_do_playbook` — que é onde ela mora —, e a leitura seguinte já
// responde diferente: não há cópia do horário no código.
func TestMudarOHorarioNoPlaybookMudaORelogioDoSLA(t *testing.T) {
	db, ctx := bancoMigrado(t)
	fuso := escola(t, "America/Sao_Paulo")
	playbookID := idDoPlaybook(t, ctx, db)

	// Um expediente só de segunda, das 08h às 12h: fora dele o relógio do SLA não anda.
	if _, err := db.Pool.Exec(ctx, `delete from horario_do_playbook`); err != nil {
		t.Fatalf("limpar o horário: %v", err)
	}
	if _, err := db.Pool.Exec(ctx, `
		insert into horario_do_playbook (playbook_id, dia_da_semana, inicio, fim) values ($1, 1, 480, 720)`,
		playbookID); err != nil {
		t.Fatalf("gravar a faixa no playbook: %v", err)
	}

	// A espera útil das 10h de segunda às 11h, lida do playbook a cada vez.
	relogio := func() time.Duration {
		t.Helper()
		politica, err := db.PoliticaDeAtendimento(ctx, fuso)
		if err != nil {
			t.Fatalf("ler a política: %v", err)
		}
		return politica.EsperaUtil(segundaNaEscola(t, 10, 0), segundaNaEscola(t, 11, 0))
	}
	if veio := relogio(); veio != time.Hour {
		t.Fatalf("com a faixa 08h–12h, a espera das 10h às 11h é 1h, veio %s", veio)
	}

	// A escola **encurta a faixa** no playbook (08h–10h30): das 10h às 11h só contam 30 minutos.
	if _, err := db.Pool.Exec(ctx, `
		update horario_do_playbook set fim = 630 where playbook_id = $1 and dia_da_semana = 1`,
		playbookID); err != nil {
		t.Fatalf("mudar a faixa no playbook: %v", err)
	}
	if veio := relogio(); veio != 30*time.Minute {
		t.Fatalf("mudar o horário no playbook deveria mudar o relógio do SLA: esperava 30m, veio %s", veio)
	}

	// E a escrita da política vai parar na **mesma** tabela do playbook: o PUT substitui as faixas de lá.
	admin := inserirUsuario(t, db, "dona@escola.test", "admin", true)
	if err := db.SubstituirPoliticaDeAtendimento(ctx,
		[]Faixa{{DiaDaSemana: time.Monday, Inicio: 8 * 60, Fim: 18 * 60}}, 20*time.Minute,
		AuditEvent{AtorID: admin}); err != nil {
		t.Fatalf("gravar a política: %v", err)
	}
	if veio := contar(t, ctx, db, "horario_do_playbook"); veio != 1 {
		t.Fatalf("a faixa da política deveria morar no playbook, veio %d faixa(s)", veio)
	}
	if veio := relogio(); veio != time.Hour {
		t.Fatalf("com a faixa 08h–18h, a espera das 10h às 11h volta a ser 1h, veio %s", veio)
	}
}

// A sutileza do #100: o playbook tem **dois escritores** — o roteiro (`SubstituirPlaybook`) e a política
// (`SubstituirPoliticaDeAtendimento`) —, e um não pode apagar o dado do outro. Este é o sentido "salvar o
// playbook não mexe na política": depois de trocar o roteiro inteiro, o horário e o SLA continuam os que
// a política gravou. O que garante é o `apagarConteudo` não listar a `horario_do_playbook` e o `update` da
// configuração não tocar o `sla_minutos`.
func TestSalvarPlaybookNaoMexeNaPolitica(t *testing.T) {
	db, ctx := bancoMigrado(t)
	fuso := escola(t, "America/Sao_Paulo")
	admin := inserirUsuario(t, db, "dona@escola.test", "admin", true)

	// A política gravada pela tela: uma faixa de terça e SLA de 45 min.
	if err := db.SubstituirPoliticaDeAtendimento(ctx,
		[]Faixa{{DiaDaSemana: time.Tuesday, Inicio: 9 * 60, Fim: 13 * 60}}, 45*time.Minute,
		AuditEvent{AtorID: admin}); err != nil {
		t.Fatalf("gravar a política: %v", err)
	}

	// A escola salva o roteiro inteiro por cima do seed.
	if err := db.SubstituirPlaybook(ctx, playbookDeTeste(), AuditEvent{AtorID: admin}); err != nil {
		t.Fatalf("salvar o playbook: %v", err)
	}

	// A política continua a mesma: as faixas, o SLA e a leitura.
	if veio := contar(t, ctx, db, "horario_do_playbook"); veio != 1 {
		t.Fatalf("o playbook não podia apagar o horário: veio %d faixa(s)", veio)
	}
	politica, err := db.PoliticaDeAtendimento(ctx, fuso)
	if err != nil {
		t.Fatalf("ler a política: %v", err)
	}
	if politica.SLA != 45*time.Minute {
		t.Fatalf("o playbook não podia apagar o SLA: veio %v", politica.SLA)
	}
	if faixas := politica.Horario.Faixas(); len(faixas) != 1 ||
		faixas[0].DiaDaSemana != time.Tuesday || faixas[0].Inicio != 9*60 || faixas[0].Fim != 13*60 {
		t.Fatalf("o playbook não podia mexer no horário: veio %+v", faixas)
	}
}

// O outro sentido da sutileza: salvar a política não mexe no **roteiro**. O playbook inteiro do seed —
// configuração, perguntas, textos, palavras-chave e textos da escola — continua de pé depois do PUT.
func TestSalvarPoliticaNaoMexeNoPlaybook(t *testing.T) {
	db, ctx := bancoMigrado(t)
	admin := inserirUsuario(t, db, "dona@escola.test", "admin", true)

	antes, err := db.LerPlaybook(ctx)
	if err != nil {
		t.Fatalf("ler o playbook do seed: %v", err)
	}

	if err := db.SubstituirPoliticaDeAtendimento(ctx,
		[]Faixa{{DiaDaSemana: time.Wednesday, Inicio: 8 * 60, Fim: 12 * 60}}, 30*time.Minute,
		AuditEvent{AtorID: admin}); err != nil {
		t.Fatalf("gravar a política: %v", err)
	}

	depois, err := db.LerPlaybook(ctx)
	if err != nil {
		t.Fatalf("reler o playbook: %v", err)
	}
	if depois.ID != antes.ID || depois.AvaliacaoIdadeMin != antes.AvaliacaoIdadeMin ||
		depois.AvaliacaoIdadeMax != antes.AvaliacaoIdadeMax || depois.RetornoMeses != antes.RetornoMeses ||
		depois.LinkMapa != antes.LinkMapa {
		t.Fatalf("a política não podia mexer na configuração: antes %+v, depois %+v", antes, depois)
	}
	if len(depois.Perguntas) != len(antes.Perguntas) || len(depois.Mensagens) != len(antes.Mensagens) ||
		len(depois.PalavrasChave) != len(antes.PalavrasChave) || len(depois.TextosDaEscola) != len(antes.TextosDaEscola) {
		t.Fatalf("a política não podia apagar o roteiro: %d perguntas, %d textos, %d palavras, %d textos da escola",
			len(depois.Perguntas), len(depois.Mensagens), len(depois.PalavrasChave), len(depois.TextosDaEscola))
	}
}
