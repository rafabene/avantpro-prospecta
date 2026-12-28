package store

import (
	"context"
	"fmt"
	"sort"
	"time"
)

// SLADeAtendimento é o prazo para um humano assumir a conversa em horário comercial (ADR-005):
// 20 minutos, **constante na v0.1** — a escola ainda não configura. O relógio que ele mede só
// corre em horário de atendimento, e quem o mede é EsperaUtil; o #85 compara este prazo com a
// espera útil para abrir a pendência.
const SLADeAtendimento = 20 * time.Minute

// Faixa é uma janela de atendimento num dia da semana, no relógio da escola. Inicio e Fim são
// minutos desde a meia-noite (0 a 1440): `8*60` é 08:00, e 1440 é a meia-noite seguinte. Fim é
// **exclusivo** — às 18:00 a escola já fechou.
type Faixa struct {
	DiaDaSemana time.Weekday
	Inicio      int
	Fim         int
}

// Horario é o **único ponto** que responde "está aberto?" e o relógio útil do SLA (ADR-005,
// ADR-008). Guarda as faixas e o fuso da escola (`SCHOOL_TIMEZONE`); os métodos recebem o instante
// de fora, e é isso que torna o relógio injetável — o teste controla o tempo sem sleep. Dia sem
// faixa é dia fechado.
type Horario struct {
	faixas []Faixa
	loc    *time.Location
}

// NovoHorario monta o horário do fuso da escola e das faixas dadas. O fuso é obrigatório: a
// resposta "está aberto?" depende dele, e nunca do fuso da máquina. Sem faixa, o horário existe e
// está sempre fechado — que é o honesto: horário vazio não é "aberto 24h".
func NovoHorario(loc *time.Location, faixas []Faixa) *Horario {
	ordenadas := append([]Faixa(nil), faixas...)
	sort.SliceStable(ordenadas, func(i, j int) bool {
		if ordenadas[i].DiaDaSemana != ordenadas[j].DiaDaSemana {
			return ordenadas[i].DiaDaSemana < ordenadas[j].DiaDaSemana
		}
		return ordenadas[i].Inicio < ordenadas[j].Inicio
	})
	return &Horario{faixas: ordenadas, loc: loc}
}

// EstaAberto diz se `agora` cai em alguma faixa de atendimento. O corte é no fuso da escola:
// `agora` é um instante, e quem o projeta no relógio local é `In(loc)`.
func (h *Horario) EstaAberto(agora time.Time) bool {
	local := agora.In(h.loc)
	minuto := local.Hour()*60 + local.Minute()
	for _, f := range h.faixas {
		if f.DiaDaSemana == local.Weekday() && minuto >= f.Inicio && minuto < f.Fim {
			return true
		}
	}
	return false
}

// EsperaUtil devolve quanto de `inicio` até `agora` caiu em horário de atendimento — o relógio do
// SLA, que só corre em horário comercial (ADR-005). Fora do expediente ele **não anda**: quem
// entrou às 22h só começa a contar na abertura seguinte, a madrugada não conta, e o almoço
// congela a espera e a devolve depois. `inicio` e `agora` são instantes; a conta é feita dia a dia
// no fuso da escola. Espera que terminou antes de começar vale zero.
func (h *Horario) EsperaUtil(inicio, agora time.Time) time.Duration {
	deLoc := inicio.In(h.loc)
	emLoc := agora.In(h.loc)
	if !emLoc.After(deLoc) {
		return 0
	}

	var total time.Duration
	// Dia a dia, no fuso da escola: cada faixa vira um intervalo real [abre, fecha), e o que
	// interessa é a sobreposição com [deLoc, emLoc]. Montar o instante com o relógio local é o que
	// faz o horário de verão sair certo — no dia do salto, o expediente tem uma hora a menos.
	dia := time.Date(deLoc.Year(), deLoc.Month(), deLoc.Day(), 0, 0, 0, 0, h.loc)
	for !dia.After(emLoc) {
		for _, f := range h.faixas {
			if f.DiaDaSemana != dia.Weekday() {
				continue
			}
			// Fim 1440 vira `time.Date(..., 24, 0, ...)`, que normaliza para a meia-noite seguinte.
			abre := time.Date(dia.Year(), dia.Month(), dia.Day(), f.Inicio/60, f.Inicio%60, 0, 0, h.loc)
			fecha := time.Date(dia.Year(), dia.Month(), dia.Day(), f.Fim/60, f.Fim%60, 0, 0, h.loc)
			if abre.Before(deLoc) {
				abre = deLoc
			}
			if fecha.After(emLoc) {
				fecha = emLoc
			}
			if fecha.After(abre) {
				total += fecha.Sub(abre)
			}
		}
		dia = dia.AddDate(0, 0, 1)
	}
	return total
}

// SLAEstourando diz se a conversa já passou do SLA de atendimento (ADR-005): só a conversa **na
// fila** tem SLA a estourar, e o que o mede é a espera útil — o relógio que congela fora do
// expediente e no almoço. Fora da fila nunca estoura: a conversa com o bot não espera por humano, e
// a que alguém assumiu não está esperando.
//
// É a **única** definição da condição: a varredura do alerta (#86) e o destaque da inbox chamam
// esta função, cada uma com o seu `agora`. Comparar `aguardando_desde` com o relógio de parede no
// navegador daria outro resultado — o fuso, o almoço e o fim de semana não cabem ali.
func (h *Horario) SLAEstourando(estado string, aguardandoDesde *time.Time, agora time.Time) bool {
	if estado != estadoAguardandoHumano || aguardandoDesde == nil {
		return false
	}
	return h.EsperaUtil(*aguardandoDesde, agora) > SLADeAtendimento
}

// HorarioDeAtendimento lê as faixas do banco e monta o horário no fuso da escola. O fuso não mora
// na tabela: é configuração de quem lê (`SCHOOL_TIMEZONE`), e mudá-lo muda a resposta sem migração.
func (p *Postgres) HorarioDeAtendimento(ctx context.Context, loc *time.Location) (*Horario, error) {
	rows, err := p.Pool.Query(ctx, `
		select dia_da_semana, inicio, fim
		from horario_atendimento
		order by dia_da_semana, inicio`)
	if err != nil {
		return nil, fmt.Errorf("listar horário de atendimento: %w", err)
	}
	defer rows.Close()

	var faixas []Faixa
	for rows.Next() {
		var dia, inicio, fim int
		if err := rows.Scan(&dia, &inicio, &fim); err != nil {
			return nil, fmt.Errorf("ler faixa de atendimento: %w", err)
		}
		faixas = append(faixas, Faixa{DiaDaSemana: time.Weekday(dia), Inicio: inicio, Fim: fim})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listar horário de atendimento: %w", err)
	}
	return NovoHorario(loc, faixas), nil
}
