package httpapi

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/rafabene/avantpro-prospecta/apps/api/internal/api"
	"github.com/rafabene/avantpro-prospecta/apps/api/internal/auth"
	"github.com/rafabene/avantpro-prospecta/apps/api/internal/store"
)

// listaResposta espelha o envelope de coleção do contrato para o teste ler `data` e `meta`.
type listaResposta[T any] struct {
	Data []T            `json:"data"`
	Meta api.Pagination `json:"meta"`
}

func TestListUsersComoAdminDevolveListaEDevolveTotal(t *testing.T) {
	bank := bankWithRole(t, "admin")
	bank.byID = map[string]store.User{
		"00000000-0000-4000-8000-0000000000a1": {ID: "00000000-0000-4000-8000-0000000000a1", Email: "ana@escola.test", Role: "atendente", Active: true},
		"00000000-0000-4000-8000-0000000000b2": {ID: "00000000-0000-4000-8000-0000000000b2", Email: "bia@escola.test", Role: "professora", Active: false},
	}
	h := routerForTest(t, nil, sessionConfig(), bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	rec := login.enviar(h, http.MethodGet, "/api/v1/users", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("esperava 200, veio %d (%s)", rec.Code, rec.Body.String())
	}

	var resposta listaResposta[api.UserSummary]
	if err := json.Unmarshal(rec.Body.Bytes(), &resposta); err != nil {
		t.Fatalf("resposta deveria ser lista de usuários: %v (%s)", err, rec.Body.String())
	}
	if resposta.Meta.Total != 3 || len(resposta.Data) != 3 {
		t.Fatalf("esperava os 3 usuários, veio total=%d data=%d", resposta.Meta.Total, len(resposta.Data))
	}
	// A ordem é por e-mail, e é o que mantém a paginação previsível.
	if resposta.Data[0].Email != "ana@escola.test" || resposta.Data[2].Email != "dona@escola.test" {
		t.Fatalf("ordem inesperada: %+v", resposta.Data)
	}
	if resposta.Meta.PerPage != paginaPadrao {
		t.Fatalf("per_page padrão deveria ser %d, veio %d", paginaPadrao, resposta.Meta.PerPage)
	}
}

func TestListUsersFiltraPorPapelESituacao(t *testing.T) {
	bank := bankWithRole(t, "admin")
	bank.byID = map[string]store.User{
		"00000000-0000-4000-8000-0000000000a1": {ID: "00000000-0000-4000-8000-0000000000a1", Email: "ana@escola.test", Role: "atendente", Active: true},
		"00000000-0000-4000-8000-0000000000b2": {ID: "00000000-0000-4000-8000-0000000000b2", Email: "bia@escola.test", Role: "professora", Active: false},
	}
	h := routerForTest(t, nil, sessionConfig(), bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	casos := map[string]struct {
		alvo  string
		total int
	}{
		"por papel":    {"/api/v1/users?role=atendente", 1},
		"por inativo":  {"/api/v1/users?ativo=false", 1},
		"por ativo":    {"/api/v1/users?ativo=true", 2},
		"papel e nada": {"/api/v1/users?role=professora&ativo=false", 1},
	}
	for nome, caso := range casos {
		rec := login.enviar(h, http.MethodGet, caso.alvo, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: esperava 200, veio %d (%s)", nome, rec.Code, rec.Body.String())
		}
		var resposta listaResposta[api.UserSummary]
		if err := json.Unmarshal(rec.Body.Bytes(), &resposta); err != nil {
			t.Fatalf("%s: resposta inválida: %v", nome, err)
		}
		if resposta.Meta.Total != caso.total || len(resposta.Data) != caso.total {
			t.Fatalf("%s: esperava %d, veio total=%d data=%d", nome, caso.total, resposta.Meta.Total, len(resposta.Data))
		}
	}
}

func TestListUsersComPapelInvalidoResponde400(t *testing.T) {
	bank := bankWithRole(t, "admin")
	h := routerForTest(t, nil, sessionConfig(), bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	rec := login.enviar(h, http.MethodGet, "/api/v1/users?role=diretor", "")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("esperava 400, veio %d (%s)", rec.Code, rec.Body.String())
	}
	assertProblemCode(t, rec, "VALIDATION_FAILED")
}

func TestListUsersSemPapelAdminResponde403(t *testing.T) {
	bank := bankWithRole(t, "professora")
	h := routerForTest(t, nil, sessionConfig(), bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	rec := login.enviar(h, http.MethodGet, "/api/v1/users", "")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("esperava 403, veio %d (%s)", rec.Code, rec.Body.String())
	}
	assertProblemCode(t, rec, "FORBIDDEN")
}

// A leitura sem admin já tem teste; a **escrita** é a que muda o estado de alguém, e a prova que
// faltava: é a operação que desativa uma conta ou troca um papel.
func TestUpdateUserSemPapelAdminResponde403(t *testing.T) {
	alvo := "00000000-0000-4000-8000-0000000000a1"

	casos := map[string]struct {
		papel string
		corpo string
	}{
		"atendente desativando outro": {"atendente", `{"active":false}`},
		"professora trocando papel":   {"professora", `{"role":"admin"}`},
	}

	for nome, caso := range casos {
		bank := bankWithRole(t, caso.papel)
		bank.byID = map[string]store.User{
			alvo: {ID: alvo, Email: "ana@escola.test", Role: "atendente", Active: true},
		}
		h := routerForTest(t, nil, sessionConfig(), bank)
		login := loginAs(t, h, "dona@escola.test", testPassword)

		rec := login.enviar(h, http.MethodPatch, "/api/v1/users/"+alvo, caso.corpo)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("%s: esperava 403, veio %d (%s)", nome, rec.Code, rec.Body.String())
		}
		assertProblemCode(t, rec, "FORBIDDEN")

		// E o alvo fica como estava: a negativa não pode ter efeito pela metade.
		if !bank.byID[alvo].Active || bank.byID[alvo].Role != "atendente" {
			t.Fatalf("%s: quem não é admin não pode ter mudado o alvo: %+v", nome, bank.byID[alvo])
		}
	}
}

func TestUpdateUserDesativaRevogaSessoesEAudita(t *testing.T) {
	bank := bankWithRole(t, "admin")
	alvo := "00000000-0000-4000-8000-0000000000a1"
	bank.byID = map[string]store.User{
		alvo: {ID: alvo, Email: "ana@escola.test", Role: "atendente", Active: true},
	}
	h := routerForTest(t, nil, sessionConfig(), bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	// O alvo tem sessão aberta que precisa cair na desativação.
	if err := bank.CreateSession(t.Context(), auth.Session{ID: "s1", UserID: alvo, TokenHash: "hash-alvo"}); err != nil {
		t.Fatalf("preparar sessão do alvo: %v", err)
	}

	rec := login.enviar(h, http.MethodPatch, "/api/v1/users/"+alvo, `{"active":false}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("esperava 200, veio %d (%s)", rec.Code, rec.Body.String())
	}
	var usuario api.UserSummary
	if err := json.Unmarshal(rec.Body.Bytes(), &usuario); err != nil {
		t.Fatalf("resposta deveria ser o usuário: %v (%s)", err, rec.Body.String())
	}
	if usuario.Active {
		t.Fatalf("o usuário deveria ficar inativo: %+v", usuario)
	}
	if bank.sessionsOf(alvo) != 0 {
		t.Fatalf("as sessões do usuário desativado deveriam cair, restam %d", bank.sessionsOf(alvo))
	}

	evento, ok := eventoDe(bank, store.ActionUserDeactivated)
	if !ok {
		t.Fatal("desativar usuário é ação privilegiada: precisa de auditoria")
	}
	if evento.Alvo != alvo || evento.AtorID != bank.user.ID {
		t.Fatalf("evento inesperado: %+v", evento)
	}
}

func TestUpdateUserReativa(t *testing.T) {
	bank := bankWithRole(t, "admin")
	alvo := "00000000-0000-4000-8000-0000000000a1"
	bank.byID = map[string]store.User{
		alvo: {ID: alvo, Email: "ana@escola.test", Role: "atendente", Active: false},
	}
	h := routerForTest(t, nil, sessionConfig(), bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	rec := login.enviar(h, http.MethodPatch, "/api/v1/users/"+alvo, `{"active":true}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("esperava 200, veio %d (%s)", rec.Code, rec.Body.String())
	}
	if !bank.byID[alvo].Active {
		t.Fatal("o usuário deveria ficar ativo")
	}
	if _, ok := eventoDe(bank, store.ActionUserReactivated); !ok {
		t.Fatal("reativar usuário precisa de auditoria")
	}
}

func TestUpdateUserTrocaPapelEAudita(t *testing.T) {
	bank := bankWithRole(t, "admin")
	alvo := "00000000-0000-4000-8000-0000000000a1"
	bank.byID = map[string]store.User{
		alvo: {ID: alvo, Email: "ana@escola.test", Role: "atendente", Active: true},
	}
	h := routerForTest(t, nil, sessionConfig(), bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	rec := login.enviar(h, http.MethodPatch, "/api/v1/users/"+alvo, `{"role":"professora"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("esperava 200, veio %d (%s)", rec.Code, rec.Body.String())
	}
	if bank.byID[alvo].Role != "professora" {
		t.Fatalf("papel não mudou: %+v", bank.byID[alvo])
	}
	if _, ok := eventoDe(bank, store.ActionUserRoleChanged); !ok {
		t.Fatal("trocar papel precisa de auditoria")
	}
}

func TestUpdateUserNaoDesativaASiMesmo(t *testing.T) {
	bank := bankWithRole(t, "admin")
	h := routerForTest(t, nil, sessionConfig(), bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	rec := login.enviar(h, http.MethodPatch, "/api/v1/users/"+bank.user.ID, `{"active":false}`)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("esperava 422, veio %d (%s)", rec.Code, rec.Body.String())
	}
	assertProblemCode(t, rec, "AUTO_DESATIVACAO")
	if !bank.user.Active {
		t.Fatal("a própria conta não pode ser desativada")
	}
}

func TestUpdateUserRecusaRemoverOUltimoAdmin(t *testing.T) {
	bank := bankWithRole(t, "admin")
	h := routerForTest(t, nil, sessionConfig(), bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	// O admin da sessão é o único ativo; rebaixá-lo deixaria o sistema sem quem o administre.
	rec := login.enviar(h, http.MethodPatch, "/api/v1/users/"+bank.user.ID, `{"role":"atendente"}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("esperava 409, veio %d (%s)", rec.Code, rec.Body.String())
	}
	assertProblemCode(t, rec, "ULTIMO_ADMIN")
	if bank.user.Role != "admin" {
		t.Fatal("o último admin não pode ser rebaixado")
	}
}

func TestUpdateUserSemCamposResponde400(t *testing.T) {
	bank := bankWithRole(t, "admin")
	alvo := "00000000-0000-4000-8000-0000000000a1"
	bank.byID = map[string]store.User{
		alvo: {ID: alvo, Email: "ana@escola.test", Role: "atendente", Active: true},
	}
	h := routerForTest(t, nil, sessionConfig(), bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	for nome, corpo := range map[string]string{
		"corpo vazio":    `{}`,
		"campo ignorado": `{"nome":"outro"}`,
		"papel inválido": `{"role":"diretor"}`,
	} {
		rec := login.enviar(h, http.MethodPatch, "/api/v1/users/"+alvo, corpo)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: esperava 400, veio %d (%s)", nome, rec.Code, rec.Body.String())
		}
		assertProblemCode(t, rec, "VALIDATION_FAILED")
	}
}

func TestUpdateUserDesconhecidoOuIdInvalidoResponde404(t *testing.T) {
	bank := bankWithRole(t, "admin")
	bank.byID = map[string]store.User{}
	h := routerForTest(t, nil, sessionConfig(), bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	for nome, alvo := range map[string]string{
		"inexistente":   "/api/v1/users/00000000-0000-4000-8000-0000000000ff",
		"id malformado": "/api/v1/users/nao-e-uuid",
	} {
		rec := login.enviar(h, http.MethodPatch, alvo, `{"active":false}`)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s: esperava 404, veio %d (%s)", nome, rec.Code, rec.Body.String())
		}
		assertProblemCode(t, rec, "NOT_FOUND")
	}
}

func TestListAuditFiltraPorAtorEAcao(t *testing.T) {
	bank := bankWithRole(t, "admin")
	h := routerForTest(t, nil, sessionConfig(), bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	// A trilha é semeada à mão para o teste não depender do que o login grava.
	bank.mu.Lock()
	bank.auditoria = []store.AuditEvent{
		{AtorID: bank.user.ID, Acao: store.ActionUserCreated, Alvo: "novo-1"},
		{Acao: store.ActionLoginFailed, Alvo: "alguem@escola.test"},
	}
	bank.mu.Unlock()

	casos := map[string]struct {
		alvo      string
		total     int
		atorNulo  bool
		alvoEmail string
	}{
		"por ação":   {"/api/v1/auditoria?acao=login_failed", 1, true, "alguem@escola.test"},
		"por ator":   {"/api/v1/auditoria?ator_id=" + bank.user.ID, 1, false, "novo-1"},
		"ambos":      {"/api/v1/auditoria?ator_id=" + bank.user.ID + "&acao=user_created", 1, false, "novo-1"},
		"sem filtro": {"/api/v1/auditoria", 2, false, ""},
	}
	for nome, caso := range casos {
		rec := login.enviar(h, http.MethodGet, caso.alvo, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: esperava 200, veio %d (%s)", nome, rec.Code, rec.Body.String())
		}
		var resposta listaResposta[api.AuditEntry]
		if err := json.Unmarshal(rec.Body.Bytes(), &resposta); err != nil {
			t.Fatalf("%s: resposta inválida: %v (%s)", nome, err, rec.Body.String())
		}
		if resposta.Meta.Total != caso.total || len(resposta.Data) != caso.total {
			t.Fatalf("%s: esperava %d, veio total=%d data=%d", nome, caso.total, resposta.Meta.Total, len(resposta.Data))
		}
		if caso.atorNulo {
			if resposta.Data[0].AtorId != nil {
				t.Fatalf("%s: falha de login não tem ator: %+v", nome, resposta.Data[0])
			}
			if resposta.Data[0].Target != caso.alvoEmail {
				t.Fatalf("%s: alvo deveria ser o endereço alegado, veio %q", nome, resposta.Data[0].Target)
			}
		}
	}
}

func TestListAuditResolveOAlvoQueEUsuario(t *testing.T) {
	bank := bankWithRole(t, "admin")
	alvo := "00000000-0000-4000-8000-0000000000a1"
	bank.byID = map[string]store.User{
		alvo: {ID: alvo, Email: "ana@escola.test", Role: "atendente", Active: false},
	}
	h := routerForTest(t, nil, sessionConfig(), bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	// O alvo de "desativar usuário" é um id: a leitura resolve para o e-mail, senão o registro
	// diria que alguém foi desativado sem dizer quem.
	bank.mu.Lock()
	bank.auditoria = []store.AuditEvent{
		{AtorID: bank.user.ID, Acao: store.ActionUserDeactivated, Alvo: alvo},
	}
	bank.mu.Unlock()

	rec := login.enviar(h, http.MethodGet, "/api/v1/auditoria?acao=user_deactivated", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("esperava 200, veio %d (%s)", rec.Code, rec.Body.String())
	}
	var resposta listaResposta[api.AuditEntry]
	if err := json.Unmarshal(rec.Body.Bytes(), &resposta); err != nil {
		t.Fatalf("resposta inválida: %v (%s)", err, rec.Body.String())
	}
	if len(resposta.Data) != 1 {
		t.Fatalf("esperava 1 evento, veio %d", len(resposta.Data))
	}
	if resposta.Data[0].AlvoEmail == nil || *resposta.Data[0].AlvoEmail != "ana@escola.test" {
		t.Fatalf("o alvo deveria vir resolvido para o e-mail: %+v", resposta.Data[0])
	}
	if resposta.Data[0].AtorEmail == nil || *resposta.Data[0].AtorEmail != "dona@escola.test" {
		t.Fatalf("o ator deveria vir resolvido para o e-mail: %+v", resposta.Data[0])
	}
}

// A expiração da posse não tem ator, e o motivo guarda o id de quem a tinha: a leitura o
// resolve para o e-mail. O motivo que não é usuário segue sem e-mail.
func TestListAuditResolveODonoDaPosseExpirada(t *testing.T) {
	bank := bankWithRole(t, "admin")
	dono := "00000000-0000-4000-8000-0000000000a1"
	bank.byID = map[string]store.User{
		dono: {ID: dono, Email: "ana@escola.test", Role: "atendente", Active: true},
	}
	h := routerForTest(t, nil, sessionConfig(), bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	bank.mu.Lock()
	bank.auditoria = []store.AuditEvent{
		{Acao: store.ActionConversationClaimExpired, Alvo: "0190a000-0000-7000-8000-000000000001", Motivo: dono},
		{AtorID: bank.user.ID, Acao: store.ActionUserRoleChanged, Alvo: dono, Motivo: "atendente → admin"},
	}
	bank.mu.Unlock()

	rec := login.enviar(h, http.MethodGet, "/api/v1/auditoria", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("esperava 200, veio %d (%s)", rec.Code, rec.Body.String())
	}
	var resposta listaResposta[api.AuditEntry]
	if err := json.Unmarshal(rec.Body.Bytes(), &resposta); err != nil {
		t.Fatalf("resposta inválida: %v (%s)", err, rec.Body.String())
	}
	porAcao := map[string]api.AuditEntry{}
	for _, e := range resposta.Data {
		porAcao[e.Action] = e
	}
	expirada := porAcao[store.ActionConversationClaimExpired]
	if expirada.MotivoEmail == nil || *expirada.MotivoEmail != "ana@escola.test" || expirada.Reason != dono {
		t.Fatalf("o dono da posse expirada deveria vir resolvido: %+v", expirada)
	}
	if troca := porAcao[store.ActionUserRoleChanged]; troca.MotivoEmail != nil {
		t.Fatalf("motivo que não é usuário não tem e-mail: %+v", troca)
	}
}

func TestListAuditComAtorInvalidoResponde400(t *testing.T) {
	bank := bankWithRole(t, "admin")
	h := routerForTest(t, nil, sessionConfig(), bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	rec := login.enviar(h, http.MethodGet, "/api/v1/auditoria?ator_id=nao-e-uuid", "")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("esperava 400, veio %d (%s)", rec.Code, rec.Body.String())
	}
	assertProblemCode(t, rec, "VALIDATION_FAILED")
}

func TestListAuditSemPapelAdminResponde403(t *testing.T) {
	bank := bankWithRole(t, "atendente")
	h := routerForTest(t, nil, sessionConfig(), bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	rec := login.enviar(h, http.MethodGet, "/api/v1/auditoria", "")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("esperava 403, veio %d (%s)", rec.Code, rec.Body.String())
	}
	assertProblemCode(t, rec, "FORBIDDEN")
}
