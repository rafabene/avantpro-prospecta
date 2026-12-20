package httpapi

import (
	"net/http"
	"strings"
	"testing"

	"github.com/rafabene/avantpro-prospecta/apps/api/internal/store"
)

// eventoDe acha o evento de uma ação no fake, do mais recente para o mais antigo.
func eventoDe(bank *fakeBanco, acao string) (store.AuditEvent, bool) {
	bank.mu.Lock()
	defer bank.mu.Unlock()
	for i := len(bank.auditoria) - 1; i >= 0; i-- {
		if bank.auditoria[i].Acao == acao {
			return bank.auditoria[i], true
		}
	}
	return store.AuditEvent{}, false
}

func TestCadastroDeUsuarioGravaAuditoria(t *testing.T) {
	bank := bankWithRole(t, "admin")
	h := routerForTest(t, nil, sessionConfig(), bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	// O motivo é dado da operação, não anotação de quem chama: o servidor registra o ato,
	// e texto livre do cliente não entra em registro probatório.
	rec := login.enviar(h, http.MethodPost, "/api/v1/users",
		`{"email":"nova@escola.test","role":"atendente","reason":"texto que o cliente mandou"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("esperava 201, veio %d (%s)", rec.Code, rec.Body.String())
	}

	evento, ok := eventoDe(bank, store.ActionUserCreated)
	if !ok {
		t.Fatal("cadastro é ação privilegiada: precisa gravar auditoria")
	}
	if evento.Motivo != "" {
		t.Fatalf("motivo do cliente não pode virar prova: %+v", evento)
	}
	if evento.AtorID != bank.user.ID {
		t.Fatalf("o ator vem da sessão, não do corpo: %+v", evento)
	}
	if evento.Alvo == "" {
		t.Fatal("auditoria sem alvo não diz sobre quem o ato foi")
	}
	if evento.RequestID == "" {
		t.Fatal("auditoria precisa do request_id para cruzar com o log")
	}
}

func TestResetDeSenhaGravaAuditoria(t *testing.T) {
	bank := bankWithRole(t, "admin")
	bank.byID = map[string]store.User{
		"alvo-1": {ID: "alvo-1", Email: "alvo@escola.test", Role: "atendente", Active: true},
	}
	h := routerForTest(t, nil, sessionConfig(), bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	rec := login.enviar(h, http.MethodPost, "/api/v1/users/alvo-1/password", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("esperava 200, veio %d (%s)", rec.Code, rec.Body.String())
	}

	evento, ok := eventoDe(bank, store.ActionUserPasswordReset)
	if !ok {
		t.Fatal("reset de senha é ação privilegiada: precisa gravar auditoria")
	}
	if evento.Alvo != "alvo-1" || evento.AtorID != bank.user.ID {
		t.Fatalf("evento inesperado: %+v", evento)
	}
}

func TestTrocaDeSenhaGravaAuditoria(t *testing.T) {
	bank := bankWithRole(t, "admin")
	h := routerForTest(t, nil, sessionConfig(), bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	rec := login.enviar(h, http.MethodPut, "/api/v1/users/me/password",
		`{"current_password":"`+testPassword+`","password":"`+senhaNovaValida+`"}`)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("esperava 204, veio %d (%s)", rec.Code, rec.Body.String())
	}

	evento, ok := eventoDe(bank, store.ActionPasswordChanged)
	if !ok {
		t.Fatal("troca de senha precisa de linha do tempo")
	}
	if evento.AtorID != bank.user.ID || evento.Alvo != bank.user.ID {
		t.Fatalf("quem troca é o ator e o alvo: %+v", evento)
	}
}

// A troca do primeiro acesso é ação própria: é ela que prova que a senha temporária foi
// substituída — o controle que a ADR-018 exige.
func TestTrocaNoPrimeiroAcessoGravaAcaoPropria(t *testing.T) {
	bank := bankWithRole(t, "admin")
	bank.user.MustChangePassword = true
	h := routerForTest(t, nil, sessionConfig(), bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	rec := login.enviar(h, http.MethodPut, "/api/v1/users/me/password",
		`{"current_password":"`+testPassword+`","password":"`+senhaNovaValida+`"}`)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("esperava 204, veio %d (%s)", rec.Code, rec.Body.String())
	}

	if _, ok := eventoDe(bank, store.ActionFirstAccessPasswordChanged); !ok {
		t.Fatal("troca forçada precisa de ação própria: é a prova do controle")
	}
	if _, ok := eventoDe(bank, store.ActionPasswordChanged); ok {
		t.Fatal("troca forçada não é troca comum")
	}
}

func TestLoginBemSucedidoGravaAuditoriaEUltimoLogin(t *testing.T) {
	bank := bankWithRole(t, "admin")
	h := routerForTest(t, nil, sessionConfig(), bank)

	loginAs(t, h, "dona@escola.test", testPassword)

	evento, ok := eventoDe(bank, store.ActionLoginSucceeded)
	if !ok {
		t.Fatal("acesso precisa de linha do tempo: a linha da sessão morre no logout")
	}
	if evento.AtorID != bank.user.ID {
		t.Fatalf("ator inesperado: %+v", evento)
	}

	bank.mu.Lock()
	defer bank.mu.Unlock()
	if bank.ultimoLogin.IsZero() {
		t.Fatal("último login precisa ser marcado: a ADR-018 prevê esse dado")
	}
}

// Um 403 só diz "proibido"; a prova precisa dizer se foi CSRF, papel, origem ou senha
// temporária pendente.
func TestNegativaDistingueACausa(t *testing.T) {
	bank := bankWithRole(t, "admin")
	h := routerForTest(t, nil, sessionConfig(), bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	rec := login.semCSRF(h, http.MethodPut, "/api/v1/users/me/password",
		`{"current_password":"`+testPassword+`","password":"`+senhaNovaValida+`"}`)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("esperava 403, veio %d (%s)", rec.Code, rec.Body.String())
	}

	if _, ok := eventoDe(bank, store.ActionForbiddenCSRF); !ok {
		t.Fatal("a causa foi CSRF, e a auditoria precisa dizer isso")
	}
	if _, ok := eventoDe(bank, store.ActionForbidden); ok {
		t.Fatal("negativa com causa conhecida não vira o genérico")
	}
}

func TestNegativaGravaAuditoria(t *testing.T) {
	bank := bankWithRole(t, "professora")
	h := routerForTest(t, nil, sessionConfig(), bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	// Professora não gerencia usuário.
	rec := login.enviar(h, http.MethodPost, "/api/v1/users",
		`{"email":"nova@escola.test","role":"atendente","reason":"tentativa"}`)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("esperava 403, veio %d (%s)", rec.Code, rec.Body.String())
	}

	evento, ok := eventoDe(bank, store.ActionForbidden)
	if !ok {
		t.Fatal("403 é evento auditado, não só log (padrão de segurança)")
	}
	if evento.Alvo != "/api/v1/users" {
		t.Fatalf("o alvo diz o que foi tentado: %+v", evento)
	}
	// Papel sem a ação é a negativa genérica: sem causa mais específica, é "proibido".
	if evento.AtorID != bank.user.ID {
		t.Fatalf("o ator deveria ser quem tentou: %+v", evento)
	}
}

func TestFalhaDeLoginGravaOEmailAlegado(t *testing.T) {
	bank := bankWithRole(t, "admin")
	h := routerForTest(t, nil, sessionConfig(), bank)

	rec := sendRequest(h, http.MethodPost, "/api/v1/login",
		loginBody(t, "dona@escola.test", "senha-errada-12345"), nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("esperava 401, veio %d (%s)", rec.Code, rec.Body.String())
	}

	evento, ok := eventoDe(bank, store.ActionLoginFailed)
	if !ok {
		t.Fatal("falha de login é evento auditado")
	}
	if evento.AtorID != "" {
		t.Fatalf("quem falhou não chegou a ser ninguém: %+v", evento)
	}
	// A auditoria registra o endereço **alegado**, em claro: é ele que responde "que conta
	// está sendo sondada". Quem guarda o hash é o log, que tem leitura ampla.
	if evento.Alvo != "dona@escola.test" {
		t.Fatalf("alvo deveria ser o endereço alegado, veio %q", evento.Alvo)
	}
}

func TestEmailAcimaDoTetoEhRecusado(t *testing.T) {
	bank := bankWithRole(t, "admin")
	h := routerForTest(t, nil, sessionConfig(), bank)

	// Endereço alegado vai para a prova, então cliente anônimo não escreve textão nela.
	longo := strings.Repeat("a", 250) + "@escola.test"
	rec := sendRequest(h, http.MethodPost, "/api/v1/login", loginBody(t, longo, testPassword), nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("esperava 400, veio %d (%s)", rec.Code, rec.Body.String())
	}

	bank.mu.Lock()
	defer bank.mu.Unlock()
	if len(bank.auditoria) != 0 {
		t.Fatalf("endereço recusado não vira evento: %+v", bank.auditoria)
	}
}

// TestAuditoriaNaoGuardaSegredoNemLixo varre tudo o que foi gravado: senha e token nunca
// entram, e nenhum evento sai sem ação.
func TestAuditoriaNaoGuardaSegredoNemLixo(t *testing.T) {
	bank := bankWithRole(t, "atendente")
	h := routerForTest(t, nil, sessionConfig(), bank)

	login := loginAs(t, h, "dona@escola.test", testPassword)
	login.semCSRF(h, http.MethodPost, "/api/v1/users", `{"email":"nova@escola.test","role":"admin"}`)
	sendRequest(h, http.MethodPost, "/api/v1/login", loginBody(t, "dona@escola.test", "senha-errada-12345"), nil)

	bank.mu.Lock()
	defer bank.mu.Unlock()
	if len(bank.auditoria) == 0 {
		t.Fatal("nada foi auditado: o teste passaria sem verificar nada")
	}
	for _, evento := range bank.auditoria {
		if evento.Acao == "" {
			t.Fatalf("evento sem ação: %+v", evento)
		}
		for campo, valor := range map[string]string{
			"ator": evento.AtorID, "alvo": evento.Alvo, "motivo": evento.Motivo,
		} {
			if strings.Contains(valor, "senha-") || strings.Contains(valor, login.csrf) || strings.Contains(valor, login.sessao.Value) {
				t.Fatalf("auditoria guardou segredo no %s: %q", campo, valor)
			}
		}
	}
}
