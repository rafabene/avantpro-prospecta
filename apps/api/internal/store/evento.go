package store

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// Tipos de evento de tempo real (ADR-006). O id que vai junto normalmente é o da conversa: o
// cliente busca a conversa e a thread, e o evento não carrega dado de pessoa. O evento de
// auditoria é a exceção: a trilha não tem conversa, e quem o recebe recarrega a lista.
const (
	// EventoConversaMensagem é mensagem nova na thread — recebida, enviada, eco do app — ou
	// mudança numa que já estava lá: status de entrega, edição, exclusão, reação.
	EventoConversaMensagem = "conversa.mensagem"
	// EventoConversaPosse é a posse que mudou de mãos: assumir, liberar, expirar. O heartbeat
	// só estende o prazo e não gera evento.
	EventoConversaPosse = "conversa.posse"
	// EventoConversaEncerrada é a conversa que o dono encerrou.
	EventoConversaEncerrada = "conversa.encerrada"
	// EventoConversaSLAEstourando é o aviso de que a conversa na fila cruzou o SLA de atendimento
	// (F0.7): a espera útil passou de 20 minutos. Sai **uma vez por conversa** — quem garante é o
	// `sla_alertado_em` da varredura —, e é do **admin**: o estouro é alerta do administrativo, e
	// o atendente continua vendo a conversa na fila de sempre. Carrega o `conversa_id`.
	EventoConversaSLAEstourando = "conversa.sla_estourando"
	// EventoAuditoriaRegistro é uma linha nova na trilha (#209). É do **admin** — a trilha é
	// leitura dele (ADR-018) —, e o `conversa_id` vai nulo: o evento é da trilha, não de uma
	// conversa.
	EventoAuditoriaRegistro = "auditoria.registro"
	// EventoRecarregar é o aviso de que o `Last-Event-ID` do cliente é anterior ao que a retenção
	// ainda guarda: o que ele não viu já foi apagado, e a resposta honesta é recarregar tudo, não
	// entregar só o que sobrou como se nada tivesse se perdido. Não é uma linha da tabela — é um
	// aviso do próprio stream —, e por isso não carrega `conversa_id`.
	EventoRecarregar = "evento.recarregar"
)

// canalDeEventos é o canal do LISTEN/NOTIFY que acorda quem transmite o SSE.
const canalDeEventos = "evento"

// Evento é uma linha da tabela de eventos de tempo real. ConversaID é nulo no evento de
// auditoria, que não é de conversa nenhuma.
type Evento struct {
	ID         int64
	Tipo       string
	ConversaID *string
}

type eventoPendente struct{ tipo, conversaID string }

// eventos junta o que a transação vai avisar, sem repetir: três mensagens na mesma conversa são
// um aviso só, e o cliente busca a thread inteira de qualquer forma.
type eventos []eventoPendente

func (e *eventos) add(tipo, conversaID string) {
	for _, p := range *e {
		if p.tipo == tipo && p.conversaID == conversaID {
			return
		}
	}
	*e = append(*e, eventoPendente{tipo: tipo, conversaID: conversaID})
}

// registrarEventos grava os eventos e avisa quem escuta. Chame **por último**, logo antes do
// commit: o advisory lock serializa os escritores até o commit, e é isso que faz a ordem dos ids
// ser a ordem em que ficam visíveis — sem ele, o id 7 poderia aparecer depois de o leitor já ter
// passado do 8. Por último também porque o lock tomado antes de travar linha de conversa abriria
// espaço para deadlock com quem trava a linha e depois pede o lock.
//
// A auditoria foge à regra: ela grava o próprio evento na mesma transação do ato (ver
// registrarAuditoria), e o lock é o mesmo — reentrante —, então continua tudo sob um dono só. O
// que importa é que o lock não seja tomado **antes** de travar linha de conversa.
func registrarEventos(ctx context.Context, tx pgx.Tx, pendentes eventos) error {
	if len(pendentes) == 0 {
		return nil
	}
	if _, err := tx.Exec(ctx, `select pg_advisory_xact_lock(hashtextextended('evento', 0))`); err != nil {
		return fmt.Errorf("travar a ordem dos eventos: %w", err)
	}
	for _, p := range pendentes {
		// Conversa vazia é o evento que não é de conversa (auditoria): vai nulo.
		var conversa any
		if p.conversaID != "" {
			conversa = p.conversaID
		}
		if _, err := tx.Exec(ctx, `insert into evento (tipo, conversa_id) values ($1, $2)`, p.tipo, conversa); err != nil {
			return fmt.Errorf("registrar evento: %w", err)
		}
	}
	// O NOTIFY só sai no commit: quem acorda já enxerga as linhas.
	if _, err := tx.Exec(ctx, `select pg_notify($1, '')`, canalDeEventos); err != nil {
		return fmt.Errorf("avisar evento: %w", err)
	}
	return nil
}

// registrarEvento é o atalho para a transação que avisa uma coisa só.
func registrarEvento(ctx context.Context, tx pgx.Tx, tipo, conversaID string) error {
	return registrarEventos(ctx, tx, eventos{{tipo: tipo, conversaID: conversaID}})
}

// UltimoEvento é o id do evento mais recente, ou zero sem nenhum: é de onde parte quem conecta
// sem `Last-Event-ID`.
func (p *Postgres) UltimoEvento(ctx context.Context) (int64, error) {
	var id int64
	if err := p.Pool.QueryRow(ctx, `select coalesce(max(id), 0) from evento`).Scan(&id); err != nil {
		return 0, fmt.Errorf("ler o último evento: %w", err)
	}
	return id, nil
}

// MenorEvento é o id do evento mais antigo, ou zero sem nenhum: é o piso do que a retenção ainda
// guarda, e o que decide se o `Last-Event-ID` do cliente caiu no buraco do que já foi apagado.
func (p *Postgres) MenorEvento(ctx context.Context) (int64, error) {
	var id int64
	if err := p.Pool.QueryRow(ctx, `select coalesce(min(id), 0) from evento`).Scan(&id); err != nil {
		return 0, fmt.Errorf("ler o menor evento: %w", err)
	}
	return id, nil
}

// LimparEventos apaga os eventos mais antigos que a retenção e devolve quantos apagou. O corte usa
// o relógio do banco (`now()`), o mesmo que carimba `created_at`, para não depender do relógio do
// processo; a varredura que já existe é quem chama, espaçada — não é processo novo.
func (p *Postgres) LimparEventos(ctx context.Context, retencao time.Duration) (int, error) {
	tag, err := p.Pool.Exec(ctx,
		`delete from evento where created_at < now() - make_interval(secs => $1)`, retencao.Seconds())
	if err != nil {
		return 0, fmt.Errorf("limpar eventos: %w", err)
	}
	return int(tag.RowsAffected()), nil
}

// EventosDepois devolve, em ordem, até `limite` eventos com id maior que `depois`.
func (p *Postgres) EventosDepois(ctx context.Context, depois int64, limite int) ([]Evento, error) {
	rows, err := p.Pool.Query(ctx, `
		select id, tipo, conversa_id from evento where id > $1 order by id limit $2`, depois, limite)
	if err != nil {
		return nil, fmt.Errorf("listar eventos: %w", err)
	}
	defer rows.Close()

	var lidos []Evento
	for rows.Next() {
		var e Evento
		if err := rows.Scan(&e.ID, &e.Tipo, &e.ConversaID); err != nil {
			return nil, fmt.Errorf("ler evento: %w", err)
		}
		lidos = append(lidos, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listar eventos: %w", err)
	}
	return lidos, nil
}

// OuvirEventos prende uma conexão do pool no LISTEN e chama `avisar` a cada evento gravado, por
// qualquer instância. Volta com erro quando a conexão cai, e com nil quando o contexto acaba;
// quem chama decide quando tentar de novo.
func (p *Postgres) OuvirEventos(ctx context.Context, avisar func()) error {
	doPool, err := p.Pool.Acquire(ctx)
	if err != nil {
		return fmt.Errorf("conexão para o LISTEN: %w", err)
	}
	// A conexão que escutou não volta ao pool: o próximo dono herdaria o LISTEN.
	conn := doPool.Hijack()
	defer func() { _ = conn.Close(context.WithoutCancel(ctx)) }()

	if _, err := conn.Exec(ctx, "listen "+canalDeEventos); err != nil {
		return fmt.Errorf("listen: %w", err)
	}
	// O que foi gravado enquanto ninguém escutava: quem transmite confere o banco ao acordar.
	avisar()
	for {
		if _, err := conn.WaitForNotification(ctx); err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return fmt.Errorf("esperar evento: %w", err)
		}
		avisar()
	}
}
