package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// Ações da posse da conversa (ADR-005). A renovação pelo heartbeat não entra na trilha: é a
// tela dizendo "continuo aqui" a cada 30 segundos, e não um ato de alguém.
const (
	ActionConversationClaimed  = "conversation_claimed"
	ActionConversationReleased = "conversation_released"
	// A expiração não tem ator — quem a faz é a varredura —, e o motivo guarda o id de quem
	// tinha a posse: sem ele, a linha não diria de quem a conversa saiu.
	ActionConversationClaimExpired = "conversation_claim_expired"
)

const (
	estadoBot       = "bot"
	estadoEncerrada = "encerrada"
)

// ErrSemPosse indica liberar ou renovar a posse de conversa que ninguém tem: ela expirou, ou
// nunca foi assumida.
var ErrSemPosse = errors.New("ninguem tem a posse da conversa")

// ErrConversaEncerrada indica ação de posse em conversa que já terminou.
var ErrConversaEncerrada = errors.New("conversa encerrada")

// PosseDeOutro indica que a conversa tem outro dono na inbox, ou que está com o bot. Leva quem
// é o dono, porque é o que o `409` diz a quem tentou.
type PosseDeOutro struct {
	DonoID    string
	DonoEmail string
	// Bot é verdadeiro quando quem tem a conversa é o bot, e não um atendente.
	Bot bool
}

func (e *PosseDeOutro) Error() string {
	if e.Bot {
		return "a conversa esta com o bot"
	}
	return "a conversa tem outro dono: " + e.DonoID
}

// Conversa é o recurso da inbox: o estado, a posse e o início da espera.
type Conversa struct {
	ID              string
	ContatoID       string
	Estado          string
	DonoID          *string
	PosseExpiraEm   *time.Time
	AguardandoDesde *time.Time
}

const colunasDaConversa = `id, contato_id, estado, dono_id, posse_expira_em, aguardando_desde`

func lerConversa(row pgx.Row) (Conversa, error) {
	var c Conversa
	err := row.Scan(&c.ID, &c.ContatoID, &c.Estado, &c.DonoID, &c.PosseExpiraEm, &c.AguardandoDesde)
	if errors.Is(err, pgx.ErrNoRows) {
		return Conversa{}, ErrNotFound
	}
	return c, err
}

// AssumirConversa dá a posse ao ator por `ttl`. Assume a conversa da fila ou a respondida pelo
// app, que é humana sem dono na inbox. A linha travada é o que faz dois pedidos simultâneos
// darem uma posse e um `PosseDeOutro`: o segundo espera o primeiro e lê o dono que ele gravou.
// Quem já é o dono só renova, sem nova linha na trilha.
func (p *Postgres) AssumirConversa(ctx context.Context, id string, ttl time.Duration, autor AuditEvent) (Conversa, error) {
	tx, err := p.Pool.Begin(ctx)
	if err != nil {
		return Conversa{}, fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	atual, err := lerConversa(tx.QueryRow(ctx, `select `+colunasDaConversa+` from conversa where id = $1 for update`, id))
	if err != nil {
		return Conversa{}, err
	}
	switch {
	case atual.Estado == estadoEncerrada:
		return Conversa{}, ErrConversaEncerrada
	case atual.Estado == estadoBot:
		return Conversa{}, &PosseDeOutro{Bot: true}
	case atual.DonoID != nil && *atual.DonoID != autor.AtorID:
		return Conversa{}, posseDeOutro(ctx, tx, *atual.DonoID)
	}

	assumida, err := lerConversa(tx.QueryRow(ctx, `
		update conversa
		set estado = $2, dono_id = $3, posse_expira_em = now() + make_interval(secs => $4), updated_at = now()
		where id = $1
		returning `+colunasDaConversa, id, estadoHumano, autor.AtorID, ttl.Seconds()))
	if err != nil {
		return Conversa{}, fmt.Errorf("assumir a conversa: %w", err)
	}

	if atual.DonoID == nil {
		if err := registrarAuditoria(ctx, tx, AuditEvent{
			AtorID: autor.AtorID, Acao: ActionConversationClaimed, Alvo: id, RequestID: autor.RequestID,
		}); err != nil {
			return Conversa{}, err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return Conversa{}, fmt.Errorf("commit: %w", err)
	}
	return assumida, nil
}

// RenovarPosse estende a posse do ator por `ttl`: é o heartbeat da tela aberta. Só o dono
// renova, e a posse que a varredura já devolveu à fila não volta por aqui — a tela precisa
// saber que a perdeu.
func (p *Postgres) RenovarPosse(ctx context.Context, id, atorID string, ttl time.Duration) (Conversa, error) {
	renovada, err := lerConversa(p.Pool.QueryRow(ctx, `
		update conversa
		set posse_expira_em = now() + make_interval(secs => $3), updated_at = now()
		where id = $1 and dono_id = $2
		returning `+colunasDaConversa, id, atorID, ttl.Seconds()))
	if !errors.Is(err, ErrNotFound) {
		return renovada, err
	}

	// Nada renovado: a conversa não existe, ou a posse não é do ator.
	atual, err := lerConversa(p.Pool.QueryRow(ctx, `select `+colunasDaConversa+` from conversa where id = $1`, id))
	if err != nil {
		return Conversa{}, err
	}
	if atual.DonoID == nil {
		return Conversa{}, ErrSemPosse
	}
	return Conversa{}, posseDeOutro(ctx, p.Pool, *atual.DonoID)
}

// LiberarConversa devolve a conversa do ator à fila. O início da espera fica o que era: a fila
// é por tempo de espera, e assumir e soltar não manda ninguém para o fim dela. A conversa que
// veio do app não tinha espera, e passa a esperar agora.
func (p *Postgres) LiberarConversa(ctx context.Context, id string, autor AuditEvent) (Conversa, error) {
	tx, err := p.Pool.Begin(ctx)
	if err != nil {
		return Conversa{}, fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	atual, err := lerConversa(tx.QueryRow(ctx, `select `+colunasDaConversa+` from conversa where id = $1 for update`, id))
	if err != nil {
		return Conversa{}, err
	}
	if atual.DonoID == nil {
		return Conversa{}, ErrSemPosse
	}
	if *atual.DonoID != autor.AtorID {
		return Conversa{}, posseDeOutro(ctx, tx, *atual.DonoID)
	}

	liberada, err := lerConversa(tx.QueryRow(ctx, `
		update conversa
		set estado = $2, dono_id = null, posse_expira_em = null,
		    aguardando_desde = coalesce(aguardando_desde, now()), updated_at = now()
		where id = $1
		returning `+colunasDaConversa, id, estadoAguardandoHumano))
	if err != nil {
		return Conversa{}, fmt.Errorf("liberar a conversa: %w", err)
	}
	if err := registrarAuditoria(ctx, tx, AuditEvent{
		AtorID: autor.AtorID, Acao: ActionConversationReleased, Alvo: id, RequestID: autor.RequestID,
	}); err != nil {
		return Conversa{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return Conversa{}, fmt.Errorf("commit: %w", err)
	}
	return liberada, nil
}

// ExpirarPosses devolve à fila as conversas cuja posse venceu sem heartbeat, e grava cada
// expiração na mesma transação. `skip locked` deixa de fora a conversa que alguém está
// assumindo, renovando ou liberando agora: a próxima varredura a vê. Devolve quantas expirou.
func (p *Postgres) ExpirarPosses(ctx context.Context) (int, error) {
	tx, err := p.Pool.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	rows, err := tx.Query(ctx, `
		with vencidas as (
			select id, dono_id from conversa
			where dono_id is not null and posse_expira_em <= now()
			for update skip locked
		)
		update conversa c
		set estado = $1, dono_id = null, posse_expira_em = null,
		    aguardando_desde = coalesce(c.aguardando_desde, now()), updated_at = now()
		from vencidas v
		where c.id = v.id
		returning c.id, v.dono_id`, estadoAguardandoHumano)
	if err != nil {
		return 0, fmt.Errorf("expirar posses: %w", err)
	}
	type expirada struct{ conversa, dono string }
	var expiradas []expirada
	for rows.Next() {
		var e expirada
		if err := rows.Scan(&e.conversa, &e.dono); err != nil {
			rows.Close()
			return 0, fmt.Errorf("ler posse expirada: %w", err)
		}
		expiradas = append(expiradas, e)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, fmt.Errorf("expirar posses: %w", err)
	}

	for _, e := range expiradas {
		if err := registrarAuditoria(ctx, tx, AuditEvent{
			Acao: ActionConversationClaimExpired, Alvo: e.conversa, Motivo: e.dono,
		}); err != nil {
			return 0, err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("commit: %w", err)
	}
	return len(expiradas), nil
}

// posseDeOutro monta o erro com o e-mail do dono: é o que a tela mostra a quem não conseguiu.
func posseDeOutro(ctx context.Context, q consultor, donoID string) error {
	var email string
	if err := q.QueryRow(ctx, `select email from app_user where id = $1`, donoID).Scan(&email); err != nil {
		return fmt.Errorf("achar o dono da conversa: %w", err)
	}
	return &PosseDeOutro{DonoID: donoID, DonoEmail: email}
}

// consultor é o que o pool e a transação têm em comum para ler uma linha.
type consultor interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}
