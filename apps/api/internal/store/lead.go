package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// A qualificação em duas entidades (#265): o **aluno** (quem dança) e o **lead** (o funil de um
// contato sobre ele). O nome do aluno e o `quem_escreve` são o que a cópia (#258) lê para decidir se
// `[NOME]` e `[NOME DO ALUNO]` são a mesma pessoa; a `interesse` (ADR-012) é entidade à parte, e não
// mora aqui.

// EtapasDoFunil é o conjunto **fechado** das etapas do lead — o do glossário, "etapa do funil". A lista
// é a mesma do `CHECK` da `lead`, e um teste de integração insere cada valor dela no banco para provar
// que as duas não divergem (padrão de dados e migrações). `lista_interesse` **não** está aqui: ela é a
// entidade `interesse` (ADR-012), e não um estágio do lead.
var EtapasDoFunil = []string{
	"novo",               // o contato escreveu e ainda não respondeu nada
	"qualificado",        // respondeu idade, nome, modalidade e experiência
	"aula_agendada",      // vaga reservada
	"compareceu",         // a aula experimental aconteceu
	"em_fechamento",      // o atendente conduz o fechamento
	"matriculado",        // terminal do produto (ADR-010)
	"aguardando_retorno", // avaliação de adaptação não aprovada
	"perdido",            // horário, no-show, sete dias sem fechar ou qualificação não concluída
}

// QuemEscreveValores é o conjunto **fechado** do `quem_escreve`: o dono do perfil é quem dança
// (`aluno`) ou o responsável por ele (`responsavel`). A lista é a mesma do `CHECK` da `lead`. Nulo — a
// entrada ainda não respondeu — **não** é um valor dela: é a ausência do dado, e o `CHECK` a aceita.
var QuemEscreveValores = []string{"aluno", "responsavel"}

// OrigensDoLead é o conjunto **fechado** da origem, o mesmo do `CHECK` da `lead`. Nula é "não se sabe".
var OrigensDoLead = []string{
	"anuncio",       // clicou num anúncio: a entrega trouxe `referral`
	"palavra_chave", // a primeira mensagem é uma palavra-chave do playbook
	"qr",            // leu o QR code
	"direto",        // escreveu sem nenhum dos três
}

// Aluno é quem dança: o nome e a idade que a qualificação coleta, sem cadastro próprio do menor
// (ADR-019, regra 4). Idade nula é a que ainda não veio, e nome vazio é o mesmo estado; os dois são
// válidos, porque quem cita o aluno não envia mensagem com marcador vazio (ADR-024, regra 8).
type Aluno struct {
	ID    string
	Nome  string
	Idade *int
}

// Lead é o funil de um contato sobre um aluno: a etapa, quem escreve e o aluno. `QuemEscreve` nula é a
// entrada que ainda não respondeu ao `boas_vindas` — e é ela que a cópia lê para decidir se `[NOME]` e
// `[NOME DO ALUNO]` colapsam (`aluno`) ou não (`responsavel`) (#258).
type Lead struct {
	ID          string
	ContatoID   string
	AlunoID     string
	Etapa       string
	QuemEscreve *string
	// Origem e Campanha são da captação (#111), e DonoID é quem da equipe cuida do lead. Nulas são o
	// que ainda não se sabe.
	Origem   *string
	Campanha *string
	DonoID   *string
	Aluno    Aluno
}

// NovoLead é o que a criação precisa: o contato dono do funil, o aluno (nome e idade) e a resposta da
// entrada sobre quem escreve, quando ela já veio. O `Autor` é obrigatório: a criação é a primeira linha
// do histórico de etapas.
type NovoLead struct {
	Autor       Autor
	ContatoID   string
	AlunoNome   string
	AlunoIdade  *int
	QuemEscreve *string
	Origem      *string
	Campanha    *string
}

// AlteracaoDeLead é o que a correção pode mudar — a do atendente, e a do motor quando ele aprende mais.
// Campo nulo é "não muda"; a idade distingue nulo de `0`, porque zero é a idade de um bebê.
type AlteracaoDeLead struct {
	QuemEscreve *string
	AlunoNome   *string
	AlunoIdade  *int
	DonoID      *string
}

// ViolacaoDoLead é uma regra do lead que o corpo enviado fere, com o **campo** e o **texto** que a tela
// precisa para corrigir. Mesma forma da violação da política e da do playbook.
type ViolacaoDoLead struct {
	Campo    string
	Codigo   string
	Mensagem string
}

// LeadInvalido é a recusa de um lead que não pode ser gravado. Leva **todas** as violações: a tela
// mostra todas de uma vez, e não uma por reenvio.
type LeadInvalido struct {
	Violacoes []ViolacaoDoLead
}

func (e *LeadInvalido) Error() string { return "o lead enviado é inválido" }

// ValidarQuemEscreve recusa o `quem_escreve` fora do conjunto fechado. Nulo **passa**: é a entrada que
// ainda não respondeu, e não um valor de fora. O `CHECK` do banco recusa o mesmo conjunto; aqui ele
// ganha campo e texto, e o handler o traduz no `422`.
func ValidarQuemEscreve(quemEscreve *string) []ViolacaoDoLead {
	if quemEscreve == nil || quemEscreveValido(*quemEscreve) {
		return nil
	}
	return []ViolacaoDoLead{{
		Campo:    "quem_escreve",
		Codigo:   "QUEM_ESCREVE_INVALIDO",
		Mensagem: "Quem escreve é `aluno` (quem dança fala por si) ou `responsavel`.",
	}}
}

func quemEscreveValido(valor string) bool {
	for _, permitido := range QuemEscreveValores {
		if permitido == valor {
			return true
		}
	}
	return false
}

// idadeNula traduz a idade para o que a coluna espera: nula vira `NULL` — o dado que ainda não veio —,
// e o valor vai como `int16`, o tipo do `smallint`. Distinguir os dois é o que faz a correção da idade
// não apagar o que já estava lá: no `coalesce($n, idade)`, nulo é "não muda".
func idadeNula(idade *int) any {
	if idade == nil {
		return nil
	}
	return int16(*idade)
}

// CriarLead grava o aluno e o funil dele, numa transação só: o lead sem o aluno seria um funil sobre
// ninguém. O contato precisa existir — sem ele o lead não tem dono, e a FK viraria erro cru de SQL
// (500) em vez da ausência que o cliente entende.
//
// Esta é a escrita que o **motor de qualificação** (F1.4) fará quando aprender o aluno e a resposta ao
// `boas_vindas`; hoje quem a alcança pela rota é o atendente que corrige o que a conversa deixou.
func (p *Postgres) CriarLead(ctx context.Context, novo NovoLead) (Lead, error) {
	if violacoes := ValidarQuemEscreve(novo.QuemEscreve); len(violacoes) > 0 {
		return Lead{}, &LeadInvalido{Violacoes: violacoes}
	}
	if err := novo.Autor.validar(); err != nil {
		return Lead{}, err
	}

	tx, err := p.Pool.Begin(ctx)
	if err != nil {
		return Lead{}, fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var existe bool
	if err := tx.QueryRow(ctx,
		`select exists (select 1 from contato where id = $1)`, novo.ContatoID).Scan(&existe); err != nil {
		return Lead{}, fmt.Errorf("conferir o contato: %w", err)
	}
	if !existe {
		return Lead{}, ErrNotFound
	}

	alunoID, err := uuid.NewV7()
	if err != nil {
		return Lead{}, fmt.Errorf("gerar o id do aluno: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		insert into aluno (id, nome, idade)
		values ($1, $2, $3)`, alunoID, novo.AlunoNome, idadeNula(novo.AlunoIdade)); err != nil {
		return Lead{}, fmt.Errorf("gravar o aluno: %w", err)
	}

	leadID, err := uuid.NewV7()
	if err != nil {
		return Lead{}, fmt.Errorf("gerar o id do lead: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		insert into lead (id, contato_id, aluno_id, quem_escreve, origem, campanha)
		values ($1, $2, $3, $4, $5, $6)`,
		leadID, novo.ContatoID, alunoID, novo.QuemEscreve, novo.Origem, novo.Campanha); err != nil {
		return Lead{}, fmt.Errorf("gravar o lead: %w", err)
	}
	if err := registrarEtapa(ctx, tx, leadID.String(), "", "novo", novo.Autor); err != nil {
		return Lead{}, err
	}

	lead, err := lerLead(ctx, tx, leadID.String())
	if err != nil {
		return Lead{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Lead{}, fmt.Errorf("commit: %w", err)
	}
	return lead, nil
}

// LeadPorID devolve o lead com o aluno dele. Ausente é `ErrNotFound`, não falha de banco.
func (p *Postgres) LeadPorID(ctx context.Context, id string) (Lead, error) {
	return lerLead(ctx, p.Pool, id)
}

// AtualizarLead corrige o que a conversa deixou: a resposta sobre quem escreve e o nome (ou a idade)
// do aluno. Campo nulo não é tocado — é o que faz a correção do atendente valer só para o que ele
// mudou. A leitura trava a linha (`for update`): duas correções ao mesmo tempo não se atropelam, e a
// que espera lê o resultado da outra.
func (p *Postgres) AtualizarLead(ctx context.Context, id string, alt AlteracaoDeLead) (Lead, error) {
	if violacoes := ValidarQuemEscreve(alt.QuemEscreve); len(violacoes) > 0 {
		return Lead{}, &LeadInvalido{Violacoes: violacoes}
	}

	tx, err := p.Pool.Begin(ctx)
	if err != nil {
		return Lead{}, fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var alunoID string
	if err := tx.QueryRow(ctx, `select aluno_id from lead where id = $1 for update`, id).Scan(&alunoID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Lead{}, ErrNotFound
		}
		return Lead{}, fmt.Errorf("ler o lead: %w", err)
	}

	if alt.DonoID != nil {
		if err := atribuirDono(ctx, tx, id, *alt.DonoID); err != nil {
			return Lead{}, err
		}
	}
	if alt.QuemEscreve != nil {
		if _, err := tx.Exec(ctx,
			`update lead set quem_escreve = $2, updated_at = now() where id = $1`, id, *alt.QuemEscreve); err != nil {
			return Lead{}, fmt.Errorf("corrigir o quem escreve: %w", err)
		}
	}
	if alt.AlunoNome != nil || alt.AlunoIdade != nil {
		if _, err := tx.Exec(ctx, `
			update aluno
			set nome = coalesce($2::text, nome), idade = coalesce($3::smallint, idade), updated_at = now()
			where id = $1`, alunoID, alt.AlunoNome, idadeNula(alt.AlunoIdade)); err != nil {
			return Lead{}, fmt.Errorf("corrigir o aluno: %w", err)
		}
	}

	lead, err := lerLead(ctx, tx, id)
	if err != nil {
		return Lead{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Lead{}, fmt.Errorf("commit: %w", err)
	}
	return lead, nil
}

// atribuirDono põe o lead sob os cuidados de alguém que atende. Conta desativada e professora são
// recusadas: nenhuma das duas alcança a inbox.
func atribuirDono(ctx context.Context, tx pgx.Tx, leadID, donoID string) error {
	var atende bool
	if err := tx.QueryRow(ctx, `
		select exists (
			select 1 from app_user
			where id = $1 and active and role in ('admin', 'atendente'))`, donoID).Scan(&atende); err != nil {
		return fmt.Errorf("conferir o dono do lead: %w", err)
	}
	if !atende {
		return &LeadInvalido{Violacoes: []ViolacaoDoLead{{
			Campo:    "dono_id",
			Codigo:   "DONO_INVALIDO",
			Mensagem: "O dono do lead precisa ser alguém ativo que atende.",
		}}}
	}
	if _, err := tx.Exec(ctx,
		`update lead set dono_id = $2, updated_at = now() where id = $1`, leadID, donoID); err != nil {
		return fmt.Errorf("atribuir o dono do lead: %w", err)
	}
	return nil
}

// consultador é o que a leitura do lead precisa de quem a chama: o pool, na leitura, ou a transação, na
// escrita, para o lead ser lido de dentro da mesma transação que o gravou.
type consultador interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// lerLead lê o lead com o aluno dele numa consulta só: o aluno é parte do recurso, e buscá-lo à parte
// seria o N+1 de um por leitura.
func lerLead(ctx context.Context, q consultador, id string) (Lead, error) {
	var lead Lead
	var quemEscreve *string
	var idade *int16
	err := q.QueryRow(ctx, `
		select l.id, l.contato_id, l.aluno_id, l.etapa, l.quem_escreve, l.origem, l.campanha, l.dono_id,
			a.nome, a.idade
		from lead l
		join aluno a on a.id = l.aluno_id
		where l.id = $1`, id).Scan(
		&lead.ID, &lead.ContatoID, &lead.AlunoID, &lead.Etapa, &quemEscreve, &lead.Origem, &lead.Campanha,
		&lead.DonoID, &lead.Aluno.Nome, &idade)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Lead{}, ErrNotFound
		}
		return Lead{}, fmt.Errorf("ler o lead: %w", err)
	}
	lead.QuemEscreve = quemEscreve
	lead.Aluno.ID = lead.AlunoID
	if idade != nil {
		valor := int(*idade)
		lead.Aluno.Idade = &valor
	}
	return lead, nil
}
