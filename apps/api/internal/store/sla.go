package store

import (
	"context"
	"fmt"
	"time"
)

// AlertarSLAs avisa **uma vez** cada conversa na fila que cruzou o SLA de atendimento (F0.7): a
// espera útil passou do SLA da política da escola (#228), lido a cada rodada. Devolve quantas
// alertou.
//
// A conta roda no Go, com o EsperaUtil, e não no SQL: o relógio útil depende do horário, do fuso e
// do almoço, e reimplementá-lo em SQL seria uma segunda verdade sobre o mesmo SLA. O SQL só afunila
// as **candidatas** — na fila, sem alerta ainda, e com espera de **parede** acima do SLA, condição
// necessária porque a útil nunca é maior que a de parede. É a mesma forma da pendência do #85, e a
// mesma definição de SLA.
//
// O `for update skip locked` é o claim: com mais de uma instância varrendo, a linha vai para uma só.
// Gravar `sla_alertado_em` na mesma transação do evento é o que garante "um evento por conversa": a
// conversa alertada sai do alcance da varredura seguinte, e o aviso não vira metralhadora.
func (p *Postgres) AlertarSLAs(ctx context.Context, loc *time.Location, agora time.Time) (int, error) {
	politica, err := p.PoliticaDeAtendimento(ctx, loc)
	if err != nil {
		return 0, err
	}

	tx, err := p.Pool.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	rows, err := tx.Query(ctx, `
		select id, aguardando_desde from conversa
		where estado = $2
		  and aguardando_desde is not null
		  and sla_alertado_em is null
		  and aguardando_desde <= $1
		for update skip locked`, agora.Add(-politica.SLA), estadoAguardandoHumano)
	if err != nil {
		return 0, fmt.Errorf("buscar conversas no SLA: %w", err)
	}
	type candidata struct {
		id    string
		desde time.Time
	}
	var candidatas []candidata
	for rows.Next() {
		var c candidata
		if err := rows.Scan(&c.id, &c.desde); err != nil {
			rows.Close()
			return 0, fmt.Errorf("ler candidata ao alerta de SLA: %w", err)
		}
		candidatas = append(candidatas, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, fmt.Errorf("buscar conversas no SLA: %w", err)
	}

	var avisos eventos
	alertadas := 0
	for _, c := range candidatas {
		if !politica.SLAEstourando(estadoAguardandoHumano, &c.desde, agora) {
			continue
		}
		if _, err := tx.Exec(ctx, `
			update conversa set sla_alertado_em = $2, updated_at = now() where id = $1`, c.id, agora); err != nil {
			return 0, fmt.Errorf("marcar o alerta de SLA: %w", err)
		}
		avisos.add(EventoConversaSLAEstourando, c.id)
		alertadas++
	}
	if err := registrarEventos(ctx, tx, avisos); err != nil {
		return 0, err
	}

	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("commit: %w", err)
	}
	return alertadas, nil
}
