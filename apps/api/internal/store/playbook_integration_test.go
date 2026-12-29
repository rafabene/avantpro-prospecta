//go:build integration

package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

// playbookDeTeste é um playbook completo e válido no formato da ADR-024: a configuração, uma pergunta
// de cada tipo, um texto `service` e um `utility`, palavras-chave e um número de teste. A pergunta
// fechada de **lista fixa** traz as alternativas; a de **derivado** não — ela só declara a fonte. É a
// massa que a #99 vai semear a partir de `negocio/roteiros.md`.
func playbookDeTeste() Playbook {
	latitude, longitude := -23.5613, -46.6558
	return Playbook{
		AvaliacaoIdadeMin: 3,
		AvaliacaoIdadeMax: 5,
		RetornoMeses:      6,
		Latitude:          &latitude,
		Longitude:         &longitude,
		LinkMapa:          "https://maps.example/escola",
		Perguntas: []Pergunta{
			// Aberta: texto livre, sem fonte e sem alternativa.
			{Ordem: 1, Nome: "q_nome", Texto: "E o nome de quem vai dançar?", TipoResposta: "aberta"},
			// Fechada de derivado: as modalidades vêm do sistema, não se copiam.
			{Ordem: 2, Nome: "q_modalidade", Texto: "O interesse é mais Ballet ou Jazz?",
				TipoResposta: "fechada", FonteAlternativas: "modalidades"},
			// Fechada de lista fixa: as alternativas são dado da escola, com `escolha_id` (a chave do
			// fluxo, que vem do payload e sobrevive à edição) e rótulo.
			{Ordem: 3, Nome: "q_horario", Texto: "Qual horário funciona melhor?",
				TipoResposta: "fechada", FonteAlternativas: "lista_fixa",
				Alternativas: []OpcaoPergunta{
					{EscolhaID: "h1", Ordem: 1, Rotulo: "Segunda 18h"},
					{EscolhaID: "h2", Ordem: 2, Rotulo: "Quarta 17h"},
				}},
		},
		Mensagens: []MensagemPlaybook{
			{Nome: "boas_vindas", Texto: "Olá! Que bom que você pensou na gente 💛", Categoria: "service"},
			{Nome: "lembrete_d_0", Texto: "Bom dia! Hoje é o dia da aula experimental.", Categoria: "utility"},
		},
		PalavrasChave: []string{"BALLET", "JAZZ"},
		NumerosTeste:  []string{"+5511900000000"},
	}
}

// A migração da 0010 sobe, o `up` repetido é no-op, o `down` reverte **só ela** — a 0009 é a base —, e
// o `up` a reaplica: o ciclo fecha. A prova é o que a 0010 tira e põe: a `version` sai do playbook, o
// tipo e a fonte entram na pergunta, e a `opcao_pergunta` nasce.
func TestPlaybookMigracaoSobeReaplicaEDesce(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	dsn := startPostgres(t)

	tabelas := []string{"playbook", "pergunta", "opcao_pergunta", "mensagem_playbook", "palavra_chave", "numero_teste"}

	if err := Aplicar(ctx, dsn, Migracoes(), "up"); err != nil {
		t.Fatalf("up: %v", err)
	}
	for _, tabela := range tabelas {
		if !existsTable(t, ctx, dsn, tabela) {
			t.Fatalf("o up deveria criar %s", tabela)
		}
	}
	// O playbook não tem mais versão, e ganhou o índice da linha única (ADR-024).
	if existsColumn(t, ctx, dsn, "playbook", "version") {
		t.Fatal("o playbook não deve mais ter coluna version")
	}
	if !existsIndex(t, ctx, dsn, "uniq_playbook_singleton") {
		t.Fatal("o up deveria criar o índice da linha única do playbook")
	}
	// A pergunta declara o que espera (#239).
	for _, coluna := range []string{"tipo_resposta", "fonte_alternativas"} {
		if !existsColumn(t, ctx, dsn, "pergunta", coluna) {
			t.Fatalf("a pergunta deveria ter a coluna %s", coluna)
		}
	}

	// `up` de novo é no-op: o goose registra a versão e não roda a migração duas vezes.
	if err := Aplicar(ctx, dsn, Migracoes(), "up"); err != nil {
		t.Fatalf("up repetido: %v", err)
	}

	// `down` reverte a 0010, e só ela: a `opcao_pergunta` some, o tipo sai da pergunta, e a `version`
	// volta (o estado da 0009).
	if err := Aplicar(ctx, dsn, Migracoes(), "down"); err != nil {
		t.Fatalf("down: %v", err)
	}
	if existsTable(t, ctx, dsn, "opcao_pergunta") {
		t.Fatal("o down deveria derrubar opcao_pergunta")
	}
	if existsColumn(t, ctx, dsn, "pergunta", "tipo_resposta") {
		t.Fatal("o down deveria tirar o tipo da pergunta")
	}
	if !existsColumn(t, ctx, dsn, "playbook", "version") {
		t.Fatal("o down deveria restaurar a versão do playbook")
	}

	// Reaplicar depois de reverter: o ciclo precisa fechar.
	if err := Aplicar(ctx, dsn, Migracoes(), "up"); err != nil {
		t.Fatalf("reaplicar: %v", err)
	}
	if !existsTable(t, ctx, dsn, "opcao_pergunta") {
		t.Fatal("o up deveria recriar opcao_pergunta")
	}
}

// O playbook é **uma linha só** (ADR-024, regra 2): gravar duas vezes — a criação e a edição — não
// acumula linha nem versão. Não há histórico: o que a segunda gravação deixa é o playbook da escola.
func TestPlaybookEhUmaLinhaSo(t *testing.T) {
	db, ctx := bancoMigrado(t)
	admin := inserirUsuario(t, db, "dona@escola.test", "admin", true)

	if err := db.SubstituirPlaybook(ctx, playbookDeTeste(), AuditEvent{AtorID: admin}); err != nil {
		t.Fatalf("gravar o playbook: %v", err)
	}

	editado := playbookDeTeste()
	editado.Perguntas[0].Texto = "Qual é o nome de quem vai dançar?"
	if err := db.SubstituirPlaybook(ctx, editado, AuditEvent{AtorID: admin}); err != nil {
		t.Fatalf("editar o playbook: %v", err)
	}

	if linhas := contar(t, ctx, db, "playbook"); linhas != 1 {
		t.Fatalf("o playbook é uma linha só, veio %d", linhas)
	}

	// E não há versão: a coluna deixou de existir (a prova de que não se acumulam versões).
	var temVersao bool
	if err := db.Pool.QueryRow(ctx, `
		select exists (
			select 1 from information_schema.columns
			where table_schema = 'public' and table_name = 'playbook' and column_name = 'version'
		)`).Scan(&temVersao); err != nil {
		t.Fatalf("consultar a coluna version: %v", err)
	}
	if temVersao {
		t.Fatal("o playbook não deve mais ter versão")
	}
}

// O `escolha_id` é a chave do **fluxo** e vem do payload: uma edição que não toca na alternativa não
// o regera, então quem está no meio de uma qualificação continua com a escolha válida. O id da linha
// pode mudar a cada gravação; o do fluxo, não.
func TestEscolhaIDSobreviveAEdicao(t *testing.T) {
	db, ctx := bancoMigrado(t)
	admin := inserirUsuario(t, db, "dona@escola.test", "admin", true)

	if err := db.SubstituirPlaybook(ctx, playbookDeTeste(), AuditEvent{AtorID: admin}); err != nil {
		t.Fatalf("substituir o playbook: %v", err)
	}
	// A edição mexe num texto e reenvia as **mesmas** escolhas — é o que a tela faz.
	editado := playbookDeTeste()
	editado.Mensagens[0].Texto = "Oi! Que bom te ver por aqui 💛"
	if err := db.SubstituirPlaybook(ctx, editado, AuditEvent{AtorID: admin}); err != nil {
		t.Fatalf("editar o playbook: %v", err)
	}

	lido, err := db.LerPlaybook(ctx)
	if err != nil {
		t.Fatalf("ler o playbook: %v", err)
	}
	var horario Pergunta
	for _, p := range lido.Perguntas {
		if p.Nome == "q_horario" {
			horario = p
		}
	}
	if len(horario.Alternativas) != 2 ||
		horario.Alternativas[0].EscolhaID != "h1" || horario.Alternativas[1].EscolhaID != "h2" {
		t.Fatalf("o escolha_id deveria sobreviver à edição: %+v", horario.Alternativas)
	}
}

// A ida e a volta: o que a porta de escrita grava é o que a leitura — **sem id** — devolve, com a
// configuração, as perguntas em ordem e a **declaração do que esperam** (#239): a aberta sem
// alternativa, a derivada sem copiar a alternativa, e a de lista fixa com id e rótulo.
func TestGravarELerPlaybook(t *testing.T) {
	db, ctx := bancoMigrado(t)
	admin := inserirUsuario(t, db, "dona@escola.test", "admin", true)

	if err := db.SubstituirPlaybook(ctx, playbookDeTeste(), AuditEvent{AtorID: admin}); err != nil {
		t.Fatalf("gravar o playbook: %v", err)
	}

	lido, err := db.LerPlaybook(ctx)
	if err != nil {
		t.Fatalf("ler o playbook: %v", err)
	}

	if lido.ID == "" {
		t.Fatal("a leitura deveria trazer o id do playbook único")
	}
	if lido.AvaliacaoIdadeMin != 3 || lido.AvaliacaoIdadeMax != 5 {
		t.Errorf("faixa de avaliação: veio %d..%d", lido.AvaliacaoIdadeMin, lido.AvaliacaoIdadeMax)
	}
	if lido.RetornoMeses != 6 {
		t.Errorf("prazo de retorno: veio %d", lido.RetornoMeses)
	}
	if lido.Latitude == nil || *lido.Latitude != -23.5613 || lido.Longitude == nil || *lido.Longitude != -46.6558 {
		t.Errorf("coordenadas: veio (%v, %v)", lido.Latitude, lido.Longitude)
	}
	if lido.LinkMapa != "https://maps.example/escola" {
		t.Errorf("link do mapa: veio %q", lido.LinkMapa)
	}

	// As perguntas voltam **em ordem**, e não na ordem de inserção.
	if len(lido.Perguntas) != 3 || lido.Perguntas[0].Nome != "q_nome" || lido.Perguntas[2].Ordem != 3 {
		t.Fatalf("perguntas: veio %+v", lido.Perguntas)
	}
	porNome := map[string]Pergunta{}
	for _, p := range lido.Perguntas {
		porNome[p.Nome] = p
	}

	// Aberta: sem fonte e sem alternativa.
	if q := porNome["q_nome"]; q.TipoResposta != "aberta" || q.FonteAlternativas != "" || len(q.Alternativas) != 0 {
		t.Errorf("q_nome: veio tipo=%q fonte=%q alternativas=%d", q.TipoResposta, q.FonteAlternativas, len(q.Alternativas))
	}
	// Fechada de derivado: declara a fonte e **não** copia alternativa — quem manda na vaga é a turma.
	if q := porNome["q_modalidade"]; q.TipoResposta != "fechada" || q.FonteAlternativas != "modalidades" || len(q.Alternativas) != 0 {
		t.Errorf("q_modalidade: veio tipo=%q fonte=%q alternativas=%d", q.TipoResposta, q.FonteAlternativas, len(q.Alternativas))
	}
	// Fechada de lista fixa: guarda as alternativas com **id e rótulo**, em ordem.
	horario := porNome["q_horario"]
	if horario.TipoResposta != "fechada" || horario.FonteAlternativas != "lista_fixa" {
		t.Fatalf("q_horario: veio tipo=%q fonte=%q", horario.TipoResposta, horario.FonteAlternativas)
	}
	if len(horario.Alternativas) != 2 {
		t.Fatalf("q_horario deveria ter 2 alternativas, veio %d", len(horario.Alternativas))
	}
	if a := horario.Alternativas[0]; a.ID == "" || a.EscolhaID != "h1" || a.Ordem != 1 || a.Rotulo != "Segunda 18h" {
		t.Errorf("alternativa 1: veio id=%q escolha=%q ordem=%d rótulo=%q", a.ID, a.EscolhaID, a.Ordem, a.Rotulo)
	}
	if a := horario.Alternativas[1]; a.ID == "" || a.EscolhaID != "h2" || a.Ordem != 2 || a.Rotulo != "Quarta 17h" {
		t.Errorf("alternativa 2: veio id=%q escolha=%q ordem=%d rótulo=%q", a.ID, a.EscolhaID, a.Ordem, a.Rotulo)
	}

	// Os textos, com a categoria de cada um.
	porTexto := map[string]MensagemPlaybook{}
	for _, m := range lido.Mensagens {
		porTexto[m.Nome] = m
	}
	if got := porTexto["boas_vindas"]; got.Categoria != "service" {
		t.Errorf("boas_vindas deveria ser service, veio %q", got.Categoria)
	}
	if got := porTexto["lembrete_d_0"]; got.Categoria != "utility" {
		t.Errorf("lembrete_d_0 deveria ser utility, veio %q", got.Categoria)
	}
	if len(lido.PalavrasChave) != 2 || lido.PalavrasChave[0] != "BALLET" || lido.PalavrasChave[1] != "JAZZ" {
		t.Errorf("palavras-chave: veio %v", lido.PalavrasChave)
	}
	if len(lido.NumerosTeste) != 1 || lido.NumerosTeste[0] != "+5511900000000" {
		t.Errorf("números de teste: veio %v", lido.NumerosTeste)
	}
}

// A escola sem mapa: a ausência das coordenadas é guardada como nula, e **não** como (0,0).
func TestPlaybookSemMapaGuardaNulo(t *testing.T) {
	db, ctx := bancoMigrado(t)
	admin := inserirUsuario(t, db, "dona@escola.test", "admin", true)

	pb := playbookDeTeste()
	pb.Latitude, pb.Longitude = nil, nil

	if err := db.SubstituirPlaybook(ctx, pb, AuditEvent{AtorID: admin}); err != nil {
		t.Fatalf("gravar o playbook: %v", err)
	}
	lido, err := db.LerPlaybook(ctx)
	if err != nil {
		t.Fatalf("ler o playbook: %v", err)
	}
	if lido.Latitude != nil || lido.Longitude != nil {
		t.Errorf("sem mapa, as coordenadas deveriam ser nulas: veio (%v, %v)", lido.Latitude, lido.Longitude)
	}
}

// Sem playbook ainda — a migração não semeia — a leitura é ausência, não falha de banco.
func TestLerPlaybookSemPlaybookEhNotFound(t *testing.T) {
	db, ctx := bancoMigrado(t)

	if _, err := db.LerPlaybook(ctx); err != ErrNotFound {
		t.Fatalf("esperava ErrNotFound, veio %v", err)
	}
}

// Cada edição é um **ato auditado** (ADR-024, regra 3): a linha da trilha grava quem mudou, com o
// antes → depois compacto no motivo — e uma edição que não muda nada não é ato.
func TestEditarPlaybookEhAtoAuditado(t *testing.T) {
	db, ctx := bancoMigrado(t)
	admin := inserirUsuario(t, db, "dona@escola.test", "admin", true)

	// A primeira gravação cria o playbook; a segunda o edita.
	if err := db.SubstituirPlaybook(ctx, playbookDeTeste(), AuditEvent{AtorID: admin, RequestID: "req-playbook"}); err != nil {
		t.Fatalf("gravar o playbook: %v", err)
	}
	editado := playbookDeTeste()
	editado.Mensagens[0].Texto = "Oi! Que bom te ver por aqui 💛"
	if err := db.SubstituirPlaybook(ctx, editado, AuditEvent{AtorID: admin, RequestID: "req-playbook"}); err != nil {
		t.Fatalf("editar o playbook: %v", err)
	}

	// A edição grava o ator e o antes → depois (só o texto mudou, o número de textos é o mesmo).
	var ator, motivo, requestID string
	if err := db.Pool.QueryRow(ctx, `
		select actor_id, reason, request_id from audit_log
		where action = $1
		order by created_at desc, id desc
		limit 1`, ActionPlaybookAlterado).Scan(&ator, &motivo, &requestID); err != nil {
		t.Fatalf("a edição precisa de auditoria: %v", err)
	}
	if ator != admin {
		t.Fatalf("o ator deveria ser o admin, veio %s", ator)
	}
	if motivo != "textos alterados" {
		t.Fatalf("o motivo deveria ser o antes → depois compacto, veio %q", motivo)
	}
	if requestID != "req-playbook" {
		t.Fatalf("o request_id deveria cruzar a trilha com o log, veio %q", requestID)
	}

	// A mesma edição de novo não muda nada: não escreve nem audita (ato é mudança, ADR-018).
	if err := db.SubstituirPlaybook(ctx, editado, AuditEvent{AtorID: admin}); err != nil {
		t.Fatalf("repetir a mesma edição: %v", err)
	}
	linhas := contar(t, ctx, db, "audit_log")
	if linhas != 2 {
		t.Fatalf("esperava 2 atos (criação e edição), veio %d", linhas)
	}
}

// As invariantes estruturais moram no banco, e o código com bug não as fura. Além das de sempre —
// categoria, ordem/nome, palavra-chave e segunda linha do playbook —, aqui vive a **invariante
// estrutural** da ADR-024: aberta não tem alternativa, e o derivado também não (a alternativa só
// existe para pergunta de lista fixa).
func TestPlaybookRecusaDadoEstruturalmenteInvalido(t *testing.T) {
	db, ctx := bancoMigrado(t)
	admin := inserirUsuario(t, db, "dona@escola.test", "admin", true)

	if err := db.SubstituirPlaybook(ctx, playbookDeTeste(), AuditEvent{AtorID: admin}); err != nil {
		t.Fatalf("gravar o playbook: %v", err)
	}
	pb, err := db.LerPlaybook(ctx)
	if err != nil {
		t.Fatalf("ler o playbook: %v", err)
	}
	perguntaPorNome := map[string]string{}
	for _, p := range pb.Perguntas {
		perguntaPorNome[p.Nome] = p.ID
	}

	// Um id fixo para as linhas cruas dos casos; o valor não importa, só não colidir.
	const fixo = "'00000000-0000-0000-0000-000000000001'"

	casos := []struct {
		nome  string
		query string
		args  []any
	}{
		{
			"categoria fora da lista",
			`insert into mensagem_playbook (id, playbook_id, nome, texto, categoria)
			 values (` + fixo + `, $1, 'x', 'y', 'promocao')`,
			[]any{pb.ID},
		},
		{
			"nome de texto repetido",
			`insert into mensagem_playbook (id, playbook_id, nome, texto, categoria)
			 values (` + fixo + `, $1, 'boas_vindas', 'y', 'service')`,
			[]any{pb.ID},
		},
		{
			"ordem de pergunta repetida",
			`insert into pergunta (id, playbook_id, ordem, nome, texto, tipo_resposta)
			 values (` + fixo + `, $1, 1, 'q_outra', 'x', 'aberta')`,
			[]any{pb.ID},
		},
		{
			"nome de pergunta repetido",
			`insert into pergunta (id, playbook_id, ordem, nome, texto, tipo_resposta)
			 values (` + fixo + `, $1, 99, 'q_nome', 'x', 'aberta')`,
			[]any{pb.ID},
		},
		{
			"palavra-chave repetida",
			`insert into palavra_chave (id, playbook_id, palavra)
			 values (` + fixo + `, $1, 'BALLET')`,
			[]any{pb.ID},
		},
		{
			"segunda linha de playbook (a linha é única)",
			`insert into playbook (id, avaliacao_idade_min, avaliacao_idade_max, retorno_meses)
			 values (` + fixo + `, 3, 5, 6)`,
			nil,
		},
		{
			"tipo de resposta fora da lista",
			`insert into pergunta (id, playbook_id, ordem, nome, texto, tipo_resposta)
			 values (` + fixo + `, $1, 90, 'q_tipo', 'x', 'indefinida')`,
			[]any{pb.ID},
		},
		{
			"fechada sem fonte de alternativas",
			`insert into pergunta (id, playbook_id, ordem, nome, texto, tipo_resposta, fonte_alternativas)
			 values (` + fixo + `, $1, 91, 'q_fechada', 'x', 'fechada', null)`,
			[]any{pb.ID},
		},
		{
			"aberta com fonte de alternativas",
			`insert into pergunta (id, playbook_id, ordem, nome, texto, tipo_resposta, fonte_alternativas)
			 values (` + fixo + `, $1, 92, 'q_aberta_fonte', 'x', 'aberta', 'lista_fixa')`,
			[]any{pb.ID},
		},
		{
			"fonte de alternativas fora da lista",
			`insert into pergunta (id, playbook_id, ordem, nome, texto, tipo_resposta, fonte_alternativas)
			 values (` + fixo + `, $1, 93, 'q_fonte', 'x', 'fechada', 'whatsapp')`,
			[]any{pb.ID},
		},
		{
			"alternativa em pergunta aberta",
			`insert into opcao_pergunta (id, pergunta_id, escolha_id, ordem, rotulo)
			 values (` + fixo + `, $1, 'x', 1, 'Ballet')`,
			[]any{perguntaPorNome["q_nome"]},
		},
		{
			"alternativa em pergunta de derivado",
			`insert into opcao_pergunta (id, pergunta_id, escolha_id, ordem, rotulo)
			 values (` + fixo + `, $1, 'x', 1, 'Ballet')`,
			[]any{perguntaPorNome["q_modalidade"]},
		},
		{
			"ordem de alternativa repetida",
			`insert into opcao_pergunta (id, pergunta_id, escolha_id, ordem, rotulo)
			 values (` + fixo + `, $1, 'z', 1, 'Sexta 19h')`,
			[]any{perguntaPorNome["q_horario"]},
		},
		{
			"rótulo de alternativa repetido",
			`insert into opcao_pergunta (id, pergunta_id, escolha_id, ordem, rotulo)
			 values (` + fixo + `, $1, 'z', 9, 'Segunda 18h')`,
			[]any{perguntaPorNome["q_horario"]},
		},
		{
			"escolha_id de alternativa repetido",
			`insert into opcao_pergunta (id, pergunta_id, escolha_id, ordem, rotulo)
			 values (` + fixo + `, $1, 'h1', 9, 'Sexta 19h')`,
			[]any{perguntaPorNome["q_horario"]},
		},
	}

	for _, c := range casos {
		t.Run(c.nome, func(t *testing.T) {
			if _, err := db.Pool.Exec(ctx, c.query, c.args...); err == nil {
				t.Errorf("o banco deveria recusar: %s", c.nome)
			}
		})
	}
}

// As invariantes da **configuração** do playbook são `CHECK`, e o código com bug não as fura: faixa
// invertida, prazo não positivo e coordenada solta são recusados na inserção (a tabela ainda vazia
// deixa o `CHECK` falar, sem o índice da linha única atrapalhar).
func TestPlaybookRecusaConfigInvalida(t *testing.T) {
	db, ctx := bancoMigrado(t)

	const fixo = "'00000000-0000-0000-0000-000000000002'"

	casos := []struct {
		nome  string
		query string
	}{
		{
			"faixa de avaliação invertida",
			`insert into playbook (id, avaliacao_idade_min, avaliacao_idade_max, retorno_meses)
			 values (` + fixo + `, 6, 3, 6)`,
		},
		{
			"prazo de retorno não positivo",
			`insert into playbook (id, avaliacao_idade_min, avaliacao_idade_max, retorno_meses)
			 values (` + fixo + `, 3, 5, 0)`,
		},
		{
			"coordenada solta (latitude sem longitude)",
			`insert into playbook (id, avaliacao_idade_min, avaliacao_idade_max, retorno_meses, latitude)
			 values (` + fixo + `, 3, 5, 6, -23.5)`,
		},
	}

	for _, c := range casos {
		t.Run(c.nome, func(t *testing.T) {
			if _, err := db.Pool.Exec(ctx, c.query); err == nil {
				t.Errorf("o banco deveria recusar: %s", c.nome)
			}
		})
	}
}

// A recusa é **antes de qualquer escrita** (ADR-024, regra 6): um playbook com violação não grava e
// não audita, e o que já estava lá continua inteiro. Prova o critério de aceite da #97 no caminho de
// escrita — `SubstituirPlaybook` —, e não só na função de validação.
func TestSubstituirPlaybookComViolacaoNaoGravaNemAudita(t *testing.T) {
	db, ctx := bancoMigrado(t)
	admin := inserirUsuario(t, db, "dona@escola.test", "admin", true)

	// Um playbook válido já gravado: é o "antes" que a recusa não pode tocar.
	if err := db.SubstituirPlaybook(ctx, playbookDeTeste(), AuditEvent{AtorID: admin}); err != nil {
		t.Fatalf("gravar o playbook: %v", err)
	}
	trilhaAntes := contar(t, ctx, db, "audit_log")

	// O envio inválido: duas palavras-chave que colidem depois de ignorar caixa.
	invalido := playbookDeTeste()
	invalido.PalavrasChave = []string{"BALLET", "ballet"}
	err := db.SubstituirPlaybook(ctx, invalido, AuditEvent{AtorID: admin})

	var recusa *PlaybookInvalido
	if !errors.As(err, &recusa) {
		t.Fatalf("esperava PlaybookInvalido, veio %v", err)
	}
	if len(recusa.Violacoes) == 0 || recusa.Violacoes[0].Codigo != "PALAVRA_CHAVE_AMBIGUA" {
		t.Fatalf("a violação deveria ser de palavra-chave ambígua: %+v", recusa.Violacoes)
	}

	// Nada mudou: as palavras-chave continuam as do playbook gravado, e a trilha não ganhou ato.
	lido, err := db.LerPlaybook(ctx)
	if err != nil {
		t.Fatalf("ler o playbook: %v", err)
	}
	if len(lido.PalavrasChave) != 2 || lido.PalavrasChave[0] != "BALLET" || lido.PalavrasChave[1] != "JAZZ" {
		t.Fatalf("o playbook gravado não podia mudar: veio %v", lido.PalavrasChave)
	}
	if trilhaDepois := contar(t, ctx, db, "audit_log"); trilhaDepois != trilhaAntes {
		t.Fatalf("a recusa não pode auditar: a trilha foi de %d para %d", trilhaAntes, trilhaDepois)
	}
}

// Antes de existir playbook, a recusa não pode **criar** a linha: a validação acontece antes do
// `insert`, e a leitura segue sem playbook — ausência, e não meio-editado.
func TestSubstituirPlaybookComViolacaoNaoCriaOLivro(t *testing.T) {
	db, ctx := bancoMigrado(t)
	admin := inserirUsuario(t, db, "dona@escola.test", "admin", true)

	invalido := playbookDeTeste()
	invalido.Mensagens[0].Categoria = ""
	err := db.SubstituirPlaybook(ctx, invalido, AuditEvent{AtorID: admin})

	var recusa *PlaybookInvalido
	if !errors.As(err, &recusa) {
		t.Fatalf("esperava PlaybookInvalido, veio %v", err)
	}
	if linhas := contar(t, ctx, db, "playbook"); linhas != 0 {
		t.Fatalf("a recusa não podia criar o playbook, veio %d linha(s)", linhas)
	}
	if _, err := db.LerPlaybook(ctx); err != ErrNotFound {
		t.Fatalf("sem playbook gravado, a leitura deveria ser ErrNotFound, veio %v", err)
	}
}
