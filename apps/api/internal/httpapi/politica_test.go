package httpapi

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/rafabene/avantpro-prospecta/apps/api/internal/api"
	"github.com/rafabene/avantpro-prospecta/apps/api/internal/store"
)

// politicaDeTeste monta uma política com uma faixa de segunda (08:00–12:00) e SLA de 20 min.
func politicaDeTeste() store.PoliticaDeAtendimento {
	return store.PoliticaDeAtendimento{
		Horario: store.NovoHorario(fusoDaEscola, []store.Faixa{
			{DiaDaSemana: 1, Inicio: 8 * 60, Fim: 12 * 60},
		}),
		SLA: 20 * time.Minute,
	}
}

func TestGetPoliticaDeAtendimentoComoAdmin(t *testing.T) {
	bank := bankWithRole(t, "admin")
	bank.politica = politicaDeTeste()
	h := routerForTest(t, nil, sessionConfig(), bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	rec := login.enviar(h, http.MethodGet, "/api/v1/politica-de-atendimento", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("esperava 200, veio %d (%s)", rec.Code, rec.Body.String())
	}

	var politica api.PoliticaDeAtendimento
	if err := json.Unmarshal(rec.Body.Bytes(), &politica); err != nil {
		t.Fatalf("resposta deveria ser PoliticaDeAtendimento: %v (%s)", err, rec.Body.String())
	}
	if politica.SlaMinutos != 20 {
		t.Errorf("o SLA deveria ser 20 min, veio %d", politica.SlaMinutos)
	}
	if len(politica.Faixas) != 1 || politica.Faixas[0].DiaDaSemana != 1 ||
		politica.Faixas[0].Inicio != 480 || politica.Faixas[0].Fim != 720 {
		t.Errorf("faixa inesperada: %+v", politica.Faixas)
	}
}

// A escrita leva o **ator** da sessão à trilha: o handler não inventa o autor, ele o lê do contexto.
func TestSubstituirPoliticaDeAtendimentoComoAdmin(t *testing.T) {
	bank := bankWithRole(t, "admin")
	bank.politica = politicaDeTeste()
	h := routerForTest(t, nil, sessionConfig(), bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	corpo := `{"faixas":[{"dia_da_semana":2,"inicio":540,"fim":1080}],"sla_minutos":30}`
	rec := login.enviar(h, http.MethodPut, "/api/v1/politica-de-atendimento", corpo)
	if rec.Code != http.StatusOK {
		t.Fatalf("esperava 200, veio %d (%s)", rec.Code, rec.Body.String())
	}

	var politica api.PoliticaDeAtendimento
	if err := json.Unmarshal(rec.Body.Bytes(), &politica); err != nil {
		t.Fatalf("resposta deveria ser PoliticaDeAtendimento: %v", err)
	}
	if politica.SlaMinutos != 30 || len(politica.Faixas) != 1 || politica.Faixas[0].DiaDaSemana != 2 {
		t.Errorf("a política devolvida deveria refletir a gravada: %+v", politica)
	}
	if bank.autorDaPolitica.AtorID != bank.user.ID {
		t.Errorf("o ator da trilha deveria ser o da sessão (%s), veio %q", bank.user.ID, bank.autorDaPolitica.AtorID)
	}
}

// A sobreposição é recusada com **texto**: o `422` traz o campo e a mensagem que a tela mostra,
// sem o banco ter visto nada.
func TestSubstituirPoliticaDeAtendimentoRecusaSobreposicaoComTexto(t *testing.T) {
	bank := bankWithRole(t, "admin")
	bank.politica = politicaDeTeste()
	h := routerForTest(t, nil, sessionConfig(), bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	// Duas faixas na segunda que compartilham minutos.
	corpo := `{"faixas":[{"dia_da_semana":1,"inicio":480,"fim":720},{"dia_da_semana":1,"inicio":660,"fim":900}],"sla_minutos":20}`
	rec := login.enviar(h, http.MethodPut, "/api/v1/politica-de-atendimento", corpo)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("esperava 422, veio %d (%s)", rec.Code, rec.Body.String())
	}
	assertProblemCode(t, rec, "HORARIO_SOBREPOSTO")

	var problema struct {
		Errors []struct {
			Field   string `json:"field"`
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &problema); err != nil || len(problema.Errors) != 1 {
		t.Fatalf("esperava um erro de campo: %s", rec.Body.String())
	}
	if problema.Errors[0].Field != "faixas[1].inicio" {
		t.Errorf("o campo deveria ser faixas[1].inicio, veio %q", problema.Errors[0].Field)
	}
	if problema.Errors[0].Message == "" {
		t.Error("o erro precisa de texto para a tela")
	}
	if bank.autorDaPolitica.AtorID != "" {
		t.Error("a recusa não pode ter chamado a escrita do store")
	}
}

// O SLA é validado no handler: valor fora do domínio é `400` com o campo, antes de tocar o store.
func TestSubstituirPoliticaDeAtendimentoRecusaSlaInvalido(t *testing.T) {
	bank := bankWithRole(t, "admin")
	bank.politica = politicaDeTeste()
	h := routerForTest(t, nil, sessionConfig(), bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	corpo := `{"faixas":[],"sla_minutos":0}`
	rec := login.enviar(h, http.MethodPut, "/api/v1/politica-de-atendimento", corpo)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("esperava 400, veio %d (%s)", rec.Code, rec.Body.String())
	}
	assertProblemCode(t, rec, "VALIDATION_FAILED")
}

func TestSubstituirPoliticaDeAtendimentoRecusaCorpoInvalido(t *testing.T) {
	bank := bankWithRole(t, "admin")
	bank.politica = politicaDeTeste()
	h := routerForTest(t, nil, sessionConfig(), bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	rec := login.enviar(h, http.MethodPut, "/api/v1/politica-de-atendimento", `{"faixas": `)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("esperava 400, veio %d (%s)", rec.Code, rec.Body.String())
	}
	assertProblemCode(t, rec, "VALIDATION_FAILED")
}

// A política é configuração da escola: o atendente não a alcança (ADR-018).
func TestPoliticaDeAtendimentoNaoEhDoAtendente(t *testing.T) {
	bank := bankWithRole(t, "atendente")
	bank.politica = politicaDeTeste()
	h := routerForTest(t, nil, sessionConfig(), bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	if rec := login.enviar(h, http.MethodGet, "/api/v1/politica-de-atendimento", ""); rec.Code != http.StatusForbidden {
		t.Errorf("GET: o atendente deveria receber 403, veio %d", rec.Code)
	}
	corpo := `{"faixas":[],"sla_minutos":20}`
	if rec := login.enviar(h, http.MethodPut, "/api/v1/politica-de-atendimento", corpo); rec.Code != http.StatusForbidden {
		t.Errorf("PUT: o atendente deveria receber 403, veio %d", rec.Code)
	}
}
