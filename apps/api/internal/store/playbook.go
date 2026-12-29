package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Playbook é o roteiro da escola como dado (ADR-008): a versão que reúne a configuração do
// atendimento, as perguntas de qualificação, os textos com categoria de template e as palavras-chave
// de entrada. Cada linha é um **instantâneo**; `Version` identifica qual, e a conversa em andamento
// termina na versão em que começou (#96).
//
// O horário de atendimento **não** mora aqui ainda: o destino dele é esta versão, e quem o traz é a
// #100. Até lá, quem responde "está aberto?" continua sendo a política provisória da v0.1
// (`horario_atendimento` + `politica_atendimento`).
type Playbook struct {
	ID      string
	Version int
	// Faixa etária da avaliação de adaptação: abaixo do mínimo é o aniversário; acima do máximo, a
	// matrícula segue sem avaliação.
	AvaliacaoIdadeMin int
	AvaliacaoIdadeMax int
	// Prazo de retorno da criança não apta, em meses.
	RetornoMeses int
	// Pin de localização e link do botão "Ver no mapa". Nulos enquanto a escola não os define.
	Latitude  *float64
	Longitude *float64
	LinkMapa  string
	// Quem recebe a aula experimental (o `[PROFESSORA]` dos roteiros). É **lista**: a escola tem mais
	// de uma professora, e o roteiro cita uma delas.
	Professoras   []string
	Perguntas     []Pergunta
	Mensagens     []MensagemPlaybook
	PalavrasChave []string
	NumerosTeste  []string
}

// Pergunta é uma pergunta de qualificação na sua posição do fluxo linear (ADR-008, regra 1): `Ordem`
// é a sequência, e `Nome` é a chave do roteiro (`q_nome`, `q_horario`).
type Pergunta struct {
	ID    string
	Ordem int
	Nome  string
	Texto string
}

// MensagemPlaybook é um texto do playbook com a categoria de template (ADR-008, regra 4): `service`
// sai só na janela de 24h; `utility` e `marketing` exigem template aprovado na Meta.
type MensagemPlaybook struct {
	ID        string
	Nome      string
	Texto     string
	Categoria string
}

// GravarPlaybook grava uma **versão nova** do playbook com o seu conteúdo, numa transação só: o banco
// nunca fica com a versão pela metade. O id da versão é gerado aqui (uuid v7) e devolvido.
//
// A validação das invariantes de negócio (até 3 planos, exatamente 1 destacado, palavra-chave sem
// ambiguidade) é da #97 e **não** entra aqui. O que entra é o que é estrutural, e o **banco** já o
// recusa: categoria fora da lista, ordem ou nome repetido, faixa invertida, coordenada solta.
func (p *Postgres) GravarPlaybook(ctx context.Context, pb Playbook) (string, error) {
	id, err := uuid.NewV7()
	if err != nil {
		return "", fmt.Errorf("gerar id do playbook: %w", err)
	}

	tx, err := p.Pool.Begin(ctx)
	if err != nil {
		return "", fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `
		insert into playbook (id, version, avaliacao_idade_min, avaliacao_idade_max, retorno_meses,
		                      latitude, longitude, link_mapa)
		values ($1, $2, $3, $4, $5, $6, $7, $8)`,
		id.String(), pb.Version, pb.AvaliacaoIdadeMin, pb.AvaliacaoIdadeMax, pb.RetornoMeses,
		pb.Latitude, pb.Longitude, pb.LinkMapa); err != nil {
		return "", fmt.Errorf("gravar o playbook: %w", err)
	}

	for _, q := range pb.Perguntas {
		qid, err := uuid.NewV7()
		if err != nil {
			return "", fmt.Errorf("gerar id da pergunta: %w", err)
		}
		if _, err := tx.Exec(ctx, `
			insert into pergunta (id, playbook_id, ordem, nome, texto)
			values ($1, $2, $3, $4, $5)`,
			qid.String(), id.String(), q.Ordem, q.Nome, q.Texto); err != nil {
			return "", fmt.Errorf("gravar a pergunta %q: %w", q.Nome, err)
		}
	}

	for _, m := range pb.Mensagens {
		mid, err := uuid.NewV7()
		if err != nil {
			return "", fmt.Errorf("gerar id da mensagem: %w", err)
		}
		if _, err := tx.Exec(ctx, `
			insert into mensagem_playbook (id, playbook_id, nome, texto, categoria)
			values ($1, $2, $3, $4, $5)`,
			mid.String(), id.String(), m.Nome, m.Texto, m.Categoria); err != nil {
			return "", fmt.Errorf("gravar a mensagem %q: %w", m.Nome, err)
		}
	}

	for _, palavra := range pb.PalavrasChave {
		pid, err := uuid.NewV7()
		if err != nil {
			return "", fmt.Errorf("gerar id da palavra-chave: %w", err)
		}
		if _, err := tx.Exec(ctx, `
			insert into palavra_chave (id, playbook_id, palavra)
			values ($1, $2, $3)`, pid.String(), id.String(), palavra); err != nil {
			return "", fmt.Errorf("gravar a palavra-chave %q: %w", palavra, err)
		}
	}

	for _, telefone := range pb.NumerosTeste {
		if _, err := tx.Exec(ctx, `
			insert into numero_teste (playbook_id, telefone)
			values ($1, $2)`, id.String(), telefone); err != nil {
			return "", fmt.Errorf("gravar o número de teste %q: %w", telefone, err)
		}
	}

	for _, nome := range pb.Professoras {
		prid, err := uuid.NewV7()
		if err != nil {
			return "", fmt.Errorf("gerar id da professora: %w", err)
		}
		if _, err := tx.Exec(ctx, `
			insert into professora (id, playbook_id, nome)
			values ($1, $2, $3)`, prid.String(), id.String(), nome); err != nil {
			return "", fmt.Errorf("gravar a professora %q: %w", nome, err)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return "", fmt.Errorf("commit: %w", err)
	}
	return id.String(), nil
}

// LerPlaybook lê uma versão do playbook e o seu conteúdo, na ordem em que o fluxo usa: as perguntas
// por `ordem`, os textos por `nome`, palavras e números como vieram. Devolve ErrNotFound quando a
// versão não existe.
func (p *Postgres) LerPlaybook(ctx context.Context, id string) (Playbook, error) {
	var pb Playbook
	err := p.Pool.QueryRow(ctx, `
		select id, version, avaliacao_idade_min, avaliacao_idade_max, retorno_meses,
		       latitude, longitude, link_mapa
		from playbook
		where id = $1`, id).Scan(
		&pb.ID, &pb.Version, &pb.AvaliacaoIdadeMin, &pb.AvaliacaoIdadeMax, &pb.RetornoMeses,
		&pb.Latitude, &pb.Longitude, &pb.LinkMapa)
	if errors.Is(err, pgx.ErrNoRows) {
		return Playbook{}, ErrNotFound
	}
	if err != nil {
		return Playbook{}, fmt.Errorf("ler o playbook: %w", err)
	}

	if pb.Perguntas, err = p.lerPerguntas(ctx, id); err != nil {
		return Playbook{}, err
	}
	if pb.Mensagens, err = p.lerMensagensDoPlaybook(ctx, id); err != nil {
		return Playbook{}, err
	}
	if pb.PalavrasChave, err = p.lerPalavrasChave(ctx, id); err != nil {
		return Playbook{}, err
	}
	if pb.NumerosTeste, err = p.lerNumerosTeste(ctx, id); err != nil {
		return Playbook{}, err
	}
	if pb.Professoras, err = p.lerProfessoras(ctx, id); err != nil {
		return Playbook{}, err
	}
	return pb, nil
}

func (p *Postgres) lerPerguntas(ctx context.Context, playbookID string) ([]Pergunta, error) {
	rows, err := p.Pool.Query(ctx, `
		select id, ordem, nome, texto
		from pergunta
		where playbook_id = $1
		order by ordem`, playbookID)
	if err != nil {
		return nil, fmt.Errorf("listar as perguntas: %w", err)
	}
	defer rows.Close()

	var perguntas []Pergunta
	for rows.Next() {
		var q Pergunta
		if err := rows.Scan(&q.ID, &q.Ordem, &q.Nome, &q.Texto); err != nil {
			return nil, fmt.Errorf("ler a pergunta: %w", err)
		}
		perguntas = append(perguntas, q)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listar as perguntas: %w", err)
	}
	return perguntas, nil
}

func (p *Postgres) lerMensagensDoPlaybook(ctx context.Context, playbookID string) ([]MensagemPlaybook, error) {
	rows, err := p.Pool.Query(ctx, `
		select id, nome, texto, categoria
		from mensagem_playbook
		where playbook_id = $1
		order by nome`, playbookID)
	if err != nil {
		return nil, fmt.Errorf("listar as mensagens do playbook: %w", err)
	}
	defer rows.Close()

	var mensagens []MensagemPlaybook
	for rows.Next() {
		var m MensagemPlaybook
		if err := rows.Scan(&m.ID, &m.Nome, &m.Texto, &m.Categoria); err != nil {
			return nil, fmt.Errorf("ler a mensagem do playbook: %w", err)
		}
		mensagens = append(mensagens, m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listar as mensagens do playbook: %w", err)
	}
	return mensagens, nil
}

func (p *Postgres) lerPalavrasChave(ctx context.Context, playbookID string) ([]string, error) {
	rows, err := p.Pool.Query(ctx, `
		select palavra
		from palavra_chave
		where playbook_id = $1
		order by palavra`, playbookID)
	if err != nil {
		return nil, fmt.Errorf("listar as palavras-chave: %w", err)
	}
	defer rows.Close()

	var palavras []string
	for rows.Next() {
		var palavra string
		if err := rows.Scan(&palavra); err != nil {
			return nil, fmt.Errorf("ler a palavra-chave: %w", err)
		}
		palavras = append(palavras, palavra)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listar as palavras-chave: %w", err)
	}
	return palavras, nil
}

func (p *Postgres) lerNumerosTeste(ctx context.Context, playbookID string) ([]string, error) {
	rows, err := p.Pool.Query(ctx, `
		select telefone
		from numero_teste
		where playbook_id = $1
		order by telefone`, playbookID)
	if err != nil {
		return nil, fmt.Errorf("listar os números de teste: %w", err)
	}
	defer rows.Close()

	var numeros []string
	for rows.Next() {
		var telefone string
		if err := rows.Scan(&telefone); err != nil {
			return nil, fmt.Errorf("ler o número de teste: %w", err)
		}
		numeros = append(numeros, telefone)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listar os números de teste: %w", err)
	}
	return numeros, nil
}

func (p *Postgres) lerProfessoras(ctx context.Context, playbookID string) ([]string, error) {
	rows, err := p.Pool.Query(ctx, `
		select nome
		from professora
		where playbook_id = $1
		order by nome`, playbookID)
	if err != nil {
		return nil, fmt.Errorf("listar as professoras: %w", err)
	}
	defer rows.Close()

	var nomes []string
	for rows.Next() {
		var nome string
		if err := rows.Scan(&nome); err != nil {
			return nil, fmt.Errorf("ler a professora: %w", err)
		}
		nomes = append(nomes, nome)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listar as professoras: %w", err)
	}
	return nomes, nil
}
