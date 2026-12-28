package store

import (
	"testing"
	"time"
)

// escola carrega o fuso pelo nome IANA, como o `SCHOOL_TIMEZONE` faz na subida. O teste nunca usa
// `time.Local`: se dependesse do fuso da máquina, passaria aqui e falharia em outro lugar.
func escola(t *testing.T, nome string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(nome)
	if err != nil {
		t.Fatalf("carregar o fuso %q: %v", nome, err)
	}
	return loc
}

// faixasDaSemana é o horário de exemplo dos testes, com a mesma variedade do seed: almoço na
// maioria dos dias (duas faixas), quarta mais tarde, sexta e sábado só de manhã, domingo fechado.
func faixasDaSemana() []Faixa {
	return []Faixa{
		{DiaDaSemana: time.Monday, Inicio: 8 * 60, Fim: 12 * 60},
		{DiaDaSemana: time.Monday, Inicio: 13 * 60, Fim: 18 * 60},
		{DiaDaSemana: time.Tuesday, Inicio: 8 * 60, Fim: 12 * 60},
		{DiaDaSemana: time.Tuesday, Inicio: 13 * 60, Fim: 18 * 60},
		{DiaDaSemana: time.Wednesday, Inicio: 9 * 60, Fim: 12 * 60},
		{DiaDaSemana: time.Wednesday, Inicio: 13 * 60, Fim: 19 * 60},
		{DiaDaSemana: time.Thursday, Inicio: 8 * 60, Fim: 12 * 60},
		{DiaDaSemana: time.Thursday, Inicio: 13 * 60, Fim: 18 * 60},
		{DiaDaSemana: time.Friday, Inicio: 8 * 60, Fim: 12 * 60},
		{DiaDaSemana: time.Saturday, Inicio: 9 * 60, Fim: 12 * 60},
	}
}

func horarioDaSemana(t *testing.T, loc *time.Location) *Horario {
	t.Helper()
	return NovoHorario(loc, faixasDaSemana())
}

// EstaAberto com relógio fixo, em São Paulo: véspera, madrugada, fim de semana e o almoço — as
// bordas contam, e o `fim` é exclusivo (às 18h fechou). As datas são fixas (9 a 15 de março de
// 2026: segunda a domingo), e o fuso vem explícito.
func TestEstaAbertoComRelogioFixo(t *testing.T) {
	fuso := escola(t, "America/Sao_Paulo")
	h := horarioDaSemana(t, fuso)
	em := func(dia, hora, minuto int) time.Time {
		return time.Date(2026, 3, dia, hora, minuto, 0, 0, fuso)
	}

	casos := []struct {
		nome   string
		quando time.Time
		aberto bool
	}{
		{"véspera: 22h de segunda", em(9, 22, 0), false},
		{"madrugada: 3h de terça", em(10, 3, 0), false},
		{"fim de semana: domingo 10h", em(15, 10, 0), false},
		{"sábado 10h está aberto", em(14, 10, 0), true},
		{"abertura: 8h de segunda", em(9, 8, 0), true},
		{"fim exclusivo: 18h de segunda", em(9, 18, 0), false},
		{"almoço: 12h de segunda", em(9, 12, 0), false},
		{"almoço: 12h30 de segunda", em(9, 12, 30), false},
		{"véspera do almoço: 11h59 de segunda", em(9, 11, 59), true},
		{"volta do almoço: 13h de segunda", em(9, 13, 0), true},
	}
	for _, c := range casos {
		t.Run(c.nome, func(t *testing.T) {
			if veio := h.EstaAberto(c.quando); veio != c.aberto {
				t.Errorf("EstaAberto(%s) = %v; queria %v", c.quando, veio, c.aberto)
			}
		})
	}
}

// O mesmo instante, duas escolas: quem decide "está aberto?" é o fuso da configuração, não o da
// máquina. Às 15h30 UTC a segunda-feira está no almoço em São Paulo (12h30) e na manhã em Nova
// York (11h30).
func TestEstaAbertoUsaOFusoDaEscola(t *testing.T) {
	fusoSP := escola(t, "America/Sao_Paulo")
	fusoNY := escola(t, "America/New_York")
	instante := time.Date(2026, 3, 9, 15, 30, 0, 0, time.UTC)

	if horarioDaSemana(t, fusoSP).EstaAberto(instante) {
		t.Error("São Paulo está no almoço às 12h30 de segunda; esperava fechado")
	}
	if !horarioDaSemana(t, fusoNY).EstaAberto(instante) {
		t.Error("Nova York está na manhã às 11h30 de segunda; esperava aberto")
	}
}

// EsperaUtil com relógio fixo: a madrugada e o fim de semana não contam, o almoço congela, e quem
// entrou antes da abertura conta **a partir da abertura**.
func TestEsperaUtilComRelogioFixo(t *testing.T) {
	fuso := escola(t, "America/Sao_Paulo")
	h := horarioDaSemana(t, fuso)
	em := func(dia, hora, minuto int) time.Time {
		return time.Date(2026, 3, dia, hora, minuto, 0, 0, fuso)
	}

	casos := []struct {
		nome          string
		inicio, agora time.Time
		quero         time.Duration
	}{
		{"madrugada não conta", em(9, 22, 0), em(10, 3, 0), 0},
		{"entrou antes da abertura conta da abertura", em(9, 7, 0), em(9, 9, 0), time.Hour},
		{"almoço congela e volta", em(9, 11, 0), em(9, 14, 0), 2 * time.Hour},
		{"quem chega às 22h começa na abertura seguinte", em(9, 22, 0), em(10, 8, 30), 30 * time.Minute},
		{"chegada de madrugada conta da abertura", em(10, 3, 0), em(10, 9, 0), time.Hour},
		{"dentro do almoço não anda", em(9, 12, 10), em(9, 12, 50), 0},
		{"fim de semana só conta o sábado", em(14, 0, 0), em(15, 23, 59), 3 * time.Hour},
		{"dias inteiros somam só o expediente", em(9, 0, 0), em(11, 0, 0), 18 * time.Hour},
		{"espera que termina antes de começar vale zero", em(9, 10, 0), em(9, 9, 0), 0},
	}
	for _, c := range casos {
		t.Run(c.nome, func(t *testing.T) {
			if veio := h.EsperaUtil(c.inicio, c.agora); veio != c.quero {
				t.Errorf("EsperaUtil(%s, %s) = %s; queria %s", c.inicio, c.agora, veio, c.quero)
			}
		})
	}
}

// A espera útil de quem entrou **antes** da abertura começa na abertura: às 7h ninguém atende, e
// os 60 minutos até as 9h são 60 de expediente (8h às 9h), não 120.
func TestEsperaUtilDeQuemChegouAntesDaAbertura(t *testing.T) {
	fuso := escola(t, "America/Sao_Paulo")
	h := NovoHorario(fuso, []Faixa{{DiaDaSemana: time.Monday, Inicio: 8 * 60, Fim: 12 * 60}})
	inicio := time.Date(2026, 3, 9, 0, 0, 0, 0, fuso)
	agora := time.Date(2026, 3, 9, 10, 0, 0, 0, fuso)

	if veio := h.EsperaUtil(inicio, agora); veio != 2*time.Hour {
		t.Errorf("espera útil = %s; queria 2h (das 8h às 10h)", veio)
	}
}

// O SLA estoura pela espera **útil**, e só na fila: a conversa que alguém assumiu, a do bot e a
// sem espera nunca estouram. É a mesma condição da varredura do alerta (F0.7), e o SLA vem da
// política — o teste fixa 20 min para reproduzir o valor que a migração traz.
func TestSLAEstourandoSoNaFilaEPelaEsperaUtil(t *testing.T) {
	fuso := escola(t, "America/Sao_Paulo")
	politica := PoliticaDeAtendimento{Horario: horarioDaSemana(t, fuso), SLA: 20 * time.Minute}
	em := func(dia, hora, minuto int) time.Time {
		return time.Date(2026, 3, dia, hora, minuto, 0, 0, fuso)
	}
	desde := func(t time.Time) *time.Time { return &t }

	casos := []struct {
		nome   string
		estado string
		desde  *time.Time
		agora  time.Time
		quero  bool
	}{
		{"19 minutos úteis não estouram", "aguardando_humano", desde(em(9, 8, 0)), em(9, 8, 19), false},
		{"21 minutos úteis estouram", "aguardando_humano", desde(em(9, 8, 0)), em(9, 8, 21), true},
		{"o almoço congela e adia o estouro", "aguardando_humano", desde(em(9, 11, 50)), em(9, 13, 5), false},
		{"a madrugada não conta", "aguardando_humano", desde(em(9, 22, 0)), em(10, 3, 0), false},
		{"o domingo fechado não conta", "aguardando_humano", desde(em(15, 10, 0)), em(15, 20, 0), false},
		{"fora da fila não há SLA", "humano", desde(em(9, 8, 0)), em(9, 12, 0), false},
		{"com o bot não há SLA", "bot", desde(em(9, 8, 0)), em(9, 12, 0), false},
		{"sem início de espera não há SLA", "aguardando_humano", nil, em(9, 12, 0), false},
	}
	for _, c := range casos {
		t.Run(c.nome, func(t *testing.T) {
			if veio := politica.SLAEstourando(c.estado, c.desde, c.agora); veio != c.quero {
				t.Errorf("SLAEstourando(%q, %v, %s) = %v; queria %v", c.estado, c.desde, c.agora, veio, c.quero)
			}
		})
	}
}

// O horário de verão: o expediente é medido no fuso da escola. No domingo do salto de primavera
// (8 de março de 2026, em Nova York, quando 2h vira 3h) uma faixa das 1h às 4h tem **2 horas**
// reais, e não 3; no domingo seguinte, sem salto, tem as 3 normais. Se a conta ignorasse o fuso,
// os dois dariam 3.
func TestEsperaUtilAtravessaOHorarioDeVerao(t *testing.T) {
	fuso := escola(t, "America/New_York")
	// Domingo aberto das 01h às 04h — de propósito, para pegar o salto.
	h := NovoHorario(fuso, []Faixa{{DiaDaSemana: time.Sunday, Inicio: 60, Fim: 240}})

	casos := []struct {
		nome   string
		dia    int
		quero  time.Duration
		motivo string
	}{
		{"domingo do salto tem uma hora a menos", 8, 2 * time.Hour, "2h viram 3h e o expediente encolhe"},
		{"domingo sem salto tem as três horas", 15, 3 * time.Hour, "referência: sem salto, nada muda"},
	}
	for _, c := range casos {
		t.Run(c.nome, func(t *testing.T) {
			inicio := time.Date(2026, 3, c.dia, 0, 0, 0, 0, fuso)
			agora := time.Date(2026, 3, c.dia, 5, 0, 0, 0, fuso)
			if veio := h.EsperaUtil(inicio, agora); veio != c.quero {
				t.Errorf("espera útil = %s; queria %s (%s)", veio, c.quero, c.motivo)
			}
		})
	}
}
