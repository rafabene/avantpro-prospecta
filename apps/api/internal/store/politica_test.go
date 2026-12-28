package store

import (
	"testing"
	"time"
)

// segundaAFaixa devolve uma faixa no dia pedido, em minutos — o formato do banco.
func faixa(dia time.Weekday, inicioHora, inicioMin, fimHora, fimMin int) Faixa {
	return Faixa{DiaDaSemana: dia, Inicio: inicioHora*60 + inicioMin, Fim: fimHora*60 + fimMin}
}

func TestValidarPoliticaDeAtendimentoAceitaExpedienteValido(t *testing.T) {
	casos := map[string][]Faixa{
		"duas faixas no mesmo dia (o almoço)": {
			faixa(time.Monday, 8, 0, 11, 0),
			faixa(time.Monday, 16, 0, 20, 0),
		},
		"faixas que se encostam não se sobrepõem (fim exclusivo)": {
			faixa(time.Tuesday, 8, 0, 12, 0),
			faixa(time.Tuesday, 12, 0, 18, 0),
		},
		"o mesmo horário em dias diferentes": {
			faixa(time.Monday, 9, 0, 12, 0),
			faixa(time.Wednesday, 9, 0, 12, 0),
		},
		"faixa que termina à meia-noite (1440)": {
			faixa(time.Friday, 20, 0, 23, 59),
		},
		"nenhuma faixa (escola fechada)": {},
	}
	for nome, faixas := range casos {
		t.Run(nome, func(t *testing.T) {
			if violacoes := ValidarPoliticaDeAtendimento(faixas); len(violacoes) != 0 {
				t.Errorf("esperava nenhuma violação, veio %+v", violacoes)
			}
		})
	}
}

func TestValidarPoliticaDeAtendimentoRecusaOFaixaInvalida(t *testing.T) {
	casos := map[string]Faixa{
		"faixa que termina antes de começar":         {DiaDaSemana: time.Monday, Inicio: 600, Fim: 300},
		"faixa que começa e termina no mesmo minuto": {DiaDaSemana: time.Monday, Inicio: 600, Fim: 600},
		"dia da semana fora de 0..6":                 {DiaDaSemana: time.Weekday(7), Inicio: 600, Fim: 900},
		"início negativo":                            {DiaDaSemana: time.Monday, Inicio: -1, Fim: 900},
		"fim além da meia-noite":                     {DiaDaSemana: time.Monday, Inicio: 600, Fim: 1441},
	}
	for nome, f := range casos {
		t.Run(nome, func(t *testing.T) {
			violacoes := ValidarPoliticaDeAtendimento([]Faixa{f})
			if len(violacoes) != 1 || violacoes[0].Codigo != "HORARIO_INVALIDO" {
				t.Fatalf("esperava uma violação HORARIO_INVALIDO, veio %+v", violacoes)
			}
			if violacoes[0].Indice != 0 {
				t.Errorf("a violação aponta a faixa 0, veio %d", violacoes[0].Indice)
			}
		})
	}
}

// A sobreposição é recusada sobre o **conjunto**: é o que o banco não recusa sozinho, e o que a
// tela não vê faixa a faixa. A duplicata exata cai na mesma regra.
func TestValidarPoliticaDeAtendimentoRecusaSobreposicaoNoMesmoDia(t *testing.T) {
	casos := map[string][]Faixa{
		"faixas que compartilham minutos": {
			faixa(time.Monday, 8, 0, 12, 0),
			faixa(time.Monday, 11, 0, 15, 0),
		},
		"faixa idêntica (duplicata)": {
			faixa(time.Monday, 8, 0, 12, 0),
			faixa(time.Monday, 8, 0, 12, 0),
		},
	}
	for nome, faixas := range casos {
		t.Run(nome, func(t *testing.T) {
			violacoes := ValidarPoliticaDeAtendimento(faixas)
			if len(violacoes) != 1 || violacoes[0].Codigo != "HORARIO_SOBREPOSTO" {
				t.Fatalf("esperava uma violação HORARIO_SOBREPOSTO, veio %+v", violacoes)
			}
			if violacoes[0].Indice != 1 {
				t.Errorf("a violação aponta a segunda faixa (índice 1), veio %d", violacoes[0].Indice)
			}
		})
	}
}

func TestMesmasFaixasIgnoraAOrdem(t *testing.T) {
	a := []Faixa{faixa(time.Monday, 8, 0, 12, 0), faixa(time.Monday, 16, 0, 20, 0)}
	b := []Faixa{faixa(time.Monday, 16, 0, 20, 0), faixa(time.Monday, 8, 0, 12, 0)}
	if !mesmasFaixas(a, b) {
		t.Error("a mesma faixa em ordem diferente é o mesmo conjunto")
	}
	if mesmasFaixas(a, []Faixa{faixa(time.Monday, 8, 0, 12, 0)}) {
		t.Error("conjuntos de tamanhos diferentes não são iguais")
	}
}

func TestResumoDaMudancaEhCompacto(t *testing.T) {
	antes := []Faixa{faixa(time.Monday, 8, 0, 12, 0), faixa(time.Monday, 16, 0, 20, 0)}

	casos := map[string]struct {
		depois []Faixa
		sla    time.Duration
		quero  string
	}{
		"só o SLA": {
			depois: antes, sla: 30 * time.Minute, quero: "sla 20 → 30 min",
		},
		"só o tamanho do horário": {
			depois: antes[:1], sla: 20 * time.Minute, quero: "faixas 2 → 1",
		},
		"o horário mudou sem mudar de tamanho": {
			depois: []Faixa{faixa(time.Monday, 8, 0, 11, 0), faixa(time.Monday, 16, 0, 20, 0)},
			sla:    20 * time.Minute, quero: "horário alterado",
		},
		"os dois": {
			depois: antes[:1], sla: 40 * time.Minute, quero: "sla 20 → 40 min; faixas 2 → 1",
		},
	}
	for nome, c := range casos {
		t.Run(nome, func(t *testing.T) {
			if veio := resumoDaMudanca(antes, 20*time.Minute, c.depois, c.sla); veio != c.quero {
				t.Errorf("resumo = %q; queria %q", veio, c.quero)
			}
		})
	}
}

// O SLA deixou de ser constante: a **mesma** espera útil estoura um SLA de 20 min e não um de 40.
// É o que prova que a única definição da condição passou a ler o dado, e não o binário.
func TestSLAEstourandoLeOSLADaPolitica(t *testing.T) {
	fuso := escola(t, "America/Sao_Paulo")
	horario := horarioDaSemana(t, fuso)
	aguardando := time.Date(2026, 3, 9, 9, 0, 0, 0, fuso) // segunda, dentro do expediente
	agora := time.Date(2026, 3, 9, 9, 30, 0, 0, fuso)     // 30 min úteis depois

	curto := PoliticaDeAtendimento{Horario: horario, SLA: 20 * time.Minute}
	longo := PoliticaDeAtendimento{Horario: horario, SLA: 40 * time.Minute}

	if !curto.SLAEstourando(estadoAguardandoHumano, &aguardando, agora) {
		t.Error("30 min úteis passam de um SLA de 20 min")
	}
	if longo.SLAEstourando(estadoAguardandoHumano, &aguardando, agora) {
		t.Error("30 min úteis não passam de um SLA de 40 min")
	}
}
