//go:build integration

package store

import (
	"context"
	"testing"
	"time"
)

// playbookDeTeste é um playbook completo e válido, com o formato do contrato (ADR-008): a
// configuração, uma pergunta de cada, um texto `service` e um `utility`, palavras-chave e um número
// de teste. É a massa que a #99 vai semear a partir de `negocio/roteiros.md`.
func playbookDeTeste() Playbook {
	latitude, longitude := -23.5613, -46.6558
	return Playbook{
		Version:           1,
		AvaliacaoIdadeMin: 3,
		AvaliacaoIdadeMax: 5,
		RetornoMeses:      6,
		Latitude:          &latitude,
		Longitude:         &longitude,
		LinkMapa:          "https://maps.example/escola",
		Perguntas: []Pergunta{
			{Ordem: 1, Nome: "q_nome", Texto: "E o nome de quem vai dançar?"},
			{Ordem: 2, Nome: "q_modalidade", Texto: "O interesse é mais Ballet ou Jazz?"},
		},
		Mensagens: []MensagemPlaybook{
			{Nome: "boas_vindas", Texto: "Olá! Que bom que você pensou na gente 💛", Categoria: "service"},
			{Nome: "lembrete_d_0", Texto: "Bom dia! Hoje é o dia da aula experimental.", Categoria: "utility"},
		},
		PalavrasChave: []string{"BALLET", "JAZZ"},
		NumerosTeste:  []string{"+5511900000000"},
	}
}

// A migração sobe, o `up` repetido é no-op, o dado entra pela porta de escrita do produto, e o `down`
// derruba as tabelas do playbook — que o `up` seguinte recria. É o ciclo que a #95 entrega: a
// estrutura aplica e reaplica, e é ela que guarda o roteiro.
func TestPlaybookMigracaoSobeReaplicaEDesce(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	dsn := startPostgres(t)

	tabelas := []string{"playbook", "pergunta", "mensagem_playbook", "palavra_chave", "numero_teste"}

	if err := Aplicar(ctx, dsn, Migracoes(), "up"); err != nil {
		t.Fatalf("up: %v", err)
	}
	for _, tabela := range tabelas {
		if !existsTable(t, ctx, dsn, tabela) {
			t.Fatalf("o up deveria criar %s", tabela)
		}
	}

	// `up` de novo é no-op: o goose registra a versão e não roda a migração duas vezes.
	if err := Aplicar(ctx, dsn, Migracoes(), "up"); err != nil {
		t.Fatalf("up repetido: %v", err)
	}

	// A migração **não** semeia o playbook: o conteúdo é seed separado (#99). O banco novo nasce com
	// a tabela vazia, e é a porta de escrita do produto que grava a primeira versão.
	db, err := Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("conectar: %v", err)
	}
	defer db.Close()

	var versoes int
	if err := db.Pool.QueryRow(ctx, `select count(*) from playbook`).Scan(&versoes); err != nil {
		t.Fatalf("contar as versões: %v", err)
	}
	if versoes != 0 {
		t.Fatalf("a migração não pode semear o playbook, veio %d versão(ões)", versoes)
	}

	id, err := db.GravarPlaybook(ctx, playbookDeTeste())
	if err != nil {
		t.Fatalf("gravar o playbook: %v", err)
	}
	if _, err := db.LerPlaybook(ctx, id); err != nil {
		t.Fatalf("ler o playbook gravado: %v", err)
	}

	// `down` reverte uma migração por chamada, da mais recente para a mais antiga. A 0010
	// (rascunho e vínculo da conversa, #96) está acima desta, então descer até o esquema que criou
	// o playbook pode custar mais de uma: o laço desce **enquanto** a tabela existir, e não conta
	// quantas migrações vieram depois.
	for i := 0; existsTable(t, ctx, dsn, "playbook"); i++ {
		if i == 10 {
			t.Fatal("descer as migrações não derrubou o playbook")
		}
		if err := Aplicar(ctx, dsn, Migracoes(), "down"); err != nil {
			t.Fatalf("down %d: %v", i+1, err)
		}
	}
	for _, tabela := range tabelas {
		if existsTable(t, ctx, dsn, tabela) {
			t.Fatalf("o down deveria derrubar %s", tabela)
		}
	}

	// Reaplicar depois de reverter: o ciclo precisa fechar.
	if err := Aplicar(ctx, dsn, Migracoes(), "up"); err != nil {
		t.Fatalf("reaplicar: %v", err)
	}
	if !existsTable(t, ctx, dsn, "playbook") {
		t.Fatal("o up deveria recriar o playbook")
	}
}

// A ida e a volta: o que a porta de escrita grava é o que a leitura devolve, com a configuração, as
// perguntas em ordem, os textos com categoria, as palavras-chave e o número de teste.
func TestGravarELerPlaybook(t *testing.T) {
	db, ctx := bancoMigrado(t)

	id, err := db.GravarPlaybook(ctx, playbookDeTeste())
	if err != nil {
		t.Fatalf("gravar o playbook: %v", err)
	}
	if id == "" {
		t.Fatal("o id da versão precisa ser gerado")
	}

	lido, err := db.LerPlaybook(ctx, id)
	if err != nil {
		t.Fatalf("ler o playbook: %v", err)
	}

	if lido.ID != id || lido.Version != 1 {
		t.Errorf("id/versão: veio (%s, %d)", lido.ID, lido.Version)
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
	if len(lido.Perguntas) != 2 || lido.Perguntas[0].Nome != "q_nome" || lido.Perguntas[1].Ordem != 2 {
		t.Fatalf("perguntas: veio %+v", lido.Perguntas)
	}
	// Os textos, com a categoria de cada um.
	porNome := map[string]MensagemPlaybook{}
	for _, m := range lido.Mensagens {
		porNome[m.Nome] = m
	}
	if got := porNome["boas_vindas"]; got.Categoria != "service" {
		t.Errorf("boas_vindas deveria ser service, veio %q", got.Categoria)
	}
	if got := porNome["lembrete_d_0"]; got.Categoria != "utility" {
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

	pb := playbookDeTeste()
	pb.Latitude, pb.Longitude = nil, nil

	id, err := db.GravarPlaybook(ctx, pb)
	if err != nil {
		t.Fatalf("gravar o playbook: %v", err)
	}
	lido, err := db.LerPlaybook(ctx, id)
	if err != nil {
		t.Fatalf("ler o playbook: %v", err)
	}
	if lido.Latitude != nil || lido.Longitude != nil {
		t.Errorf("sem mapa, as coordenadas deveriam ser nulas: veio (%v, %v)", lido.Latitude, lido.Longitude)
	}
}

// A versão que não existe é ausência, não falha de banco.
func TestLerPlaybookInexistenteEhNotFound(t *testing.T) {
	db, ctx := bancoMigrado(t)

	if _, err := db.LerPlaybook(ctx, "00000000-0000-0000-0000-000000000000"); err != ErrNotFound {
		t.Fatalf("esperava ErrNotFound, veio %v", err)
	}
}

// As invariantes estruturais moram no banco, e o código com bug não as fura: categoria fora da
// lista, faixa invertida, prazo não positivo, coordenada solta, nome/ordem repetidos e palavra-chave
// duplicada na mesma versão são todos recusados.
func TestPlaybookRecusaDadoEstruturalmenteInvalido(t *testing.T) {
	db, ctx := bancoMigrado(t)

	id, err := db.GravarPlaybook(ctx, playbookDeTeste())
	if err != nil {
		t.Fatalf("gravar o playbook: %v", err)
	}

	// Um id fixo para as linhas cruas dos casos; o valor não importa, só não colidir.
	const fixo = "'00000000-0000-0000-0000-000000000001'"

	casos := []struct {
		nome  string
		query string
	}{
		{
			"categoria fora da lista",
			`insert into mensagem_playbook (id, playbook_id, nome, texto, categoria)
			 values (` + fixo + `, $1, 'x', 'y', 'promocao')`,
		},
		{
			"nome de texto repetido na versão",
			`insert into mensagem_playbook (id, playbook_id, nome, texto, categoria)
			 values (` + fixo + `, $1, 'boas_vindas', 'y', 'service')`,
		},
		{
			"ordem de pergunta repetida na versão",
			`insert into pergunta (id, playbook_id, ordem, nome, texto)
			 values (` + fixo + `, $1, 1, 'q_outra', 'x')`,
		},
		{
			"nome de pergunta repetido na versão",
			`insert into pergunta (id, playbook_id, ordem, nome, texto)
			 values (` + fixo + `, $1, 9, 'q_nome', 'x')`,
		},
		{
			"palavra-chave repetida na versão",
			`insert into palavra_chave (id, playbook_id, palavra)
			 values (` + fixo + `, $1, 'BALLET')`,
		},
		{
			"versão repetida",
			`insert into playbook (id, version, avaliacao_idade_min, avaliacao_idade_max, retorno_meses)
			 values (` + fixo + `, 1, 3, 5, 6)`,
		},
		{
			"faixa de avaliação invertida",
			`insert into playbook (id, version, avaliacao_idade_min, avaliacao_idade_max, retorno_meses)
			 values (` + fixo + `, 2, 6, 3, 6)`,
		},
		{
			"prazo de retorno não positivo",
			`insert into playbook (id, version, avaliacao_idade_min, avaliacao_idade_max, retorno_meses)
			 values (` + fixo + `, 2, 3, 5, 0)`,
		},
		{
			"coordenada solta (latitude sem longitude)",
			`insert into playbook (id, version, avaliacao_idade_min, avaliacao_idade_max, retorno_meses, latitude)
			 values (` + fixo + `, 2, 3, 5, 6, -23.5)`,
		},
	}

	for _, c := range casos {
		t.Run(c.nome, func(t *testing.T) {
			if _, err := db.Pool.Exec(ctx, c.query, id); err == nil {
				t.Errorf("o banco deveria recusar: %s", c.nome)
			}
		})
	}
}
