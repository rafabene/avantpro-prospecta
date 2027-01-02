package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// A máquina do funil (#109). Ela é separada da máquina da conversa (ADR-005): o lead continua
// `qualificado` com a conversa encerrada, e assumir a conversa não move o lead.

// transicoesDaEtapa diz para onde cada etapa pode ir, pela tabela "Transições permitidas" do
// `negocio/processo.md`. Etapa sem destino é terminal.
var transicoesDaEtapa = map[string][]string{
	"novo":        {"qualificado", "perdido"},
	"qualificado": {"aula_agendada", "perdido"},
	// Cancelar, ou faltar pela primeira vez, devolve o lead a quem ainda precisa de horário.
	"aula_agendada":      {"compareceu", "qualificado", "perdido"},
	"compareceu":         {"em_fechamento", "aguardando_retorno"},
	"em_fechamento":      {"matriculado", "perdido"},
	"matriculado":        {}, // terminal do produto (ADR-010)
	"aguardando_retorno": {"aula_agendada", "matriculado", "perdido"},
	"perdido":            {"novo"}, // o contato voltou a escrever
}

// Autor é quem mudou a etapa: o bot ou alguém da equipe. O valor zero é inválido de propósito, para
// quem esquecer o autor receber erro em vez de ter o ato atribuído ao bot.
type Autor struct {
	tipo      string
	usuarioID string
}

// AutorBot é o autor de toda mudança automática, inclusive a que um prazo dispara.
func AutorBot() Autor { return Autor{tipo: "bot"} }

// AutorUsuario é alguém da equipe, identificado pela sessão.
func AutorUsuario(id string) Autor { return Autor{tipo: "usuario", usuarioID: id} }

// Humano diz se o ato é de uma pessoa da equipe.
func (a Autor) Humano() bool { return a.tipo == "usuario" }

// UsuarioID é vazio quando o autor é o bot.
func (a Autor) UsuarioID() string { return a.usuarioID }

var errAutorAusente = errors.New("a mudança de etapa precisa de autor")

func (a Autor) validar() error {
	if a.tipo == "bot" || (a.Humano() && a.usuarioID != "") {
		return nil
	}
	return errAutorAusente
}

// TransicaoInvalida é a recusa de uma mudança que a máquina não permite (`TRANSICAO_INVALIDA`).
type TransicaoInvalida struct {
	De   string
	Para string
}

func (e *TransicaoInvalida) Error() string {
	return fmt.Sprintf("o lead não pode ir de %q para %q", e.De, e.Para)
}

// ErrMatriculaExigeHumano é a recusa da matrícula feita pelo bot (ADR-010).
var ErrMatriculaExigeHumano = errors.New("a matrícula só muda por ação humana")

// validarTransicao aplica a tabela e a regra da matrícula. Repetir a etapa atual também é recusado: não
// houve mudança, e o histórico ganharia uma linha falsa.
func validarTransicao(de, para string, autor Autor) error {
	if err := autor.validar(); err != nil {
		return err
	}
	if !slices.Contains(transicoesDaEtapa[de], para) {
		return &TransicaoInvalida{De: de, Para: para}
	}
	if para == "matriculado" && !autor.Humano() {
		return ErrMatriculaExigeHumano
	}
	return nil
}

// MudancaDeEtapa é uma linha do histórico. `De` é vazia na criação do lead.
type MudancaDeEtapa struct {
	De    string
	Para  string
	Autor Autor
	Em    time.Time
}

// MudarEtapa leva o lead a outra etapa e grava quem fez e quando, na mesma transação.
//
// Não há rota para ela: cada mudança é consequência de um ato com regra própria — reservar a vaga,
// marcar presença, registrar a matrícula —, e uma rota genérica deixaria a etapa andar sem o ato.
func (p *Postgres) MudarEtapa(ctx context.Context, leadID, para string, autor Autor) (Lead, error) {
	tx, err := p.Pool.Begin(ctx)
	if err != nil {
		return Lead{}, fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if err := mudarEtapa(ctx, tx, leadID, para, autor); err != nil {
		return Lead{}, err
	}
	lead, err := lerLead(ctx, tx, leadID)
	if err != nil {
		return Lead{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Lead{}, fmt.Errorf("commit: %w", err)
	}
	return lead, nil
}

// mudarEtapa é a mudança dentro da transação do ato que a causou. A linha do lead fica travada até o
// fim dela: de duas mudanças ao mesmo tempo, a segunda é validada contra o resultado da primeira.
func mudarEtapa(ctx context.Context, tx pgx.Tx, leadID, para string, autor Autor) error {
	var de string
	if err := tx.QueryRow(ctx, `select etapa from lead where id = $1 for update`, leadID).Scan(&de); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return fmt.Errorf("ler a etapa do lead: %w", err)
	}
	if err := validarTransicao(de, para, autor); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx,
		`update lead set etapa = $2, updated_at = now() where id = $1`, leadID, para); err != nil {
		return fmt.Errorf("mudar a etapa do lead: %w", err)
	}
	return registrarEtapa(ctx, tx, leadID, de, para, autor)
}

func registrarEtapa(ctx context.Context, tx pgx.Tx, leadID, de, para string, autor Autor) error {
	id, err := uuid.NewV7()
	if err != nil {
		return fmt.Errorf("gerar o id da mudança de etapa: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		insert into lead_etapa (id, lead_id, de, para, autor, autor_id)
		values ($1, $2, nullif($3, ''), $4, $5, nullif($6, '')::uuid)`,
		id, leadID, de, para, autor.tipo, autor.usuarioID); err != nil {
		return fmt.Errorf("registrar a mudança de etapa: %w", err)
	}
	return nil
}

// HistoricoDeEtapas devolve as mudanças do lead, da mais antiga para a mais nova. Lead que não existe
// devolve lista vazia.
func (p *Postgres) HistoricoDeEtapas(ctx context.Context, leadID string) ([]MudancaDeEtapa, error) {
	linhas, err := p.Pool.Query(ctx, `
		select coalesce(de, ''), para, autor, coalesce(autor_id::text, ''), created_at
		from lead_etapa
		where lead_id = $1
		order by created_at, id`, leadID)
	if err != nil {
		return nil, fmt.Errorf("ler o histórico de etapas: %w", err)
	}
	historico, err := pgx.CollectRows(linhas, func(linha pgx.CollectableRow) (MudancaDeEtapa, error) {
		var m MudancaDeEtapa
		err := linha.Scan(&m.De, &m.Para, &m.Autor.tipo, &m.Autor.usuarioID, &m.Em)
		return m, err
	})
	if err != nil {
		return nil, fmt.Errorf("ler o histórico de etapas: %w", err)
	}
	return historico, nil
}
