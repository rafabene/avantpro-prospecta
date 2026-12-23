package whatsapp

import (
	"testing"
	"time"
)

// A regra local é a da Meta: 24 horas desde a última mensagem recebida. Sem mensagem recebida,
// não há janela — o contato nunca falou, e só template chega até ele.
func TestJanelaLocalContaVinteEQuatroHorasDaUltimaEntrada(t *testing.T) {
	agora := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	casos := []struct {
		nome          string
		ultimaEntrada time.Time
		aberta        bool
	}{
		{"recebida há uma hora", agora.Add(-time.Hour), true},
		{"no último segundo", agora.Add(-DuracaoDaJanela + time.Second), true},
		{"vencida no instante exato", agora.Add(-DuracaoDaJanela), false},
		{"recebida há dois dias", agora.Add(-48 * time.Hour), false},
	}
	for _, caso := range casos {
		janela := JanelaLocal(caso.ultimaEntrada, agora)
		if janela.Aberta != caso.aberta || !janela.Expira.Equal(caso.ultimaEntrada.Add(DuracaoDaJanela)) || janela.DoProvedor {
			t.Fatalf("%s: %+v", caso.nome, janela)
		}
	}

	if janela := JanelaLocal(time.Time{}, agora); janela.Aberta || !janela.Expira.IsZero() {
		t.Fatalf("sem mensagem recebida não há janela: %+v", janela)
	}
}

func TestTemplatePreencher(t *testing.T) {
	tpl := Template{Corpo: "Olá {{nome}}, a visita é {{dia}}. {{nome}}, confirme.", Variaveis: []string{"nome", "dia"}}
	got := tpl.Preencher(map[string]string{"nome": "Ana", "dia": "terça"})
	if want := "Olá Ana, a visita é terça. Ana, confirme."; got != want {
		t.Fatalf("Preencher = %q, quer %q", got, want)
	}
}
