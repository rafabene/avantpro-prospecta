package httpapi

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/rafabene/avantpro-prospecta/apps/api/internal/api"
	"github.com/rafabene/avantpro-prospecta/apps/api/internal/store"
)

// O contato e o aluno de fixture: ids fixos só para a resposta ser comparável.
const (
	contatoDoLead = "11111111-1111-7111-8111-111111111111"
	alunoDoLead   = "22222222-2222-7222-8222-222222222222"
)

// leadDeTeste é o que o fake devolve na leitura e na escrita: o funil de um responsável por Ana, com a
// resposta sobre quem escreve já dada.
func leadDeTeste() store.Lead {
	return store.Lead{
		ID:          "33333333-3333-7333-8333-333333333333",
		ContatoID:   contatoDoLead,
		AlunoID:     alunoDoLead,
		Etapa:       "novo",
		QuemEscreve: ptr("responsavel"),
		Aluno:       store.Aluno{ID: alunoDoLead, Nome: "Ana", Idade: ptr(9)},
	}
}

func TestCriarLeadComoAtendente(t *testing.T) {
	bank := bankWithRole(t, "atendente")
	bank.lead = leadDeTeste()
	h := routerForTest(t, nil, sessionConfig(), bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	corpo := `{"contato_id":"` + contatoDoLead + `","aluno":{"nome":"  Ana  ","idade":9},"quem_escreve":"responsavel"}`
	rec := login.enviar(h, http.MethodPost, "/api/v1/leads", corpo)
	if rec.Code != http.StatusCreated {
		t.Fatalf("esperava 201, veio %d (%s)", rec.Code, rec.Body.String())
	}
	if onde := rec.Header().Get("Location"); onde != "/api/v1/leads/"+leadDeTeste().ID {
		t.Errorf("o Location deveria apontar o lead criado, veio %q", onde)
	}

	var lead api.Lead
	if err := json.Unmarshal(rec.Body.Bytes(), &lead); err != nil {
		t.Fatalf("resposta deveria ser um Lead: %v (%s)", err, rec.Body.String())
	}
	if lead.Etapa != api.Novo || lead.Aluno.Nome != "Ana" || lead.Aluno.Idade == nil || *lead.Aluno.Idade != 9 {
		t.Errorf("lead inesperado: %+v", lead)
	}
	if lead.QuemEscreve == nil || *lead.QuemEscreve != api.Responsavel {
		t.Errorf("quem escreve deveria ser responsavel: %+v", lead.QuemEscreve)
	}

	// O nome vai **aparado** para o banco: espaço nas pontas é da mensagem, não do dado.
	if bank.pedidoDeLead.AlunoNome != "Ana" || bank.pedidoDeLead.ContatoID != contatoDoLead {
		t.Errorf("pedido ao banco inesperado: %+v", bank.pedidoDeLead)
	}
	if bank.pedidoDeLead.QuemEscreve == nil || *bank.pedidoDeLead.QuemEscreve != "responsavel" {
		t.Errorf("quem escreve deveria ir para o banco: %+v", bank.pedidoDeLead.QuemEscreve)
	}
}

// Sem a resposta da entrada, `quem_escreve` **não** vai: nulo é a ausência do dado, e o modelo a
// aceita — é ela que a cópia lê como "não colapsa os nomes" (#258).
func TestCriarLeadSemQuemEscreve(t *testing.T) {
	bank := bankWithRole(t, "atendente")
	lead := leadDeTeste()
	lead.QuemEscreve = nil
	bank.lead = lead
	h := routerForTest(t, nil, sessionConfig(), bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	corpo := `{"contato_id":"` + contatoDoLead + `","aluno":{"nome":"Ana"}}`
	rec := login.enviar(h, http.MethodPost, "/api/v1/leads", corpo)
	if rec.Code != http.StatusCreated {
		t.Fatalf("esperava 201, veio %d (%s)", rec.Code, rec.Body.String())
	}
	if bank.pedidoDeLead.QuemEscreve != nil {
		t.Errorf("sem resposta sobre quem escreve, o campo deveria ir nulo: %+v", bank.pedidoDeLead.QuemEscreve)
	}

	var resposta map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &resposta); err != nil {
		t.Fatalf("resposta deveria ser JSON: %v", err)
	}
	if _, veio := resposta["quem_escreve"]; veio {
		t.Errorf("quem_escreve ausente não deveria aparecer na resposta: %s", rec.Body.String())
	}
}

// O conjunto fechado do `quem_escreve` é regra de domínio, e não forma: valor de fora é `422` com o
// campo e o texto, no padrão da casa (catalog de erros — `QUEM_ESCREVE_INVALIDO`).
func TestCriarLeadRecusaQuemEscreveForaDoConjunto(t *testing.T) {
	bank := bankWithRole(t, "atendente")
	h := routerForTest(t, nil, sessionConfig(), bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	corpo := `{"contato_id":"` + contatoDoLead + `","aluno":{"nome":"Ana"},"quem_escreve":"diretor"}`
	rec := login.enviar(h, http.MethodPost, "/api/v1/leads", corpo)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("esperava 422, veio %d (%s)", rec.Code, rec.Body.String())
	}
	assertProblemCode(t, rec, "QUEM_ESCREVE_INVALIDO")

	var problema api.Problem
	if err := json.Unmarshal(rec.Body.Bytes(), &problema); err != nil {
		t.Fatalf("erro deveria ser um Problem: %v (%s)", err, rec.Body.String())
	}
	if problema.Errors == nil || len(*problema.Errors) != 1 {
		t.Fatalf("errors[] deveria trazer a violação: %s", rec.Body.String())
	}
	if campo := *(*problema.Errors)[0].Field; campo != "quem_escreve" {
		t.Errorf("o campo da violação deveria ser quem_escreve, veio %q", campo)
	}
}

// A correção é parcial: o `quem_escreve` que veio vai ao banco, e o que não veio não é tocado.
func TestAtualizarLeadCorrigeQuemEscreve(t *testing.T) {
	bank := bankWithRole(t, "atendente")
	lead := leadDeTeste()
	lead.QuemEscreve = ptr("aluno")
	bank.lead = lead
	h := routerForTest(t, nil, sessionConfig(), bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	rec := login.enviar(h, http.MethodPatch, "/api/v1/leads/"+leadDeTeste().ID, `{"quem_escreve":"aluno"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("esperava 200, veio %d (%s)", rec.Code, rec.Body.String())
	}
	if bank.correcaoDeLead.QuemEscreve == nil || *bank.correcaoDeLead.QuemEscreve != "aluno" {
		t.Errorf("a correção deveria levar quem escreve: %+v", bank.correcaoDeLead)
	}
	if bank.correcaoDeLead.AlunoNome != nil || bank.correcaoDeLead.AlunoIdade != nil {
		t.Errorf("o que não veio no corpo não deveria ir ao banco: %+v", bank.correcaoDeLead)
	}
}

// Correção que não traz nada não é correção: o cliente reenviaria o corpo vazio para descobrir que não
// mudou nada.
func TestAtualizarLeadSemNadaAMudar(t *testing.T) {
	bank := bankWithRole(t, "atendente")
	h := routerForTest(t, nil, sessionConfig(), bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	rec := login.enviar(h, http.MethodPatch, "/api/v1/leads/"+leadDeTeste().ID, `{}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("esperava 400, veio %d (%s)", rec.Code, rec.Body.String())
	}
	assertProblemCode(t, rec, "VALIDATION_FAILED")
}

func TestCriarLeadExigeNomeDoAluno(t *testing.T) {
	bank := bankWithRole(t, "atendente")
	h := routerForTest(t, nil, sessionConfig(), bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	corpo := `{"contato_id":"` + contatoDoLead + `","aluno":{"nome":"   "}}`
	rec := login.enviar(h, http.MethodPost, "/api/v1/leads", corpo)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("esperava 400, veio %d (%s)", rec.Code, rec.Body.String())
	}
	assertProblemCode(t, rec, "VALIDATION_FAILED")
}

func TestCriarLeadExigeContato(t *testing.T) {
	bank := bankWithRole(t, "atendente")
	h := routerForTest(t, nil, sessionConfig(), bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	rec := login.enviar(h, http.MethodPost, "/api/v1/leads", `{"aluno":{"nome":"Ana"}}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("esperava 400, veio %d (%s)", rec.Code, rec.Body.String())
	}
	assertProblemCode(t, rec, "VALIDATION_FAILED")
}

// Contato que não existe e lead que já existe são recusas do banco com código próprio: a primeira é
// ausência (`404`), a segunda é conflito (`409`).
func TestCriarLeadComContatoInexistente(t *testing.T) {
	bank := bankWithRole(t, "atendente")
	bank.leadErr = store.ErrNotFound
	h := routerForTest(t, nil, sessionConfig(), bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	corpo := `{"contato_id":"` + contatoDoLead + `","aluno":{"nome":"Ana"}}`
	rec := login.enviar(h, http.MethodPost, "/api/v1/leads", corpo)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("esperava 404, veio %d (%s)", rec.Code, rec.Body.String())
	}
	assertProblemCode(t, rec, "NOT_FOUND")
}

func TestGetLeadTrazONomeDoAluno(t *testing.T) {
	bank := bankWithRole(t, "atendente")
	bank.lead = leadDeTeste()
	h := routerForTest(t, nil, sessionConfig(), bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	rec := login.enviar(h, http.MethodGet, "/api/v1/leads/"+leadDeTeste().ID, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("esperava 200, veio %d (%s)", rec.Code, rec.Body.String())
	}

	var lead api.Lead
	if err := json.Unmarshal(rec.Body.Bytes(), &lead); err != nil {
		t.Fatalf("resposta deveria ser um Lead: %v (%s)", err, rec.Body.String())
	}
	if lead.Aluno.Nome != "Ana" || lead.Etapa != api.Novo {
		t.Errorf("lead inesperado: %+v", lead)
	}
}

func TestGetLeadInexistente(t *testing.T) {
	bank := bankWithRole(t, "atendente")
	bank.leadErr = store.ErrNotFound
	h := routerForTest(t, nil, sessionConfig(), bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	rec := login.enviar(h, http.MethodGet, "/api/v1/leads/"+leadDeTeste().ID, "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("esperava 404, veio %d (%s)", rec.Code, rec.Body.String())
	}
}

// Id que não é uuid não chega ao banco (viraria `500` de sintaxe): é a mesma resposta de lead
// inexistente.
func TestGetLeadComIdMalformado(t *testing.T) {
	bank := bankWithRole(t, "atendente")
	h := routerForTest(t, nil, sessionConfig(), bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	rec := login.enviar(h, http.MethodGet, "/api/v1/leads/nao-e-uuid", "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("esperava 404, veio %d (%s)", rec.Code, rec.Body.String())
	}
}

// A qualificação é do dia a dia de quem atende: a professora não a alcança (ADR-018).
func TestLeadNaoEdaProfessora(t *testing.T) {
	bank := bankWithRole(t, "professora")
	h := routerForTest(t, nil, sessionConfig(), bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	corpo := `{"contato_id":"` + contatoDoLead + `","aluno":{"nome":"Ana"}}`
	rec := login.enviar(h, http.MethodPost, "/api/v1/leads", corpo)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("esperava 403, veio %d (%s)", rec.Code, rec.Body.String())
	}
	assertProblemCode(t, rec, "FORBIDDEN")
}

// A criação é a primeira linha do histórico de etapas, e o autor é quem está na sessão.
func TestCriarLeadLevaOAutorDaSessao(t *testing.T) {
	bank := bankWithRole(t, "atendente")
	bank.lead = leadDeTeste()
	h := routerForTest(t, nil, sessionConfig(), bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	corpo := `{"contato_id":"` + contatoDoLead + `","aluno":{"nome":"Ana"}}`
	if rec := login.enviar(h, http.MethodPost, "/api/v1/leads", corpo); rec.Code != http.StatusCreated {
		t.Fatalf("esperava 201, veio %d (%s)", rec.Code, rec.Body.String())
	}
	if autor := bank.pedidoDeLead.Autor; !autor.Humano() || autor.UsuarioID() == "" {
		t.Errorf("o autor deveria ser o usuário da sessão: %+v", autor)
	}
}

func TestGetLeadTrazOrigemCampanhaEDono(t *testing.T) {
	const dono = "44444444-4444-7444-8444-444444444444"
	bank := bankWithRole(t, "atendente")
	bank.lead = leadDeTeste()
	bank.lead.Origem, bank.lead.Campanha, bank.lead.DonoID = ptr("anuncio"), ptr("volta-as-aulas"), ptr(dono)
	h := routerForTest(t, nil, sessionConfig(), bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	rec := login.enviar(h, http.MethodGet, "/api/v1/leads/"+leadDeTeste().ID, "")
	var lead map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &lead); err != nil {
		t.Fatalf("resposta deveria ser um Lead: %v (%s)", err, rec.Body.String())
	}
	if lead["origem"] != "anuncio" || lead["campanha"] != "volta-as-aulas" || lead["dono_id"] != dono {
		t.Errorf("lead inesperado: %s", rec.Body.String())
	}
}

func TestAtualizarLeadAtribuiODono(t *testing.T) {
	const dono = "44444444-4444-7444-8444-444444444444"
	bank := bankWithRole(t, "atendente")
	bank.lead = leadDeTeste()
	h := routerForTest(t, nil, sessionConfig(), bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)
	rota := "/api/v1/leads/" + leadDeTeste().ID

	rec := login.enviar(h, http.MethodPatch, rota, `{"dono_id":"`+dono+`"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("esperava 200, veio %d (%s)", rec.Code, rec.Body.String())
	}
	if bank.correcaoDeLead.DonoID == nil || *bank.correcaoDeLead.DonoID != dono {
		t.Errorf("o dono deveria ir ao banco: %+v", bank.correcaoDeLead)
	}

	rec = login.enviar(h, http.MethodPatch, rota, `{"dono_id":"nao-e-uuid"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("id malformado: esperava 400, veio %d (%s)", rec.Code, rec.Body.String())
	}
	assertProblemCode(t, rec, "VALIDATION_FAILED")

	bank.leadErr = &store.LeadInvalido{Violacoes: []store.ViolacaoDoLead{{
		Campo: "dono_id", Codigo: "DONO_INVALIDO", Mensagem: "O dono do lead precisa ser alguém ativo que atende.",
	}}}
	rec = login.enviar(h, http.MethodPatch, rota, `{"dono_id":"`+dono+`"}`)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("dono recusado: esperava 422, veio %d (%s)", rec.Code, rec.Body.String())
	}
	assertProblemCode(t, rec, "DONO_INVALIDO")
}

// A etapa não muda pela correção: o campo no corpo não é uma alteração.
func TestAtualizarLeadNaoMudaAEtapa(t *testing.T) {
	bank := bankWithRole(t, "admin")
	h := routerForTest(t, nil, sessionConfig(), bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	rec := login.enviar(h, http.MethodPatch, "/api/v1/leads/"+leadDeTeste().ID, `{"etapa":"matriculado"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("esperava 400, veio %d (%s)", rec.Code, rec.Body.String())
	}
}
