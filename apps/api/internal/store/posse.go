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
	ActionConversationClosed   = "conversation_closed"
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

// ContatoDaConversa é quem está do outro lado: o nome para a tela e o endereço para o canal.
type ContatoDaConversa struct {
	ID       string
	Nome     string
	Telefone *string
	BSUID    *string
}

// Conversa é o recurso da inbox: o contato, o estado, a posse e o início da espera.
type Conversa struct {
	ID        string
	ContatoID string
	Contato   ContatoDaConversa
	Estado    string
	DonoID    *string
	// DonoEmail é o e-mail de quem tem a posse, para a tela nomear sem outra consulta.
	DonoEmail       *string
	PosseExpiraEm   *time.Time
	AguardandoDesde *time.Time
	// UltimaMensagemRecebidaEm abre a janela de 24h: é o fallback quando o canal não responde.
	UltimaMensagemRecebidaEm *time.Time
	// SLAEstourando é derivado, não uma coluna: a conversa na fila cuja espera útil passou do SLA
	// (F0.7). Quem o calcula é a leitura — a lista da inbox, com o relógio útil —, para a tela não
	// repetir a regra do horário. Fora da leitura da fila ele fica falso.
	SLAEstourando bool
}

const consultaDaConversa = `
	select c.id, c.contato_id, k.nome, k.telefone, k.bsuid, c.estado, c.dono_id, u.email,
	       c.posse_expira_em, c.aguardando_desde, c.ultima_mensagem_recebida_em
	from conversa c
	join contato k on k.id = c.contato_id
	left join app_user u on u.id = c.dono_id`

func lerConversa(row pgx.Row) (Conversa, error) {
	var c Conversa
	err := row.Scan(&c.ID, &c.ContatoID, &c.Contato.Nome, &c.Contato.Telefone, &c.Contato.BSUID, &c.Estado,
		&c.DonoID, &c.DonoEmail, &c.PosseExpiraEm, &c.AguardandoDesde, &c.UltimaMensagemRecebidaEm)
	if errors.Is(err, pgx.ErrNoRows) {
		return Conversa{}, ErrNotFound
	}
	c.Contato.ID = c.ContatoID
	return c, err
}

// conversaPorID lê a conversa; com `travar`, trava a linha dela até o fim da transação.
func conversaPorID(ctx context.Context, q consultor, id string, travar bool) (Conversa, error) {
	consulta := consultaDaConversa + ` where c.id = $1`
	if travar {
		consulta += ` for update of c`
	}
	return lerConversa(q.QueryRow(ctx, consulta, id))
}

// Conversa devolve a conversa pelo id, ou ErrNotFound.
func (p *Postgres) Conversa(ctx context.Context, id string) (Conversa, error) {
	return conversaPorID(ctx, p.Pool, id, false)
}

// ConversaFiltro recorta a fila. Estado vazio é a inbox aberta: tudo menos as encerradas.
type ConversaFiltro struct {
	Estado string
	Limit  int
	Offset int
	// Fuso e Agora pedem o `SLAEstourando` derivado da lista (F0.7): sem eles a lista sai como
	// sempre saiu, sem o destaque, e quem não é a inbox fica fora da regra do relógio útil. Agora é
	// injetável para o teste controlar o tempo sem sleep.
	Fuso  *time.Location
	Agora time.Time
}

// ListarConversas devolve a página e o total. A fila vem primeiro, de quem espera há mais tempo:
// a ordem é pelo início da espera, que mensagem nova não muda, e não pela chegada da última
// mensagem — senão quem insiste passaria na frente de quem espera calado. O resto vem depois,
// da última mensagem recebida mais recente. O id desempata, para a página ser estável.
//
// Com `Fuso` e `Agora` no filtro, cada conversa sai com o `SLAEstourando` já derivado (F0.7): a
// lista da inbox carrega o fato, e a tela nunca recalcula o relógio útil.
func (p *Postgres) ListarConversas(ctx context.Context, f ConversaFiltro) ([]Conversa, int, error) {
	onde := ` where c.estado <> 'encerrada'`
	var args []any
	if f.Estado != "" {
		args = append(args, f.Estado)
		onde = fmt.Sprintf(` where c.estado = $%d`, len(args))
	}

	var total int
	if err := p.Pool.QueryRow(ctx, `select count(*) from conversa c`+onde, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("contar conversas: %w", err)
	}

	consulta := consultaDaConversa + onde + fmt.Sprintf(`
		order by
			case when c.estado = 'aguardando_humano' then c.aguardando_desde end asc nulls last,
			c.ultima_mensagem_recebida_em desc nulls last,
			c.id
		limit $%d offset $%d`, len(args)+1, len(args)+2)
	args = append(args, f.Limit, f.Offset)

	rows, err := p.Pool.Query(ctx, consulta, args...)
	if err != nil {
		return nil, 0, fmt.Errorf("listar conversas: %w", err)
	}
	defer rows.Close()
	conversas := make([]Conversa, 0, f.Limit)
	for rows.Next() {
		c, err := lerConversa(rows)
		if err != nil {
			return nil, 0, fmt.Errorf("ler conversa: %w", err)
		}
		conversas = append(conversas, c)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("listar conversas: %w", err)
	}

	// O SLA estourado é derivado da mesma regra da varredura: uma definição só, na política (o SLA
	// agora é dado, e não constante).
	if f.Fuso != nil && !f.Agora.IsZero() {
		politica, err := p.PoliticaDeAtendimento(ctx, f.Fuso)
		if err != nil {
			return nil, 0, err
		}
		for i := range conversas {
			conversas[i].SLAEstourando = politica.SLAEstourando(conversas[i].Estado, conversas[i].AguardandoDesde, f.Agora)
		}
	}
	return conversas, total, nil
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

	atual, err := conversaPorID(ctx, tx, id, true)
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

	if _, err := tx.Exec(ctx, `
		update conversa
		set estado = $2, dono_id = $3, posse_expira_em = now() + make_interval(secs => $4), updated_at = now()
		where id = $1`, id, estadoHumano, autor.AtorID, ttl.Seconds()); err != nil {
		return Conversa{}, fmt.Errorf("assumir a conversa: %w", err)
	}
	assumida, err := conversaPorID(ctx, tx, id, false)
	if err != nil {
		return Conversa{}, err
	}

	if atual.DonoID == nil {
		if err := registrarAuditoria(ctx, tx, AuditEvent{
			AtorID: autor.AtorID, Acao: ActionConversationClaimed, Alvo: id, RequestID: autor.RequestID,
		}); err != nil {
			return Conversa{}, err
		}
		if err := registrarEvento(ctx, tx, EventoConversaPosse, id); err != nil {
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
	tx, err := p.Pool.Begin(ctx)
	if err != nil {
		return Conversa{}, fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	tag, err := tx.Exec(ctx, `
		update conversa
		set posse_expira_em = now() + make_interval(secs => $3), updated_at = now()
		where id = $1 and dono_id = $2`, id, atorID, ttl.Seconds())
	if err != nil {
		return Conversa{}, fmt.Errorf("renovar a posse: %w", err)
	}
	atual, err := conversaPorID(ctx, tx, id, false)
	if err != nil {
		return Conversa{}, err
	}
	if tag.RowsAffected() == 0 {
		// Nada renovado: a posse não é do ator.
		if atual.DonoID == nil {
			return Conversa{}, ErrSemPosse
		}
		return Conversa{}, posseDeOutro(ctx, tx, *atual.DonoID)
	}
	if err := tx.Commit(ctx); err != nil {
		return Conversa{}, fmt.Errorf("commit: %w", err)
	}
	return atual, nil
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

	atual, err := conversaPorID(ctx, tx, id, true)
	if err != nil {
		return Conversa{}, err
	}
	if atual.DonoID == nil {
		return Conversa{}, ErrSemPosse
	}
	if *atual.DonoID != autor.AtorID {
		return Conversa{}, posseDeOutro(ctx, tx, *atual.DonoID)
	}

	if _, err := tx.Exec(ctx, `
		update conversa
		set estado = $2, dono_id = null, posse_expira_em = null,
		    aguardando_desde = coalesce(aguardando_desde, now()), updated_at = now()
		where id = $1`, id, estadoAguardandoHumano); err != nil {
		return Conversa{}, fmt.Errorf("liberar a conversa: %w", err)
	}
	liberada, err := conversaPorID(ctx, tx, id, false)
	if err != nil {
		return Conversa{}, err
	}
	if err := registrarAuditoria(ctx, tx, AuditEvent{
		AtorID: autor.AtorID, Acao: ActionConversationReleased, Alvo: id, RequestID: autor.RequestID,
	}); err != nil {
		return Conversa{}, err
	}
	if err := registrarEvento(ctx, tx, EventoConversaPosse, id); err != nil {
		return Conversa{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return Conversa{}, fmt.Errorf("commit: %w", err)
	}
	return liberada, nil
}

// EncerrarConversa fecha a conversa que o dono resolveu. Nada é apagado: as mensagens ficam, e a
// conversa encerrada sai da fila e da inbox aberta. A próxima mensagem do contato abre outra,
// porque o índice de conversa aberta por contato não conta a encerrada.
func (p *Postgres) EncerrarConversa(ctx context.Context, id string, autor AuditEvent) (Conversa, error) {
	tx, err := p.Pool.Begin(ctx)
	if err != nil {
		return Conversa{}, fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	atual, err := conversaPorID(ctx, tx, id, true)
	if err != nil {
		return Conversa{}, err
	}
	if err := exigirPosse(ctx, tx, atual, autor.AtorID); err != nil {
		return Conversa{}, err
	}

	if _, err := tx.Exec(ctx, `
		update conversa
		set estado = $2, dono_id = null, posse_expira_em = null, aguardando_desde = null,
		    updated_at = now()
		where id = $1`, id, estadoEncerrada); err != nil {
		return Conversa{}, fmt.Errorf("encerrar a conversa: %w", err)
	}
	encerrada, err := conversaPorID(ctx, tx, id, false)
	if err != nil {
		return Conversa{}, err
	}
	if err := registrarAuditoria(ctx, tx, AuditEvent{
		AtorID: autor.AtorID, Acao: ActionConversationClosed, Alvo: id, RequestID: autor.RequestID,
	}); err != nil {
		return Conversa{}, err
	}
	if err := registrarEvento(ctx, tx, EventoConversaEncerrada, id); err != nil {
		return Conversa{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return Conversa{}, fmt.Errorf("commit: %w", err)
	}
	return encerrada, nil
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

	var avisos eventos
	for _, e := range expiradas {
		if err := registrarAuditoria(ctx, tx, AuditEvent{
			Acao: ActionConversationClaimExpired, Alvo: e.conversa, Motivo: e.dono,
		}); err != nil {
			return 0, err
		}
		avisos.add(EventoConversaPosse, e.conversa)
	}
	if err := registrarEventos(ctx, tx, avisos); err != nil {
		return 0, err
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
