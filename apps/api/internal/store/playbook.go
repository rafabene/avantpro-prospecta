package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// ActionPlaybookPublicado é a ação da trilha da publicação (ADR-008, regra 2): publicar troca o
// roteiro que atende, é ato de alguém, e a auditoria é a prova de **quem publicou** (ADR-018).
// Mora junto do seu uso, como a ação da política de atendimento.
const ActionPlaybookPublicado = "playbook_published"

// ErrSemRascunho indica publicar sem rascunho: nada foi editado desde a última publicação, e não
// há versão nova a materializar.
var ErrSemRascunho = errors.New("nao ha rascunho para publicar")

// Playbook é o roteiro da escola como dado (ADR-008): a versão que reúne a configuração do
// atendimento, as perguntas de qualificação, os textos com categoria de template e as palavras-chave
// de entrada. Cada linha é um **instantâneo**; `Version` identifica o número publicado, e a conversa
// em andamento termina na versão em que começou (#96). O rascunho — a versão ainda **sem número**,
// que a edição usa — é o mesmo conteúdo sem número: quem o grava é `CriarRascunho`, e `LerPlaybook`
// só devolve versão publicada.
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
	Latitude      *float64
	Longitude     *float64
	LinkMapa      string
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

	if err := gravarConteudo(ctx, tx, id.String(), pb); err != nil {
		return "", err
	}

	if err := tx.Commit(ctx); err != nil {
		return "", fmt.Errorf("commit: %w", err)
	}
	return id.String(), nil
}

// gravarConteudo grava o conteúdo de um playbook — perguntas, textos, palavras-chave e números de
// teste — na transação do chamador. É o miolo comum de `GravarPlaybook` (versão publicada direto,
// do seed) e `CriarRascunho` (versão sem número, da edição): as duas guardam o mesmo formato, e o
// que as separa é a versão.
func gravarConteudo(ctx context.Context, tx pgx.Tx, playbookID string, pb Playbook) error {
	for _, q := range pb.Perguntas {
		qid, err := uuid.NewV7()
		if err != nil {
			return fmt.Errorf("gerar id da pergunta: %w", err)
		}
		if _, err := tx.Exec(ctx, `
			insert into pergunta (id, playbook_id, ordem, nome, texto)
			values ($1, $2, $3, $4, $5)`,
			qid.String(), playbookID, q.Ordem, q.Nome, q.Texto); err != nil {
			return fmt.Errorf("gravar a pergunta %q: %w", q.Nome, err)
		}
	}

	for _, m := range pb.Mensagens {
		mid, err := uuid.NewV7()
		if err != nil {
			return fmt.Errorf("gerar id da mensagem: %w", err)
		}
		if _, err := tx.Exec(ctx, `
			insert into mensagem_playbook (id, playbook_id, nome, texto, categoria)
			values ($1, $2, $3, $4, $5)`,
			mid.String(), playbookID, m.Nome, m.Texto, m.Categoria); err != nil {
			return fmt.Errorf("gravar a mensagem %q: %w", m.Nome, err)
		}
	}

	for _, palavra := range pb.PalavrasChave {
		pid, err := uuid.NewV7()
		if err != nil {
			return fmt.Errorf("gerar id da palavra-chave: %w", err)
		}
		if _, err := tx.Exec(ctx, `
			insert into palavra_chave (id, playbook_id, palavra)
			values ($1, $2, $3)`, pid.String(), playbookID, palavra); err != nil {
			return fmt.Errorf("gravar a palavra-chave %q: %w", palavra, err)
		}
	}

	for _, telefone := range pb.NumerosTeste {
		if _, err := tx.Exec(ctx, `
			insert into numero_teste (playbook_id, telefone)
			values ($1, $2)`, playbookID, telefone); err != nil {
			return fmt.Errorf("gravar o número de teste %q: %w", telefone, err)
		}
	}
	return nil
}

// apagarConteudo limpa o conteúdo de um playbook. Serve à edição do rascunho: substituir o
// conteúdo antigo antes de gravar o novo é o que faz o rascunho refletir exatamente o que foi
// enviado, sem sobras do que saiu.
func apagarConteudo(ctx context.Context, tx pgx.Tx, playbookID string) error {
	// Os nomes são constantes do código, não entrada de fora: o laço é só para não repetir a query.
	for _, tabela := range []string{"pergunta", "mensagem_playbook", "palavra_chave", "numero_teste"} {
		if _, err := tx.Exec(ctx, "delete from "+tabela+" where playbook_id = $1", playbookID); err != nil {
			return fmt.Errorf("limpar o conteúdo do rascunho: %w", err)
		}
	}
	return nil
}

// CriarRascunho grava o rascunho do playbook — a versão **sem número** que a edição usa (ADR-008,
// regra 2). Só existe um rascunho: se já houver, o conteúdo dele é substituído; se não, um novo é
// criado. Tudo numa transação só: o banco nunca fica com o rascunho pela metade.
//
// Quem lê a versão publicada para começar a edição a partir dela é o chamador (#98/#101); aqui o
// rascunho nasce exatamente do que foi enviado. Semear o primeiro conteúdo é a #99.
func (p *Postgres) CriarRascunho(ctx context.Context, pb Playbook) (string, error) {
	tx, err := p.Pool.Begin(ctx)
	if err != nil {
		return "", fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// O `for update` trava o rascunho, se existir: dois editores não se atropelam, e ele também
	// serializa editar com publicar.
	var id string
	err = tx.QueryRow(ctx, `select id from playbook where version is null for update`).Scan(&id)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		novo, err := uuid.NewV7()
		if err != nil {
			return "", fmt.Errorf("gerar id do rascunho: %w", err)
		}
		id = novo.String()
		// `version` entra nula: é o que marca a linha como rascunho — a próxima versão, ainda sem
		// número, porque o número nasce na publicação.
		if _, err := tx.Exec(ctx, `
			insert into playbook (id, version, avaliacao_idade_min, avaliacao_idade_max, retorno_meses,
			                      latitude, longitude, link_mapa)
			values ($1, null, $2, $3, $4, $5, $6, $7)`,
			id, pb.AvaliacaoIdadeMin, pb.AvaliacaoIdadeMax, pb.RetornoMeses,
			pb.Latitude, pb.Longitude, pb.LinkMapa); err != nil {
			return "", fmt.Errorf("criar o rascunho: %w", err)
		}
	case err != nil:
		return "", fmt.Errorf("procurar o rascunho: %w", err)
	default:
		// Já existe: atualiza a configuração e troca o conteúdo inteiro, para o rascunho refletir
		// exatamente o que foi enviado — editar é substituir, não acrescentar.
		if _, err := tx.Exec(ctx, `
			update playbook
			set avaliacao_idade_min = $2, avaliacao_idade_max = $3, retorno_meses = $4,
			    latitude = $5, longitude = $6, link_mapa = $7, updated_at = now()
			where id = $1`,
			id, pb.AvaliacaoIdadeMin, pb.AvaliacaoIdadeMax, pb.RetornoMeses,
			pb.Latitude, pb.Longitude, pb.LinkMapa); err != nil {
			return "", fmt.Errorf("atualizar o rascunho: %w", err)
		}
		if err := apagarConteudo(ctx, tx, id); err != nil {
			return "", err
		}
	}

	if err := gravarConteudo(ctx, tx, id, pb); err != nil {
		return "", err
	}
	if err := tx.Commit(ctx); err != nil {
		return "", fmt.Errorf("commit: %w", err)
	}
	return id, nil
}

// PublicarPlaybook materializa a versão publicada a partir do rascunho (ADR-008, regra 2):
// incrementa `version` — o próximo número depois do maior publicado, o 1 na primeira vez — e grava,
// na **mesma transação**, a auditoria de **quem publicou** (ADR-018). Ao ganhar número, a linha do
// rascunho vira o instantâneo publicado e imutável; a partir daí só uma edição nova, que abre um
// rascunho novo, muda o que se publica. As versões anteriores permanecem, e a conversa presa a uma
// delas continua lendo-a.
//
// Sem rascunho não há o que publicar: ErrSemRascunho. O `for update` serializa publicações
// concorrentes — a segunda encontra o rascunho já publicado e recebe o mesmo erro.
func (p *Postgres) PublicarPlaybook(ctx context.Context, autor AuditEvent) (Playbook, error) {
	tx, err := p.Pool.Begin(ctx)
	if err != nil {
		return Playbook{}, fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var id string
	err = tx.QueryRow(ctx, `select id from playbook where version is null for update`).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Playbook{}, ErrSemRascunho
	}
	if err != nil {
		return Playbook{}, fmt.Errorf("procurar o rascunho: %w", err)
	}

	// O número é o próximo depois do maior publicado; a subconsulta exclui o próprio rascunho
	// (`version` nula). É esta atualização que materializa a versão.
	var versao int
	if err := tx.QueryRow(ctx, `
		update playbook
		set version = (select coalesce(max(version), 0) + 1 from playbook where version is not null),
		    updated_at = now()
		where id = $1
		returning version`, id).Scan(&versao); err != nil {
		return Playbook{}, fmt.Errorf("publicar o rascunho: %w", err)
	}

	// O alvo é a versão recém-publicada, e o motivo diz o número dela: a linha da trilha responde
	// "quem publicou a versão N", sem guardar conteúdo de roteiro.
	if err := registrarAuditoria(ctx, tx, AuditEvent{
		AtorID:    autor.AtorID,
		Acao:      ActionPlaybookPublicado,
		Alvo:      id,
		Motivo:    fmt.Sprintf("versão %d", versao),
		RequestID: autor.RequestID,
	}); err != nil {
		return Playbook{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return Playbook{}, fmt.Errorf("commit: %w", err)
	}

	// A leitura sai depois do commit, pelo pool: a versão já está publicada e imutável, e é o
	// instantâneo inteiro que quem publicou (a tela, a #101) quer de volta.
	return p.LerPlaybook(ctx, id)
}

// PlaybookDaConversa devolve a versão do playbook a que a conversa está presa — a versão com que
// ela começou e na qual termina (ADR-008, regra 2). Publicar uma versão nova não a move: a FK
// aponta para o instantâneo imutável, e é ele que a leitura devolve.
//
// Conversa sem vínculo — histórica, de antes do playbook, ou de quem não passa pelo roteiro — é
// ausência (ErrNotFound), e não falha: nem toda conversa nasce do playbook.
func (p *Postgres) PlaybookDaConversa(ctx context.Context, conversaID string) (Playbook, error) {
	var playbookID *string
	err := p.Pool.QueryRow(ctx, `select playbook_id from conversa where id = $1`, conversaID).Scan(&playbookID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Playbook{}, ErrNotFound
	}
	if err != nil {
		return Playbook{}, fmt.Errorf("ler o playbook da conversa: %w", err)
	}
	if playbookID == nil {
		return Playbook{}, ErrNotFound
	}
	return p.LerPlaybook(ctx, *playbookID)
}

// LerPlaybook lê uma versão **publicada** do playbook e o seu conteúdo, na ordem em que o fluxo
// usa: as perguntas por `ordem`, os textos por `nome`, palavras e números como vieram. Devolve
// ErrNotFound quando a versão não existe. O rascunho não é versão — não tem número —, e quem o lê
// é `CriarRascunho`/a tela da edição; chamar isto com um rascunho é erro de quem chama.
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
