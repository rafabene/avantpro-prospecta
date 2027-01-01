//go:build integration

package store

import (
	"context"
	"errors"
	"io/fs"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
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
		// Os textos da escola, com um marcador preenchido e um vazio: os dois são estado válido, e a ida e a
		// volta precisa devolver o valor como ele foi gravado — o vazio **inclusive**.
		TextosDaEscola: []TextoDaEscola{
			{Marcador: "ENDEREÇO", Valor: "Rua Exemplo, 100 — São Paulo"},
			{Marcador: "DURAÇÃO", Valor: ""},
		},
	}
}

// A migração da 0010 sobe, o `up` repetido é no-op, o `down` a reverte — a 0009 é a base —, e o `up` a
// reaplica: o ciclo fecha. A prova é o que a 0010 tira e põe: a `version` sai do playbook, o tipo e a
// fonte entram na pergunta, e a `opcao_pergunta` nasce.
//
// O `down` reverte **uma** migração por vez, a última aplicada: as que vierem depois da 0010 (hoje, a 0011
// da tabela e a 0012 do seed) saem antes, e o laço para quando a coluna da 0010 sai de cena. O teste fica
// alheio ao número de migrações — que foi o que a 0011 quebrou nele.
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

	// O `down` reverte **uma** migração por vez, a última aplicada, e o laço vai até a 0010 sair de cena — a
	// coluna que ela criou é o marco. Assim o teste não conta migrações: as que vierem depois dele (a 0011 e
	// a 0012, hoje) são revertidas antes, e o que ele veio provar continua sendo a 0010.
	for i := 0; existsColumn(t, ctx, dsn, "pergunta", "tipo_resposta"); i++ {
		if i > 20 {
			t.Fatal("o `down` não chegou à 0010")
		}
		if err := Aplicar(ctx, dsn, Migracoes(), "down"); err != nil {
			t.Fatalf("down %d: %v", i+1, err)
		}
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

// O critério de aceite da #99: **banco novo sobe com o playbook**. Quem o cria não é o caminho de escrita
// — é a migração (0012), com o roteiro de `negocio/roteiros.md`. O teste migra do zero, lê pelo mesmo
// `LerPlaybook` que a tela usa e prova duas coisas: a leitura **devolve** o playbook, e o que ela devolve
// **passa** na validação. A segunda importa tanto quanto a primeira: um seed inválido faria a tela abrir
// com o roteiro recusado, e a dívida da migração viraria defeito visível.
func TestSeedDoPlaybookSobeComOBancoNovo(t *testing.T) {
	db, ctx := bancoMigrado(t)

	pb, err := db.LerPlaybook(ctx)
	if err != nil {
		t.Fatalf("o banco novo deveria subir com o playbook: %v", err)
	}
	if violacoes := ValidarPlaybook(pb); len(violacoes) > 0 {
		t.Fatalf("o seed precisa passar na validação, veio %+v", violacoes)
	}

	// A configuração: a faixa e o prazo são decisão de produto; o dado da escola (o mapa) não entra.
	if pb.AvaliacaoIdadeMin != 3 || pb.AvaliacaoIdadeMax != 5 || pb.RetornoMeses != 6 {
		t.Errorf("configuração: veio %d..%d, retorno %d", pb.AvaliacaoIdadeMin, pb.AvaliacaoIdadeMax, pb.RetornoMeses)
	}
	if pb.Latitude != nil || pb.Longitude != nil || pb.LinkMapa != "" {
		t.Errorf("o dado da escola não entra no seed: veio (%v, %v) %q", pb.Latitude, pb.Longitude, pb.LinkMapa)
	}

	// As perguntas de qualificação, na ordem do fluxo, cada uma declarando o que espera.
	esperadas := []struct {
		nome, tipo, fonte string
		alternativas      int
	}{
		{"q_nome", "aberta", "", 0},
		{"q_modalidade", "fechada", "modalidades", 0},
		{"q_experiencia", "fechada", "lista_fixa", 2},
		{"q_horario", "fechada", "turmas", 0},
	}
	if len(pb.Perguntas) != len(esperadas) {
		t.Fatalf("perguntas: esperava %d, veio %d", len(esperadas), len(pb.Perguntas))
	}
	for i, quer := range esperadas {
		q := pb.Perguntas[i]
		if q.Ordem != i+1 || q.Nome != quer.nome || q.TipoResposta != quer.tipo ||
			q.FonteAlternativas != quer.fonte || len(q.Alternativas) != quer.alternativas {
			t.Errorf("pergunta %d: esperava %+v, veio ordem=%d nome=%q tipo=%q fonte=%q alternativas=%d",
				i+1, quer, q.Ordem, q.Nome, q.TipoResposta, q.FonteAlternativas, len(q.Alternativas))
		}
	}
	// A alternativa de lista fixa guarda os dois identificadores: o da linha (gerado) e o do fluxo, que é o
	// que sobrevive à edição e volta em `mensagem.escolha_id`.
	if a := pb.Perguntas[2].Alternativas; a[0].ID == "" || a[0].EscolhaID != "sim" || a[1].EscolhaID != "nao" {
		t.Errorf("as alternativas da q_experiencia: veio %+v", a)
	}

	// As mensagens, por categoria: o roteiro dá a categoria de cada envio, e o seed não a inventa.
	if len(pb.Mensagens) != 43 {
		t.Fatalf("mensagens: esperava 43, veio %d", len(pb.Mensagens))
	}
	porCategoria := map[string]int{}
	nomes := map[string]bool{}
	for _, m := range pb.Mensagens {
		porCategoria[m.Categoria]++
		nomes[m.Nome] = true
	}
	if porCategoria["service"] != 35 || porCategoria["utility"] != 5 || porCategoria["marketing"] != 3 {
		t.Errorf("mensagens por categoria: veio %v", porCategoria)
	}
	// As perguntas de qualificação não viram texto do playbook: o texto delas vive na `pergunta`.
	for _, nome := range []string{"q_nome", "q_modalidade", "q_experiencia", "q_horario"} {
		if nomes[nome] {
			t.Errorf("%q não deveria ser também uma mensagem do playbook", nome)
		}
	}
	for _, nome := range []string{"boas_vindas", "card_planos", "retorno_6_meses"} {
		if !nomes[nome] {
			t.Errorf("o seed deveria ter a mensagem %q", nome)
		}
	}

	// As palavras-chave de entrada, e nada de número de teste (o roteiro não implica nenhum).
	if len(pb.PalavrasChave) != 2 || pb.PalavrasChave[0] != "BALLET" || pb.PalavrasChave[1] != "JAZZ" {
		t.Errorf("palavras-chave: veio %v", pb.PalavrasChave)
	}
	if len(pb.NumerosTeste) != 0 {
		t.Errorf("números de teste: o seed não implica nenhum, veio %v", pb.NumerosTeste)
	}

	// Os textos da escola: os **nove** marcadores, um por vez. O seed os cria **vazios** — o dado é da
	// escola e não o temos —, e vazio é o que mantém a mensagem que usa o marcador parada (ADR-024,
	// regra 8). A exceção são os que a **0014** traz (o nome e o endereço), porque são os únicos dados
	// que **existem** hoje; a tela os torna editáveis — a mesma dívida do roteiro, paga pela tela.
	semeados := map[string]string{
		"ESCOLA":   "o Ballet Cynthia Ramos",
		"ENDEREÇO": "Rua L3, QD 3, Jardim Europa, Anápolis, Brazil 75094-580",
	}
	if len(pb.TextosDaEscola) != len(marcadoresDaEscola) {
		t.Fatalf("textos da escola: esperava %d, veio %d", len(marcadoresDaEscola), len(pb.TextosDaEscola))
	}
	porMarcador := map[string]string{}
	for _, t2 := range pb.TextosDaEscola {
		porMarcador[t2.Marcador] = t2.Valor
	}
	for _, marcador := range marcadoresDaEscola {
		valor, existe := porMarcador[marcador]
		if !existe {
			t.Errorf("o seed deveria semear o marcador %q", marcador)
			continue
		}
		if esperado, temDado := semeados[marcador]; temDado {
			if valor != esperado {
				t.Errorf("o dado semeado de %q veio %q, esperava %q", marcador, valor, esperado)
			}
			continue
		}
		if valor != "" {
			t.Errorf("o valor de %q é da escola, e o seed não o inventa: veio %q", marcador, valor)
		}
	}
}

// O ciclo `up → up no-op → down → up` da 0012. O `down` limpa **só o que ela criou** — a linha única e o
// seu conteúdo, endereçados pelo id fixo —, e as tabelas da 0009, da 0010 e da 0011 continuam de pé:
// reverter o seed não é desfazer o playbook como dado. Reaplicar devolve o roteiro inteiro, e não uma sobra.
func TestSeedDoPlaybookSobeReaplicaEDesce(t *testing.T) {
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

	if _, err := db.LerPlaybook(ctx); err != nil {
		t.Fatalf("o up deveria subir com o playbook: %v", err)
	}

	// `up` de novo é no-op: o goose registra a versão, e o seed não duplica.
	if err := Aplicar(ctx, dsn, Migracoes(), "up"); err != nil {
		t.Fatalf("up repetido: %v", err)
	}
	if linhas := contar(t, ctx, db, "playbook"); linhas != 1 {
		t.Fatalf("o up repetido não podia duplicar o playbook, veio %d linha(s)", linhas)
	}

	// O `down` reverte **uma** migração por vez, a última aplicada. O alvo é o seed (0012): as migrações
	// que vêm depois dele — hoje só a 0013, do horário e do SLA (#100) — saem antes, então o laço vai até
	// a leitura devolver `ErrNotFound`, em vez de contar migrações. O teste continua alheio ao número.
	for i := 0; ; i++ {
		if _, err := db.LerPlaybook(ctx); err == ErrNotFound {
			break
		}
		if i > 10 {
			t.Fatal("o down não chegou ao seed")
		}
		if err := Aplicar(ctx, dsn, Migracoes(), "down"); err != nil {
			t.Fatalf("down %d: %v", i+1, err)
		}
	}
	tabelasDoPlaybook := []string{"playbook", "pergunta", "opcao_pergunta", "mensagem_playbook", "palavra_chave", "texto_da_escola"}
	for _, tabela := range tabelasDoPlaybook {
		if !existsTable(t, ctx, dsn, tabela) {
			t.Fatalf("o down do seed não podia derrubar a tabela %s (ela é da 0009/0010/0011)", tabela)
		}
		if veio := contar(t, ctx, db, tabela); veio != 0 {
			t.Errorf("o down deveria esvaziar %s, veio %d linha(s)", tabela, veio)
		}
	}
	if _, err := db.LerPlaybook(ctx); err != ErrNotFound {
		t.Fatalf("sem seed, a leitura deveria ser ErrNotFound, veio %v", err)
	}

	// Reaplicar: o roteiro volta inteiro, e não pela metade.
	if err := Aplicar(ctx, dsn, Migracoes(), "up"); err != nil {
		t.Fatalf("reaplicar: %v", err)
	}
	contagens := map[string]int{"pergunta": 4, "opcao_pergunta": 2, "mensagem_playbook": 43, "palavra_chave": 2, "texto_da_escola": 9}
	for tabela, quero := range contagens {
		if veio := contar(t, ctx, db, tabela); veio != quero {
			t.Errorf("depois de reaplicar, %s: esperava %d, veio %d", tabela, quero, veio)
		}
	}
}

// O seed **não atropela** um playbook que já exista. Num banco de desenvolvimento onde a escola editou pela
// API antes desta migração, a linha é dela: a migração não pode falhar nem somar conteúdo ao roteiro dela.
// É o que a checagem de existência do `up` garante — e o motivo de ela ser uma **checagem**, e não um
// `on conflict do nothing` por tabela: o conteúdo aponta para o **id fixo** do seed, que neste banco não
// existiria, e a FK o recusaria.
func TestSeedDoPlaybookNaoSobrescrevePlaybookDaEscola(t *testing.T) {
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

	// A escola já tinha o dela: o playbook do seed sai (a cascata leva o conteúdo), e entra um com outro id
	// e outra configuração.
	if _, err := db.Pool.Exec(ctx, `delete from playbook`); err != nil {
		t.Fatalf("limpar o seed: %v", err)
	}
	const daEscola = "0190a000-0000-7000-8000-0000000000e5"
	if _, err := db.Pool.Exec(ctx, `
		insert into playbook (id, avaliacao_idade_min, avaliacao_idade_max, retorno_meses)
		values ($1, 4, 6, 12)`, daEscola); err != nil {
		t.Fatalf("gravar o playbook da escola: %v", err)
	}

	// O corpo do `up` da 0012 roda de novo, como se a migração chegasse a este banco agora.
	if _, err := db.Pool.Exec(ctx, corpoDoUpDa0012(t)); err != nil {
		t.Fatalf("o seed não podia falhar com um playbook já existente: %v", err)
	}

	// O playbook da escola continua intocado, e sem o conteúdo do seed.
	lido, err := db.LerPlaybook(ctx)
	if err != nil {
		t.Fatalf("ler o playbook: %v", err)
	}
	if lido.ID != daEscola || lido.AvaliacaoIdadeMin != 4 || lido.RetornoMeses != 12 {
		t.Fatalf("o playbook da escola não podia mudar: veio %+v", lido)
	}
	if len(lido.Perguntas) != 0 || len(lido.Mensagens) != 0 || len(lido.PalavrasChave) != 0 ||
		len(lido.TextosDaEscola) != 0 {
		t.Fatalf("o seed não podia somar conteúdo ao playbook da escola: %d perguntas, %d mensagens, %d palavras, %d textos",
			len(lido.Perguntas), len(lido.Mensagens), len(lido.PalavrasChave), len(lido.TextosDaEscola))
	}
}

// corpoDoUpDa0012 devolve o trecho executável do `up` da 0012 — a migração **real**, e não uma cópia dela.
// O goose aplica cada migração uma vez só, e é rodando o próprio arquivo que o teste exercita a checagem de
// existência numa segunda vez, no mesmo banco. As linhas `-- +goose ...` são comentário de SQL, e o que vem
// depois de `-- +goose Down` fica de fora.
func corpoDoUpDa0012(t *testing.T) string {
	t.Helper()

	conteudo, err := fs.ReadFile(Migracoes(), "0012_seed_do_playbook.sql")
	if err != nil {
		t.Fatalf("ler a migração 0012: %v", err)
	}
	up, _, _ := strings.Cut(string(conteudo), "-- +goose Down")
	return up
}

// O `CHECK` da `texto_da_escola` e a constante do Go são a **mesma** lista, e é este teste que impede que
// elas divirjam (padrão de dados e migrações). Ele prova os **dois** sentidos:
//
//   - cada marcador da constante é **inserido** na tabela, e passa — se a migração tivesse esquecido um, o
//     `CHECK` o recusaria e o seed gravaria menos linhas do que o código espera;
//   - a definição do `CHECK`, lida do **banco** (`pg_constraint`), tem exatamente os mesmos marcadores — sem
//     isso, um marcador que só existisse na migração passaria despercebido pelo primeiro sentido.
//
// As linhas do seed saem antes: com elas no lugar, quem recusaria a reinserção é a chave primária, e o
// `CHECK` deixaria de ser exercitado.
func TestTextoDaEscolaAceitaCadaMarcadorDaConstante(t *testing.T) {
	db, ctx := bancoMigrado(t)

	pb, err := db.LerPlaybook(ctx)
	if err != nil {
		t.Fatalf("o banco novo deveria subir com o playbook: %v", err)
	}

	if _, err := db.Pool.Exec(ctx, `delete from texto_da_escola`); err != nil {
		t.Fatalf("limpar os textos da escola: %v", err)
	}
	for _, marcador := range marcadoresDaEscola {
		if _, err := db.Pool.Exec(ctx, `
			insert into texto_da_escola (playbook_id, marcador, valor) values ($1, $2, '')`,
			pb.ID, marcador); err != nil {
			t.Errorf("o `CHECK` recusou %q, que está na constante do código: %v", marcador, err)
		}
	}

	doCheck := map[string]bool{}
	for _, marcador := range marcadoresDoCheck(t, ctx, db) {
		doCheck[marcador] = true
	}
	if len(doCheck) != len(marcadoresDaEscola) {
		t.Fatalf("o `CHECK` tem %d marcadores e a constante tem %d: %v", len(doCheck), len(marcadoresDaEscola), doCheck)
	}
	for _, marcador := range marcadoresDaEscola {
		if !doCheck[marcador] {
			t.Errorf("o marcador %q está na constante e não no `CHECK`", marcador)
		}
	}
}

// marcadoresDoCheck lê a lista do **banco** — a definição do `CHECK` —, e não a migração em texto: é o que
// o Postgres cobra de verdade. Cada marcador aparece como `'VALOR'::text` na definição, e as aspas simples
// delimitam; nenhum marcador do conjunto tem aspas no meio.
func marcadoresDoCheck(t *testing.T, ctx context.Context, db *Postgres) []string {
	t.Helper()

	var definicao string
	if err := db.Pool.QueryRow(ctx, `
		select pg_get_constraintdef(oid)
		from pg_constraint
		where conname = 'ck_texto_da_escola_marcador'`).Scan(&definicao); err != nil {
		t.Fatalf("ler a definição do `CHECK` da texto_da_escola: %v", err)
	}

	var marcadores []string
	for _, achado := range regexp.MustCompile(`'([^']*)'`).FindAllStringSubmatch(definicao, -1) {
		marcadores = append(marcadores, achado[1])
	}
	return marcadores
}

// A `0015` consolida os marcadores: o valor do nome longo **migra** para o curto quando o curto está
// vazio, a linha do removido sai, e o texto que o seed gravou com o marcador antigo fica na forma nova.
// O teste prova os **dois** lados de cada par — o curto já escrito é preservado, e o longo o preenche
// quando o curto está vazio —, e fecha o ciclo `up → down → up` com o `down` no meio.
func TestMarcadoresConsolidadosMoveODadoECicla(t *testing.T) {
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

	// Depois do `up`, o texto do seed já está consolidado e as três linhas saíram.
	if texto := textoDaMensagem(t, ctx, db, "nao_aprovada"); strings.Contains(texto, "SUGESTÃO DE ATIVIDADE") ||
		strings.Contains(texto, "Nesse meio tempo") {
		t.Errorf("a nao_aprovada não podia mais citar a sugestão: %q", texto)
	}
	if texto := textoDaMensagem(t, ctx, db, "followup_valor"); !strings.Contains(texto, "[DIFERENCIAL]") ||
		strings.Contains(texto, "[DIFERENCIAL DA ESCOLA]") {
		t.Errorf("o followup_valor deveria usar o marcador curto: %q", texto)
	}
	if texto := textoDaMensagem(t, ctx, db, "faq_estacionamento"); !strings.Contains(texto, "[INFORMAÇÃO DE ESTACIONAMENTO]") ||
		strings.Contains(texto, "E ACESSO") {
		t.Errorf("o faq_estacionamento deveria usar o marcador curto: %q", texto)
	}
	if linhas := contar(t, ctx, db, "texto_da_escola"); linhas != len(marcadoresDaEscola) {
		t.Fatalf("o up deveria deixar %d textos da escola, veio %d", len(marcadoresDaEscola), linhas)
	}
	for _, marcador := range marcadoresRemovidos {
		if existeMarcadorDaEscola(t, ctx, db, marcador) {
			t.Errorf("a linha de %q deveria ter saído com o `up`", marcador)
		}
	}

	// O `down` reverte **uma** migração por vez, a última aplicada: o laço desce até a `0015` sair de
	// cena — a linha da sugestão voltar é o marco. Assim o teste não conta migrações: as que vierem
	// depois dele são revertidas antes, e o que ele veio provar continua sendo a `0015`.
	for i := 0; !existeMarcadorDaEscola(t, ctx, db, "SUGESTÃO DE ATIVIDADE"); i++ {
		if i > 20 {
			t.Fatal("o `down` não chegou à `0015`")
		}
		if err := Aplicar(ctx, dsn, Migracoes(), "down"); err != nil {
			t.Fatalf("down %d: %v", i+1, err)
		}
	}
	// O `down` devolve a forma da `0012` — as doze linhas e a oração da sugestão —, que é o ponto de
	// partida para o `up` de novo provar a migração do valor.
	if linhas := contar(t, ctx, db, "texto_da_escola"); linhas != 12 {
		t.Fatalf("o down deveria restaurar os doze textos da escola, veio %d", linhas)
	}
	if texto := textoDaMensagem(t, ctx, db, "nao_aprovada"); !strings.Contains(texto, "[SUGESTÃO DE ATIVIDADE]") {
		t.Errorf("o down deveria devolver a oração da sugestão: %q", texto)
	}

	// A escola escreve nos dois nomes do par: no curto (a palavra é dela, e o longo não a sobrescreve) e
	// só no longo (o valor precisa migrar para o curto).
	for marcador, valor := range map[string]string{
		"DIFERENCIAL":                           "Turmas pequenas, o diferencial da escola",
		"DIFERENCIAL DA ESCOLA":                 "este valor não pode sobrepor o do curto",
		"INFORMAÇÃO DE ESTACIONAMENTO E ACESSO": "Vaga na rua em frente, entrada pela lateral",
	} {
		if _, err := db.Pool.Exec(ctx,
			`update texto_da_escola set valor = $1 where marcador = $2`, valor, marcador); err != nil {
			t.Fatalf("escrever o valor de %s: %v", marcador, err)
		}
	}

	// O `up` de novo: o valor do longo migra para o curto vazio, e o curto já escrito fica como está.
	if err := Aplicar(ctx, dsn, Migracoes(), "up"); err != nil {
		t.Fatalf("up de novo: %v", err)
	}
	if linhas := contar(t, ctx, db, "texto_da_escola"); linhas != len(marcadoresDaEscola) {
		t.Fatalf("depois do up, esperava %d textos da escola, veio %d", len(marcadoresDaEscola), linhas)
	}
	if valor, existe := lerTextoDaEscola(t, ctx, db, "DIFERENCIAL"); !existe || valor != "Turmas pequenas, o diferencial da escola" {
		t.Errorf("o curto já escrito deveria ficar como estava: veio %q (existe=%v)", valor, existe)
	}
	if valor, existe := lerTextoDaEscola(t, ctx, db, "INFORMAÇÃO DE ESTACIONAMENTO"); !existe || valor != "Vaga na rua em frente, entrada pela lateral" {
		t.Errorf("o valor do longo deveria migrar para o curto: veio %q (existe=%v)", valor, existe)
	}

	// O ciclo fecha: o `down` devolve as três linhas e o `up` reaplica sem sobra nem falta.
	if err := Aplicar(ctx, dsn, Migracoes(), "down"); err != nil {
		t.Fatalf("segundo down: %v", err)
	}
	if err := Aplicar(ctx, dsn, Migracoes(), "up"); err != nil {
		t.Fatalf("segundo up: %v", err)
	}
	if linhas := contar(t, ctx, db, "texto_da_escola"); linhas != len(marcadoresDaEscola) {
		t.Fatalf("o ciclo deveria terminar com %d textos da escola, veio %d", len(marcadoresDaEscola), linhas)
	}
}

// A `retomada` não pode perguntar de novo o que a `boas_vindas` já perguntou: quem parou a conversa
// **depois** de responder a idade receberia a mesma pergunta outra vez, e parece que o sistema não
// estava prestando atenção. O texto passa a **oferecer ajuda**, que serve a qualquer ponto em que a
// conversa parou — sem precisar do progresso da qualificação, que ainda não está modelado.
func TestRetomadaNaoRepeteAIdadeNoSeed(t *testing.T) {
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

	if texto := textoDaMensagem(t, ctx, db, "retomada"); strings.Contains(texto, "idade") {
		t.Errorf("a retomada não podia perguntar a idade de novo: %q", texto)
	} else if !strings.Contains(texto, "dúvida") {
		t.Errorf("a retomada deveria oferecer ajuda a quem ficou com dúvida: %q", texto)
	}

	// O `down` devolve a forma da `0012` — a pergunta que a `boas_vindas` já fazia.
	descerAte(t, ctx, dsn, func() bool {
		return strings.Contains(textoDaMensagem(t, ctx, db, "retomada"), "qual a idade")
	})
	if texto := textoDaMensagem(t, ctx, db, "retomada"); !strings.Contains(texto, "qual a idade") {
		t.Errorf("o down deveria devolver a pergunta da `0012`: %q", texto)
	}

	// E a migração é reaplicável: o `up` de novo corrige o texto que a `0012` semeou.
	if err := Aplicar(ctx, dsn, Migracoes(), "up"); err != nil {
		t.Fatalf("up de novo: %v", err)
	}
	if texto := textoDaMensagem(t, ctx, db, "retomada"); strings.Contains(texto, "qual a idade") {
		t.Errorf("o up deveria corrigir de novo: %q", texto)
	}
}

// A entrada e a qualificação saem **antes** de a idade existir, e é a idade que escolhe as variantes
// do resto do roteiro: nenhuma porta de entrada pode presumir quem dança nem quem responde. E as
// variantes de **12 anos ou mais** falam com quem vai fazer a aula — o adulto não tem responsável para
// "ficar por aqui" nem para cuidar do valor.
func TestCopiaDaEntradaNaoPresumeQuemDanca(t *testing.T) {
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

	for _, nome := range []string{"boas_vindas", "boas_vindas_reels"} {
		texto := textoDaMensagem(t, ctx, db, nome)
		if !strings.Contains(texto, "quem vai dançar") {
			t.Errorf("%s deveria perguntar por quem vai dançar: %q", nome, texto)
		}
		if !strings.Contains(texto, "Se for para você") {
			t.Errorf("%s deveria dar saída a quem fala por si: %q", nome, texto)
		}
	}
	if texto := textoDaMensagem(t, ctx, db, "confirmacao_teen"); strings.Contains(texto, "Os responsáveis") {
		t.Errorf("a confirmacao_teen não podia supor um responsável: %q", texto)
	}
	if texto := textoDaMensagem(t, ctx, db, "objecao_preco_teen"); strings.Contains(texto, "é um responsável") {
		t.Errorf("a objecao_preco_teen não podia supor um responsável: %q", texto)
	}
	if texto := textoDaMensagem(t, ctx, db, "objecao_timidez_teen"); strings.Contains(texto, "insegura na") {
		t.Errorf("a objecao_timidez_teen não podia falar só com a menina: %q", texto)
	}

	// O `down` devolve a forma da `0012`, e o `up` de novo corrige.
	descerAte(t, ctx, dsn, func() bool {
		return !strings.Contains(textoDaMensagem(t, ctx, db, "boas_vindas_reels"), "Se for para você")
	})
	if texto := textoDaMensagem(t, ctx, db, "boas_vindas_reels"); strings.Contains(texto, "Se for para você") {
		t.Errorf("o down deveria devolver o reels da `0012`: %q", texto)
	}
	if texto := textoDaMensagem(t, ctx, db, "confirmacao_teen"); !strings.Contains(texto, "Os responsáveis podem ficar") {
		t.Errorf("o down deveria devolver a `confirmacao_teen` da `0012`: %q", texto)
	}
	if err := Aplicar(ctx, dsn, Migracoes(), "up"); err != nil {
		t.Fatalf("up de novo: %v", err)
	}
	if texto := textoDaMensagem(t, ctx, db, "boas_vindas_reels"); !strings.Contains(texto, "Se for para você") {
		t.Errorf("o up deveria corrigir de novo: %q", texto)
	}
}

// marcadoresRemovidos são os que a `0015` tira do conjunto fechado — os dois nomes longos, que migram
// para o curto, e a sugestão, que deixa o produto com a `nao_aprovada`.
var marcadoresRemovidos = []string{
	"DIFERENCIAL DA ESCOLA",
	"INFORMAÇÃO DE ESTACIONAMENTO E ACESSO",
	"SUGESTÃO DE ATIVIDADE",
}

func textoDaMensagem(t *testing.T, ctx context.Context, db *Postgres, nome string) string {
	t.Helper()
	var texto string
	if err := db.Pool.QueryRow(ctx,
		`select texto from mensagem_playbook where nome = $1`, nome).Scan(&texto); err != nil {
		t.Fatalf("ler o texto de %s: %v", nome, err)
	}
	return texto
}

// descerAte desce **uma migração por vez** até o estado esperado chegar. O `down` reverte a última
// aplicada, e um teste de migração que faz um `down` só conta com ser o último — o que deixa de ser
// verdade na migração seguinte. Com o laço, as que vierem depois são revertidas antes, e o teste prova
// o que veio provar sem amarrar a contagem.
func descerAte(t *testing.T, ctx context.Context, dsn string, chegou func() bool) {
	t.Helper()
	for i := 0; !chegou(); i++ {
		if i > 20 {
			t.Fatal("o `down` não chegou à migração do teste")
		}
		if err := Aplicar(ctx, dsn, Migracoes(), "down"); err != nil {
			t.Fatalf("down %d: %v", i+1, err)
		}
	}
}

func lerTextoDaEscola(t *testing.T, ctx context.Context, db *Postgres, marcador string) (string, bool) {
	t.Helper()
	var valor string
	err := db.Pool.QueryRow(ctx,
		`select valor from texto_da_escola where marcador = $1`, marcador).Scan(&valor)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false
	}
	if err != nil {
		t.Fatalf("ler o texto da escola %q: %v", marcador, err)
	}
	return valor, true
}

func existeMarcadorDaEscola(t *testing.T, ctx context.Context, db *Postgres, marcador string) bool {
	t.Helper()
	var existe bool
	if err := db.Pool.QueryRow(ctx,
		`select exists (select 1 from texto_da_escola where marcador = $1)`, marcador).Scan(&existe); err != nil {
		t.Fatalf("consultar o marcador %q: %v", marcador, err)
	}
	return existe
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

	// Os textos da escola voltam pelo **marcador**, e o valor vem como foi gravado — o vazio inclusive, que
	// é estado válido e não ausência.
	if len(lido.TextosDaEscola) != 2 {
		t.Fatalf("textos da escola: veio %+v", lido.TextosDaEscola)
	}
	porMarcador := map[string]string{}
	for _, t2 := range lido.TextosDaEscola {
		porMarcador[t2.Marcador] = t2.Valor
	}
	if porMarcador["ENDEREÇO"] != "Rua Exemplo, 100 — São Paulo" {
		t.Errorf("o endereço da escola: veio %q", porMarcador["ENDEREÇO"])
	}
	if valor, existe := porMarcador["DURAÇÃO"]; !existe || valor != "" {
		t.Errorf("a duração deveria voltar vazia: veio %q (existe=%v)", valor, existe)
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

// Leitura sem playbook é **ausência**, não falha de banco. Com o seed da 0011 o banco migrado **nasce** com
// o playbook — o estado sem linha é o que sobra quando ela sai (o `down` da migração, ou a escola sem
// roteiro), e é ele que a leitura precisa tratar como `ErrNotFound`.
func TestLerPlaybookSemPlaybookEhNotFound(t *testing.T) {
	db, ctx := bancoMigrado(t)

	if _, err := db.Pool.Exec(ctx, `delete from playbook`); err != nil {
		t.Fatalf("limpar o playbook: %v", err)
	}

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
		{
			"marcador do texto da escola fora do conjunto",
			`insert into texto_da_escola (playbook_id, marcador, valor)
			 values ($1, 'PLANO', 'Mensal')`,
			[]any{pb.ID},
		},
		{
			"marcador do texto da escola sem acento",
			`insert into texto_da_escola (playbook_id, marcador, valor)
			 values ($1, 'ENDERECO', 'Rua Exemplo, 100')`,
			[]any{pb.ID},
		},
		{
			"marcador do texto da escola repetido",
			`insert into texto_da_escola (playbook_id, marcador, valor)
			 values ($1, 'DURAÇÃO', 'uma hora')`,
			[]any{pb.ID},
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
// invertida, prazo não positivo e coordenada solta são recusados na inserção. A linha do seed (0011) sai
// antes: com ela no lugar, quem recusaria os três casos é o índice da linha única, e o teste deixaria de
// provar o `CHECK` que veio ver.
func TestPlaybookRecusaConfigInvalida(t *testing.T) {
	db, ctx := bancoMigrado(t)

	if _, err := db.Pool.Exec(ctx, `delete from playbook`); err != nil {
		t.Fatalf("limpar o playbook: %v", err)
	}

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

// A recusa não **cria** nem **toca** o playbook: a validação acontece antes do `insert`, e o que já estava
// lá continua inteiro. Com o seed da 0011 a linha existe desde a migração, então o "antes" é o roteiro do
// seed — e é ele que a recusa não pode mudar.
func TestSubstituirPlaybookComViolacaoNaoCriaOLivro(t *testing.T) {
	db, ctx := bancoMigrado(t)
	admin := inserirUsuario(t, db, "dona@escola.test", "admin", true)

	// O envio inválido estraga o que o seed tem de válido: a categoria de `boas_vindas`.
	invalido := playbookDeTeste()
	invalido.Mensagens[0].Categoria = ""
	err := db.SubstituirPlaybook(ctx, invalido, AuditEvent{AtorID: admin})

	var recusa *PlaybookInvalido
	if !errors.As(err, &recusa) {
		t.Fatalf("esperava PlaybookInvalido, veio %v", err)
	}
	if linhas := contar(t, ctx, db, "playbook"); linhas != 1 {
		t.Fatalf("a recusa não podia criar nem apagar linha, veio %d linha(s)", linhas)
	}

	// E o playbook que ficou é o do seed, sem a edição inválida: `boas_vindas` continua `service`.
	lido, err := db.LerPlaybook(ctx)
	if err != nil {
		t.Fatalf("ler o playbook: %v", err)
	}
	var categoria string
	for _, m := range lido.Mensagens {
		if m.Nome == "boas_vindas" {
			categoria = m.Categoria
		}
	}
	if categoria != "service" {
		t.Fatalf("o seed não podia mudar com a recusa: boas_vindas veio %q", categoria)
	}
	if len(lido.Mensagens) != 43 {
		t.Fatalf("o seed não podia mudar com a recusa: veio %d mensagens", len(lido.Mensagens))
	}
}
