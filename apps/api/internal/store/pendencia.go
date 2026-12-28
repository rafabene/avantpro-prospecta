package store

import (
	"context"
	"fmt"
	"time"
)

// TipoSLAEstourando é o tipo da v0.1 do F0.7: a conversa na fila cuja espera útil passou do SLA
// de atendimento. Os outros sete tipos do épico entram como constante ao lado, e valor novo no
// contrato — a rota não muda.
const TipoSLAEstourando = "sla_estourando"

// Pendencia é o que o sistema espera de alguém, **derivado** de uma condição que já existe. Não
// há tabela: criá-la seria transformar pendência em tarefa, o que o F0.7 proíbe. Ela nasce de um
// evento que já existe e some quando a condição deixa de valer, sem que quem resolve "feche item".
type Pendencia struct {
	// Conversa é o recurso que resolve a pendência: assumi-la a tira da lista, sem ação extra.
	Conversa Conversa
	// Tipo diz o que a pendência é (F0.7); na v0.1 só TipoSLAEstourando.
	Tipo string
	// EsperaUtil é quanto a conversa esperou em horário de atendimento (ADR-005): a gravidade e a
	// ordem na v0.1.
	EsperaUtil time.Duration
}

// PosicaoNaFila é a chave da ordem das pendências: o início da espera e o id, que desempata duas
// conversas entradas no mesmo instante. É o par do cursor — `aguardando_desde` não muda enquanto a
// conversa espera, então a página não pula nem repete linha.
type PosicaoNaFila struct {
	AguardandoDesde time.Time
	ID              string
}

// PendenciaFiltro recorta a lista derivada. `Apos` é o cursor da página — a página começa depois
// dele —, e `Agora` é o instante do cálculo, injetado para o teste controlar o relógio sem sleep.
type PendenciaFiltro struct {
	Limit int
	Apos  *PosicaoNaFila
	Agora time.Time
}

// ListarPendencias devolve o que o sistema espera de alguém: a página, o total do filtro e o
// cursor da próxima — nulo na última.
//
// A conta roda no Go, e não no SQL: a espera útil só anda em horário de atendimento, e é o
// EsperaUtil do #84 que conhece esse relógio. Reimplementá-lo em SQL seria uma segunda verdade
// sobre o mesmo SLA. O SQL traz as **candidatas** — conversas na fila cuja espera de **parede** já
// passou do SLA —, que é condição necessária: a espera útil nunca é maior que a de parede. A
// derivação então filtra pela útil e ordena; a ordem por `aguardando_desde` já é a da maior espera
// útil primeiro, porque quem entrou antes esperou ao menos tanto quanto quem entrou depois (a útil
// é monótona na chegada).
//
// O custo: a consulta traz a fila que espera há mais de 20 min de parede e, no pior caso — depois
// de um fim de semana fechado, com o relógio útil parado —, isso é a fila inteira. Na v0.1 é uma
// escola-piloto: dezenas. Não há teto porque cortar a fila mais antiga esconderia exatamente a
// pendência que a tela existe para mostrar.
func (p *Postgres) ListarPendencias(ctx context.Context, f PendenciaFiltro, loc *time.Location) ([]Pendencia, int, *PosicaoNaFila, error) {
	horario, err := p.HorarioDeAtendimento(ctx, loc)
	if err != nil {
		return nil, 0, nil, err
	}

	// A candidata: na fila, com espera, e com espera de parede acima do SLA — o que a útil pode
	// alcançar. A ordem é a da chave (aguardando_desde, id), que já é a ordem final.
	rows, err := p.Pool.Query(ctx, consultaDaConversa+`
		where c.estado = 'aguardando_humano'
		  and c.aguardando_desde is not null
		  and c.aguardando_desde <= $1
		order by c.aguardando_desde, c.id`, f.Agora.Add(-SLADeAtendimento))
	if err != nil {
		return nil, 0, nil, fmt.Errorf("listar candidatas a pendência: %w", err)
	}
	defer rows.Close()

	var pendencias []Pendencia
	for rows.Next() {
		c, err := lerConversa(rows)
		if err != nil {
			return nil, 0, nil, fmt.Errorf("ler conversa candidata: %w", err)
		}
		if c.AguardandoDesde == nil {
			continue
		}
		espera := horario.EsperaUtil(*c.AguardandoDesde, f.Agora)
		if espera <= SLADeAtendimento {
			continue
		}
		pendencias = append(pendencias, Pendencia{Conversa: c, Tipo: TipoSLAEstourando, EsperaUtil: espera})
	}
	if err := rows.Err(); err != nil {
		return nil, 0, nil, fmt.Errorf("ler candidatas a pendência: %w", err)
	}

	total := len(pendencias)

	if f.Apos != nil {
		pendencias = depoisDaPosicao(pendencias, *f.Apos)
	}
	var proximo *PosicaoNaFila
	if f.Limit > 0 && len(pendencias) > f.Limit {
		pendencias = pendencias[:f.Limit]
		ultima := pendencias[len(pendencias)-1].Conversa
		proximo = &PosicaoNaFila{AguardandoDesde: *ultima.AguardandoDesde, ID: ultima.ID}
	}
	return pendencias, total, proximo, nil
}

// depoisDaPosicao corta o que já foi lido: a chave é (aguardando_desde, id), na mesma ordem do
// `order by`. A comparação é pela chave, e não pela presença do item: a conversa que era o cursor
// pode ter saído da lista (assumida), e ainda assim a página seguinte continua certa.
func depoisDaPosicao(pendencias []Pendencia, apos PosicaoNaFila) []Pendencia {
	for i, p := range pendencias {
		quando := *p.Conversa.AguardandoDesde
		if quando.After(apos.AguardandoDesde) || (quando.Equal(apos.AguardandoDesde) && p.Conversa.ID > apos.ID) {
			return pendencias[i:]
		}
	}
	return nil
}
