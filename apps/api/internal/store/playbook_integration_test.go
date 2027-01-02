//go:build integration

package store

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"strings"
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
		// Os textos da escola, com um marcador preenchido e um vazio: os dois são estado válido, e a ida e a
		// volta precisa devolver o valor como ele foi gravado — o vazio **inclusive**.
		TextosDaEscola: []TextoDaEscola{
			{Marcador: "ENDEREÇO", Valor: "Rua Exemplo, 100 — São Paulo"},
			{Marcador: "DURAÇÃO", Valor: ""},
		},
	}
}

// A migração única entrega o **playbook como dado** já na forma final — sem versão, de linha única, com a
// pergunta declarando o que espera e a alternativa de lista fixa —, e o `down` derruba **tudo** o que o
// `up` criou; o `up` de novo recria o mesmo esquema. É a estrutura que a tela lê, e o ciclo prova que a
// migração é reaplicável do zero.
func TestPlaybookMigracaoSobeReaplicaEDesce(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	dsn := startPostgres(t)

	tabelas := []string{"playbook", "pergunta", "opcao_pergunta", "mensagem_playbook", "palavra_chave", "numero_teste"}

	// A estrutura que o `up` deixa: as tabelas do playbook, sem a `version` (o playbook é de linha única),
	// com o índice que garante a linha única (ADR-024) e com a pergunta declarando o que espera (#239).
	afirmarEstrutura := func(etapa string) {
		t.Helper()
		for _, tabela := range tabelas {
			if !existsTable(t, ctx, dsn, tabela) {
				t.Fatalf("%s deveria ter a tabela %s", etapa, tabela)
			}
		}
		if existsColumn(t, ctx, dsn, "playbook", "version") {
			t.Fatalf("%s: o playbook não deve ter coluna version", etapa)
		}
		if !existsIndex(t, ctx, dsn, "uniq_playbook_singleton") {
			t.Fatalf("%s deveria ter o índice da linha única do playbook", etapa)
		}
		for _, coluna := range []string{"tipo_resposta", "fonte_alternativas"} {
			if !existsColumn(t, ctx, dsn, "pergunta", coluna) {
				t.Fatalf("%s: a pergunta deveria ter a coluna %s", etapa, coluna)
			}
		}
	}

	if err := Aplicar(ctx, dsn, Migracoes(), "up"); err != nil {
		t.Fatalf("up: %v", err)
	}
	afirmarEstrutura("o up")

	// `up` de novo é no-op: o goose registra a versão e não roda a migração duas vezes.
	if err := Aplicar(ctx, dsn, Migracoes(), "up"); err != nil {
		t.Fatalf("up repetido: %v", err)
	}

	// O `down` derruba tudo o que o `up` criou: a cadeia inteira, **migração a migração** — não há mais
	// "a migração anterior" a que voltar.
	descerTudo(t, ctx, dsn, Migracoes())
	for _, tabela := range tabelas {
		if existsTable(t, ctx, dsn, tabela) {
			t.Fatalf("o down deveria derrubar %s", tabela)
		}
	}

	// Reaplicar depois de reverter: o ciclo precisa fechar, com a estrutura de volta.
	if err := Aplicar(ctx, dsn, Migracoes(), "up"); err != nil {
		t.Fatalf("reaplicar: %v", err)
	}
	afirmarEstrutura("o up depois do down")
}

// O critério de aceite da #99: **banco novo sobe com o playbook**. Quem o cria não é o caminho de escrita
// — é a migração única, com o roteiro de `negocio/roteiros.md`. O teste migra do zero, lê pelo mesmo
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

	// A configuração: a faixa e o prazo são decisão de produto; o mapa e o pin são **dado do piloto**, e
	// o seed os traz preenchidos — a exceção registrada do dado do cliente no código.
	if pb.AvaliacaoIdadeMin != 3 || pb.AvaliacaoIdadeMax != 5 || pb.RetornoMeses != 6 {
		t.Errorf("configuração: veio %d..%d, retorno %d", pb.AvaliacaoIdadeMin, pb.AvaliacaoIdadeMax, pb.RetornoMeses)
	}
	if pb.Latitude == nil || *pb.Latitude != -16.3336224 || pb.Longitude == nil || *pb.Longitude != -48.9305463 {
		t.Errorf("o pin do piloto: veio (%v, %v)", pb.Latitude, pb.Longitude)
	}
	if pb.LinkMapa != "https://maps.app.goo.gl/FEdsjWXJfBhhM9sd9" {
		t.Errorf("o link do mapa do piloto: veio %q", pb.LinkMapa)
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
	if len(pb.Mensagens) != 50 {
		t.Fatalf("mensagens: esperava 50, veio %d", len(pb.Mensagens))
	}
	porCategoria := map[string]int{}
	nomes := map[string]bool{}
	for _, m := range pb.Mensagens {
		porCategoria[m.Categoria]++
		nomes[m.Nome] = true
	}
	if porCategoria["service"] != 39 || porCategoria["utility"] != 7 || porCategoria["marketing"] != 4 {
		t.Errorf("mensagens por categoria: veio %v", porCategoria)
	}
	// O **papel da mensagem no roteiro** (#257): o seed o traz, e a validação lá em cima já provou que
	// ele passa. Quem envia: o roteiro manda o bot em quarenta e sete e a **equipe** nas três de uso
	// humano — *"o bot **nunca** os envia"* —, e é isso que o motor de envio vai consultar antes de
	// mandar.
	porNome := map[string]MensagemPlaybook{}
	porDono := map[string]int{}
	for _, m := range pb.Mensagens {
		porNome[m.Nome] = m
		porDono[m.Dono]++
		if m.Assunto == "" {
			t.Errorf("a mensagem %q do seed não podia ficar sem título", m.Nome)
		}
		if !gatilhoDaMensagem(m.Gatilho) {
			t.Errorf("o gatilho de %q está fora do conjunto: %q", m.Nome, m.Gatilho)
		}
	}
	if porDono["bot"] != 47 || porDono["equipe"] != 3 {
		t.Errorf("dono das mensagens: veio %v", porDono)
	}
	for _, nome := range []string{"nao_aprovada", "retorno_6_meses", "retorno_6_meses_aluno"} {
		if m := porNome[nome]; m.Dono != "equipe" {
			t.Errorf("%s é de uso humano, e o bot nunca a envia: veio dono %q", nome, m.Dono)
		}
	}
	// O título (`assunto`) era o espelho do front (`dicionario.ts`) e passa a ser dado do servidor; o
	// valor é o mesmo que a tela mostrava.
	if m := porNome["boas_vindas"]; m.Assunto != "Boas-vindas" {
		t.Errorf("o assunto de boas_vindas veio %q", m.Assunto)
	}
	// As esperas que a cadência agenda (ADR-003), em minutos depois da âncora.
	esperas := map[string]int{
		"followup_24h":             1200,
		"retomada":                 1320,
		"reagendamento_apos_falta": 2880,
		"followup_valor":           5760,
		"followup_7d":              10080,
		"pos_aula":                 120,
	}
	for nome, espera := range esperas {
		if m := porNome[nome]; m.EsperaMinutos == nil || *m.EsperaMinutos != espera {
			t.Errorf("a espera de %s veio %v, esperava %d minutos", nome, m.EsperaMinutos, espera)
		}
	}
	// A véspera e o dia da aula **não** são intervalo puro: o instante é regra da agenda (18h da véspera,
	// 2h antes com piso das 8h), e a espera fica nula.
	for _, nome := range []string{"lembrete_d_menos_1", "lembrete_d_0"} {
		if m := porNome[nome]; m.EsperaMinutos != nil {
			t.Errorf("%s não podia ter espera em minutos: veio %d", nome, *m.EsperaMinutos)
		}
	}
	// Duas mensagens do mesmo momento: a confirmação de sempre e a do adolescente e adulto são a mesma
	// âncora — quem escolhe entre elas é a idade, e não o gatilho.
	if porNome["confirmacao"].Gatilho != porNome["confirmacao_teen"].Gatilho {
		t.Errorf("as duas confirmações são o mesmo momento: veio %q e %q",
			porNome["confirmacao"].Gatilho, porNome["confirmacao_teen"].Gatilho)
	}
	// As perguntas de qualificação não viram texto do playbook: o texto delas vive na `pergunta`.
	for _, nome := range []string{"q_nome", "q_modalidade", "q_experiencia", "q_horario"} {
		if nomes[nome] {
			t.Errorf("%q não deveria ser também uma mensagem do playbook", nome)
		}
	}
	for _, nome := range []string{"boas_vindas", "retorno_6_meses"} {
		if !nomes[nome] {
			t.Errorf("o seed deveria ter a mensagem %q", nome)
		}
	}
	// O catálogo comercial saiu do produto: a `card_planos` não é mais semeada, e **nenhum** texto do
	// roteiro cita plano. As duas frases que falam do plano **da escola** (`preco` e `faq_pagamento`)
	// ficam: elas falam do plano da escola, e não de um catálogo nosso.
	if nomes["card_planos"] {
		t.Error("o seed não podia semear a card_planos: o catálogo comercial saiu do produto")
	}
	for _, m := range pb.Mensagens {
		for _, marcador := range []string{"[PLANO", "[VALOR E CONDIÇÃO]", "[MOTIVO DA RECOMENDAÇÃO]"} {
			if strings.Contains(m.Texto, marcador) {
				t.Errorf("o texto %q não podia citar plano (%s): %q", m.Nome, marcador, m.Texto)
			}
		}
	}

	// As palavras-chave de entrada, e nada de número de teste (o roteiro não implica nenhum).
	if len(pb.PalavrasChave) != 2 || pb.PalavrasChave[0] != "BALLET" || pb.PalavrasChave[1] != "JAZZ" {
		t.Errorf("palavras-chave: veio %v", pb.PalavrasChave)
	}
	if len(pb.NumerosTeste) != 0 {
		t.Errorf("números de teste: o seed não implica nenhum, veio %v", pb.NumerosTeste)
	}

	// Os textos da escola: os **nove** marcadores, um por vez. Todos entram com o **dado do piloto** — a
	// exceção registrada do dado do cliente no código, como o mapa —, e o teste afirma um punhado
	// representativo (o endereço em português, a duração, o preço) e que **nenhum** ficou vazio: é o
	// vazio que mantém a mensagem que usa o marcador parada (ADR-024, regra 8), e o banco novo nasce com
	// o roteiro preenchido.
	semeados := map[string]string{
		"ESCOLA":         "o Ballet Cynthia Ramos",
		"ENDEREÇO":       "Rua L3, QD 3, Jardim Europa, Anápolis, Brasil 75094-580",
		"DURAÇÃO":        "aproximadamente 1 hora",
		"FAIXA DE PREÇO": "R$ 180 e R$ 297 por mês",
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
		if valor == "" {
			t.Errorf("o seed do piloto não podia deixar %q vazio", marcador)
		}
		if esperado, temDado := semeados[marcador]; temDado && valor != esperado {
			t.Errorf("o dado semeado de %q veio %q, esperava %q", marcador, valor, esperado)
		}
	}

	// As mensagens: o seed traz o **estado final** que as decisões de roteiro gravaram. Não há ciclo de
	// migração a provar — o que entra é a asserção sobre o dado que o banco novo já entrega.
	if texto := textoDaMensagem(t, ctx, db, "nao_aprovada"); strings.Contains(texto, "[SUGESTÃO DE ATIVIDADE]") ||
		strings.Contains(texto, "Nesse meio tempo") {
		t.Errorf("a nao_aprovada não podia citar a sugestão: %q", texto)
	}
	if texto := textoDaMensagem(t, ctx, db, "followup_valor"); !strings.Contains(texto, "[DIFERENCIAL]") ||
		strings.Contains(texto, "[DIFERENCIAL DA ESCOLA]") {
		t.Errorf("o followup_valor deveria usar o marcador curto: %q", texto)
	}
	if texto := textoDaMensagem(t, ctx, db, "faq_estacionamento"); !strings.Contains(texto, "[INFORMAÇÃO DE ESTACIONAMENTO]") ||
		strings.Contains(texto, "E ACESSO") {
		t.Errorf("o faq_estacionamento deveria usar o marcador curto: %q", texto)
	}
	// A `retomada` não repete a idade: a `boas_vindas` é quem pergunta, e o gatilho da retomada cobre
	// qualquer ponto da conversa, então ela **oferece ajuda**.
	if texto := textoDaMensagem(t, ctx, db, "retomada"); strings.Contains(texto, "idade") {
		t.Errorf("a retomada não podia perguntar a idade de novo: %q", texto)
	} else if !strings.Contains(texto, "dúvida") {
		t.Errorf("a retomada deveria oferecer ajuda a quem ficou com dúvida: %q", texto)
	}
	// A cópia da entrada não presume quem dança: as duas boas-vindas saem **antes** de a idade existir.
	for _, nome := range []string{"boas_vindas", "boas_vindas_reels"} {
		texto := textoDaMensagem(t, ctx, db, nome)
		if !strings.Contains(texto, "quem vai dançar") {
			t.Errorf("%s deveria perguntar por quem vai dançar: %q", nome, texto)
		}
		if !strings.Contains(texto, "Se for para você") {
			t.Errorf("%s deveria dar saída a quem fala por si: %q", nome, texto)
		}
	}
	// As variantes de **12 anos ou mais** falam com quem vai fazer a aula: o adulto não tem responsável
	// para "ficar por aqui" nem para cuidar do valor.
	if texto := textoDaMensagem(t, ctx, db, "confirmacao_teen"); strings.Contains(texto, "Os responsáveis") {
		t.Errorf("a confirmacao_teen não podia supor um responsável: %q", texto)
	}
	if texto := textoDaMensagem(t, ctx, db, "objecao_preco_teen"); strings.Contains(texto, "é um responsável") {
		t.Errorf("a objecao_preco_teen não podia supor um responsável: %q", texto)
	}
	if texto := textoDaMensagem(t, ctx, db, "objecao_timidez_teen"); strings.Contains(texto, "insegura na") {
		t.Errorf("a objecao_timidez_teen não podia falar só com a menina: %q", texto)
	}

	// As correções desta revisão de leitura, por **classe de defeito** — o `antes → depois` das
	// dezessete está no diff do seed; aqui ficam as que representam as classes, para o seed não regredir.

	// I. O gênero presumido: quem dança não é menina (nem menino). O texto usa o nome, não o pronome.
	for _, nome := range []string{"preco", "followup_valor", "retorno_6_meses", "pergunta_objecao"} {
		texto := textoDaMensagem(t, ctx, db, nome)
		for _, presumido := range []string{"horário dela", "para a [NOME DO ALUNO]", "Quando a [NOME DO ALUNO]", "Ela está com", "Ela ainda está tímida"} {
			if strings.Contains(texto, presumido) {
				t.Errorf("%s não podia presumir o gênero (%q): %q", nome, presumido, texto)
			}
		}
	}
	// II. O "vocês" (a família) onde a mensagem serve a quem fala por si. A `objecao_preco` **saiu** da
	// exceção na #259: ela não pede mais o orçamento da família, então não trata quem lê como grupo e
	// entra na varredura como as outras.
	for _, nome := range []string{"retomada_experimental", "reagendamento_template", "followup_7d", "objecao_transporte", "followup_24h", "objecao_preco"} {
		if texto := textoDaMensagem(t, ctx, db, nome); strings.Contains(texto, "vocês") {
			t.Errorf("%s não podia tratar quem lê como um grupo: %q", nome, texto)
		}
	}
	// III. O agradecimento não tem gênero: quem escreve é a escola, e não uma pessoa.
	for _, nome := range []string{"nao_aprovada", "pos_aula"} {
		texto := textoDaMensagem(t, ctx, db, nome)
		if strings.Contains(texto, "obrigada") || strings.Contains(texto, "Obrigado") {
			t.Errorf("%s não podia agradecer em gênero: %q", nome, texto)
		}
	}
	// IV. O marcador que não identifica a turma (horário sem o dia) e a saudação que presume pergunta.
	if texto := textoDaMensagem(t, ctx, db, "reencaminhar"); strings.Contains(texto, "[HORÁRIO 1]") ||
		strings.Contains(texto, "Boa pergunta") {
		t.Errorf("a reencaminhar não podia perguntar por horário sem o dia: %q", texto)
	}
	// V. O botão do mapa, declarado nas duas mensagens que mandam abrir a localização.
	for _, nome := range []string{"localizacao", "localizacao_agendamento"} {
		if texto := textoDaMensagem(t, ctx, db, nome); !strings.Contains(texto, "[botão: Ver no mapa]") {
			t.Errorf("%s deveria declarar o botão do mapa: %q", nome, texto)
		}
	}
	// VI. As soltas: a data que o gatilho pede e o responsável que não existe no template.
	if texto := textoDaMensagem(t, ctx, db, "abaixo_da_idade_minima"); !strings.Contains(texto, "data de nascimento") {
		t.Errorf("a abaixo_da_idade_minima deveria pedir a data de nascimento: %q", texto)
	}
	if texto := textoDaMensagem(t, ctx, db, "confirmacao_template"); strings.Contains(texto, "Os responsáveis") ||
		!strings.Contains(texto, "aqui na escola.\n\nSe precisar") {
		t.Errorf("a confirmacao_template não podia citar os responsáveis, e mantém os dois parágrafos: %q", texto)
	}
	// VII. Quem fala por si (#258): a mensagem que o aluno recebe não fala **dele** em terceira pessoa —
	// o `[NOME DO ALUNO]` dela seria o mesmo `[NOME]`. São as chaves novas, ao lado da mensagem de hoje;
	// **escolher entre as duas é do motor (F1.4)**, pela coluna `lead.quem_escreve`, e ele ainda não
	// existe. Aqui o que se prova é que o par existe e que cada um diz o que tem de dizer.
	for _, nome := range []string{
		"lembrete_d_menos_1_aluno", "reagendamento_apos_falta_aluno", "pos_aula_aluno",
		"faixa_inexistente_aluno", "sem_vaga_aluno", "followup_24h_aluno",
		"followup_valor_aluno", "retorno_6_meses_aluno",
	} {
		if texto := textoDaMensagem(t, ctx, db, nome); strings.Contains(texto, "[NOME DO ALUNO]") {
			t.Errorf("%s é de quem fala por si e não podia citar o aluno em terceira pessoa: %q", nome, texto)
		}
	}
	// E a outra metade da regra: a mensagem de hoje é a do **responsável**, e nela o nome da criança
	// continua — quem responde pela criança é quem a recebe.
	for _, nome := range []string{
		"lembrete_d_menos_1", "reagendamento_apos_falta", "pos_aula",
		"faixa_inexistente", "sem_vaga", "followup_24h", "followup_valor", "retorno_6_meses",
	} {
		if texto := textoDaMensagem(t, ctx, db, nome); !strings.Contains(texto, "[NOME DO ALUNO]") {
			t.Errorf("%s é a mensagem do responsável e deveria citar o aluno: %q", nome, texto)
		}
	}
}

// O ciclo `up → up no-op → down → up` da **cadeia de migrações**. O `down` derruba **tudo** o que o
// `up` criou — as tabelas do playbook inclusive —, e o `up` de novo devolve o roteiro inteiro, e não uma
// sobra.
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

	// O `down` derruba tudo o que o `up` criou: as tabelas do playbook deixam de existir.
	tabelasDoPlaybook := []string{"playbook", "pergunta", "opcao_pergunta", "mensagem_playbook", "palavra_chave", "texto_da_escola", "horario_do_playbook"}
	descerTudo(t, ctx, dsn, Migracoes())
	for _, tabela := range tabelasDoPlaybook {
		if existsTable(t, ctx, dsn, tabela) {
			t.Fatalf("o down deveria derrubar a tabela %s", tabela)
		}
	}

	// Reaplicar: o roteiro volta inteiro, e não pela metade.
	if err := Aplicar(ctx, dsn, Migracoes(), "up"); err != nil {
		t.Fatalf("reaplicar: %v", err)
	}
	contagens := map[string]int{
		"playbook": 1, "pergunta": 4, "opcao_pergunta": 2, "mensagem_playbook": 50,
		"palavra_chave": 2, "texto_da_escola": 9, "horario_do_playbook": 10,
	}
	for tabela, quero := range contagens {
		if veio := contar(t, ctx, db, tabela); veio != quero {
			t.Errorf("depois de reaplicar, %s: esperava %d, veio %d", tabela, quero, veio)
		}
	}
	if _, err := db.LerPlaybook(ctx); err != nil {
		t.Fatalf("depois de reaplicar, o playbook deveria ser legível: %v", err)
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

	// O corpo do seed da migração única roda de novo, como se a migração chegasse a este banco agora.
	if _, err := db.Pool.Exec(ctx, corpoDoSeedDoPlaybook(t)); err != nil {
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

// corpoDoSeedDoPlaybook devolve o bloco `DO $$` do seed — a migração **real**, e não uma cópia dela. O
// goose aplica cada migração uma vez só, e é rodando o próprio bloco que o teste exercita a checagem de
// existência numa segunda vez, no mesmo banco. O seed é o único `DO $$` do arquivo (o outro trecho entre
// `$$` é a função da auditoria, que é um `CREATE FUNCTION`).
func corpoDoSeedDoPlaybook(t *testing.T) string {
	t.Helper()

	conteudo, err := fs.ReadFile(Migracoes(), "0001_esquema_inicial.sql")
	if err != nil {
		t.Fatalf("ler a migração única: %v", err)
	}
	inicio := strings.Index(string(conteudo), "DO $$")
	if inicio < 0 {
		t.Fatal("a migração única deveria ter o bloco do seed")
	}
	fim := strings.Index(string(conteudo)[inicio:], "END $$;")
	if fim < 0 {
		t.Fatal("o bloco do seed deveria terminar em `END $$;`")
	}
	return string(conteudo)[inicio : inicio+fim+len("END $$;")]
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
	return valoresDoCheck(t, ctx, db, "ck_texto_da_escola_marcador")
}

// valoresDoCheck lê os valores que um `CHECK` de conjunto fechado aceita, direto da definição que o
// Postgres guarda (`pg_get_constraintdef`). É o que compara a lista do banco com a constante do Go.
func valoresDoCheck(t *testing.T, ctx context.Context, db *Postgres, constraint string) []string {
	t.Helper()

	var definicao string
	if err := db.Pool.QueryRow(ctx, `
		select pg_get_constraintdef(oid)
		from pg_constraint
		where conname = $1`, constraint).Scan(&definicao); err != nil {
		t.Fatalf("ler a definição do `CHECK` %s: %v", constraint, err)
	}

	var valores []string
	for _, achado := range regexp.MustCompile(`'([^']*)'`).FindAllStringSubmatch(definicao, -1) {
		valores = append(valores, achado[1])
	}
	return valores
}

// O `CHECK` do `dono` e o do `gatilho` e a constante do Go são a **mesma** lista, e é este teste que
// impede que elas divirjam (#257, padrão de dados e migrações). Ele prova os **dois** sentidos: cada valor
// da constante é **inserido** na tabela e passa; e a definição do `CHECK`, lida do banco, tem exatamente
// os mesmos valores. As linhas do seed saem antes — com elas no lugar, quem recusaria a reinserção seria
// a chave única do nome, e o `CHECK` deixaria de ser exercitado.
func TestMensagemDoPlaybookAceitaCadaDonoEGatilhoDaConstante(t *testing.T) {
	db, ctx := bancoMigrado(t)

	pb, err := db.LerPlaybook(ctx)
	if err != nil {
		t.Fatalf("o banco novo deveria subir com o playbook: %v", err)
	}
	if _, err := db.Pool.Exec(ctx, `delete from mensagem_playbook`); err != nil {
		t.Fatalf("limpar as mensagens: %v", err)
	}

	inserir := func(nome, dono, gatilho string) error {
		_, err := db.Pool.Exec(ctx, `
			insert into mensagem_playbook (id, playbook_id, nome, texto, categoria, dono, assunto, gatilho)
			values (gen_random_uuid(), $1, $2, 'texto', 'service', $3, 'título', $4)`,
			pb.ID, nome, dono, nulo(gatilho))
		return err
	}

	for i, dono := range donosDaMensagem {
		if err := inserir(fmt.Sprintf("dono_%d", i), dono, ""); err != nil {
			t.Errorf("o `CHECK` recusou o dono %q, que está na constante do código: %v", dono, err)
		}
	}
	for i, gatilho := range gatilhosDaMensagem {
		if err := inserir(fmt.Sprintf("gatilho_%d", i), "bot", gatilho); err != nil {
			t.Errorf("o `CHECK` recusou o gatilho %q, que está na constante do código: %v", gatilho, err)
		}
	}
	// O que **não** é do conjunto é recusado — e o gatilho nulo passa: é a mensagem que a escola cria e
	// que ainda não tem lugar no fluxo; o `dono` nulo, não, porque ele é `NOT NULL`.
	if err := inserir("dono_invalido", "diretor", ""); err == nil {
		t.Error("o `CHECK` do dono aceitou diretor")
	}
	if err := inserir("gatilho_invalido", "bot", "quando_der"); err == nil {
		t.Error("o `CHECK` do gatilho aceitou um valor de fora")
	}
	if err := inserir("sem_gatilho", "bot", ""); err != nil {
		t.Errorf("o gatilho nulo é estado válido: %v", err)
	}

	for _, caso := range []struct {
		constraint string
		doCodigo   []string
	}{
		{"ck_mensagem_playbook_dono", donosDaMensagem},
		{"ck_mensagem_playbook_gatilho", gatilhosDaMensagem},
	} {
		doCheck := map[string]bool{}
		for _, valor := range valoresDoCheck(t, ctx, db, caso.constraint) {
			doCheck[valor] = true
		}
		if len(doCheck) != len(caso.doCodigo) {
			t.Fatalf("o `CHECK` %s tem %d valores e a constante tem %d",
				caso.constraint, len(doCheck), len(caso.doCodigo))
		}
		for _, valor := range caso.doCodigo {
			if !doCheck[valor] {
				t.Errorf("o valor %q está na constante e não no `CHECK` %s", valor, caso.constraint)
			}
		}
	}

	// A espera não pode ser negativa — o `CHECK` do `espera_minutos` é uma faixa, e não uma lista.
	if _, err := db.Pool.Exec(ctx, `
		insert into mensagem_playbook (id, playbook_id, nome, texto, categoria, dono, assunto, espera_minutos)
		values (gen_random_uuid(), $1, 'espera_negativa', 'texto', 'service', 'bot', 'título', -1)`,
		pb.ID); err == nil {
		t.Error("o `CHECK` da espera aceitou um valor negativo")
	}
}

// O `PUT` do playbook edita o **texto** da mensagem; o papel dela no roteiro (#257) ele **preserva**. É o
// que impede o defeito que o dado existe para evitar: salvar o texto pela tela apagaria o `dono` das duas
// mensagens de uso humano, e elas passariam a ser enviáveis pelo bot — o oposto do que o roteiro decide.
func TestPlaybookPreservaOPapelDaMensagemNaEdicao(t *testing.T) {
	db, ctx := bancoMigrado(t)
	admin := inserirUsuario(t, db, "dona@escola.test", "admin", true)

	antes, err := db.LerPlaybook(ctx)
	if err != nil {
		t.Fatalf("ler o playbook semeado: %v", err)
	}

	// O corpo é o que a tela manda: a leitura inteira, com o **texto** editado — e o papel da mensagem
	// zerado, porque o formulário não o edita (é o `playbookDoRecurso` de uma leitura).
	corpo := antes
	corpo.Mensagens = append([]MensagemPlaybook(nil), antes.Mensagens...)
	for i := range corpo.Mensagens {
		corpo.Mensagens[i].Dono = ""
		corpo.Mensagens[i].Assunto = ""
		corpo.Mensagens[i].Gatilho = ""
		corpo.Mensagens[i].EsperaMinutos = nil
	}
	corpo.Mensagens[0].Texto += " (editado pela escola)"
	// E a mensagem **nova** da escola — a que ela cria pela tela — também vai sem o papel: não há o que
	// preservar nela.
	corpo.Mensagens = append(corpo.Mensagens, MensagemPlaybook{
		Nome: "mensagem_nova_da_escola", Texto: "Oi! Passando para avisar.", Categoria: "service",
	})

	if err := db.SubstituirPlaybook(ctx, corpo, AuditEvent{AtorID: admin}); err != nil {
		t.Fatalf("salvar o playbook editado: %v", err)
	}

	depois, err := db.LerPlaybook(ctx)
	if err != nil {
		t.Fatalf("reler o playbook: %v", err)
	}
	porNome := map[string]MensagemPlaybook{}
	for _, m := range depois.Mensagens {
		porNome[m.Nome] = m
	}
	if m := porNome["nao_aprovada"]; m.Dono != "equipe" {
		t.Errorf("o dono da nao_aprovada era equipe e virou %q na edição", m.Dono)
	}
	if m := porNome["retorno_6_meses"]; m.Dono != "equipe" || m.Gatilho != "retorno_vencido" {
		t.Errorf("o papel da retorno_6_meses não sobreviveu à edição: %+v", m)
	}
	if m := porNome["followup_7d"]; m.Assunto != "Último convite" || m.EsperaMinutos == nil || *m.EsperaMinutos != 10080 {
		t.Errorf("o papel da followup_7d não sobreviveu à edição: %+v", m)
	}
	// A mensagem nova nasce com o **padrão**, e o padrão é a verdade: do bot (um texto novo não é de uso
	// humano), sem título e sem lugar no fluxo — o **vazio é estado válido**: não cancela o envio, e a
	// mensagem passa a sair quando o produto lhe der um momento e um título.
	if m := porNome["mensagem_nova_da_escola"]; m.Dono != "bot" || m.Assunto != "" || m.Gatilho != "" || m.EsperaMinutos != nil {
		t.Errorf("a mensagem nova nasceu com o papel %+v", m)
	}
	// A edição de verdade valeu: o texto mudou.
	if m := porNome[antes.Mensagens[0].Nome]; !strings.HasSuffix(m.Texto, "(editado pela escola)") {
		t.Errorf("a edição do texto não foi gravada: %q", m.Texto)
	}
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

// Leitura sem playbook é **ausência**, não falha de banco. Com o seed, o banco migrado **nasce** com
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
			 values ($1, 'TURMA', 'Ballet 18h')`,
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
// invertida, prazo não positivo e coordenada solta são recusados na inserção. A linha do seed sai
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
// lá continua inteiro. Com o seed, a linha existe desde a migração, então o "antes" é o roteiro do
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
	if len(lido.Mensagens) != 50 {
		t.Fatalf("o seed não podia mudar com a recusa: veio %d mensagens", len(lido.Mensagens))
	}
}
