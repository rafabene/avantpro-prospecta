package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"testing"

	"github.com/rafabene/avantpro-prospecta/apps/api/internal/api"
	"github.com/rafabene/avantpro-prospecta/apps/api/internal/whatsapp"
)

// catalogoDeTeste é o catálogo do canal: devolve os templates ou o erro que o teste pede.
type catalogoDeTeste struct {
	templates []whatsapp.Template
	err       error
	lidos     int
}

func (c *catalogoDeTeste) Templates(context.Context) ([]whatsapp.Template, error) {
	c.lidos++
	return c.templates, c.err
}

// catalogoPadrao tem um de cada: o enviável, o de marketing, o pendente e o de outra origem.
func catalogoPadrao() *catalogoDeTeste {
	return &catalogoDeTeste{templates: []whatsapp.Template{
		{
			ID: "tpl_visita", Nome: "retomar_visita", Categoria: "UTILITY", IdiomaMeta: "pt_BR",
			Corpo: "Olá {{nome}}, a visita de {{dia}} continua de pé?", Variaveis: []string{"nome", "dia"},
			StatusMeta: "APPROVED", Enviavel: true,
		},
		{
			ID: "tpl_promo", Nome: "matricula_aberta", Categoria: "MARKETING", IdiomaMeta: "pt_BR",
			Corpo: "As matrículas abriram!", StatusMeta: "APPROVED", Enviavel: true,
		},
		{ID: "tpl_pendente", Nome: "aguardando_meta", Categoria: "UTILITY", StatusMeta: "PENDING", Enviavel: false},
		{ID: "tpl_pilot", Nome: "so_no_pilot", Categoria: "UTILITY", Origem: "PILOT_STATUS", Enviavel: false},
	}}
}

func routerDeTemplate(t *testing.T, bank *fakeBanco, janela ConsultaDeJanela, envio EnvioDoCanal, catalogo CatalogoDoCanal) http.Handler {
	t.Helper()
	return NewRouter(sessionConfig(), slog.New(slog.NewTextHandler(io.Discard, nil)), bank,
		&Canal{Janela: janela, Envio: envio, Templates: catalogo}, nil)
}

func janelaFechada() *janelaDeTeste {
	return &janelaDeTeste{janela: whatsapp.Janela{Aberta: false, DoProvedor: true}}
}

// O catálogo mostra só o que o canal aceita enviar; o de marketing aparece, mas sem envio até
// haver opt-in.
func TestCatalogoDeTemplatesSoComOEnviavel(t *testing.T) {
	bank := bankWithRole(t, "atendente")
	h := routerDeTemplate(t, bank, janelaAberta(), &envioDeTeste{}, catalogoPadrao())
	login := loginAs(t, h, "dona@escola.test", testPassword)

	rec := login.enviar(h, http.MethodGet, "/api/v1/templates", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("esperava 200, veio %d (%s)", rec.Code, rec.Body.String())
	}
	var corpo struct {
		Data []api.Template `json:"data"`
		Meta struct {
			Total int `json:"total"`
		} `json:"meta"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &corpo); err != nil {
		t.Fatalf("resposta: %v", err)
	}
	if len(corpo.Data) != 2 || corpo.Meta.Total != 2 {
		t.Fatalf("pendente e de outra origem não aparecem: %s", rec.Body.String())
	}
	marketing, visita := corpo.Data[0], corpo.Data[1]
	if marketing.Nome != "matricula_aberta" || visita.Nome != "retomar_visita" {
		t.Fatalf("em ordem de nome: %s", rec.Body.String())
	}
	if visita.Categoria != api.CategoriaDeTemplateUtilidade || !visita.Enviavel || visita.Motivo != nil || visita.Idioma != "pt_BR" ||
		visita.Corpo != "Olá {{nome}}, a visita de {{dia}} continua de pé?" || len(visita.Variaveis) != 2 {
		t.Fatalf("o template de utilidade sai enviável, com o texto e as variáveis: %+v", visita)
	}
	if marketing.Categoria != api.CategoriaDeTemplateMarketing || marketing.Enviavel || marketing.Motivo == nil || *marketing.Motivo != api.SemOptIn {
		t.Fatalf("marketing não é enviável sem opt-in: %+v", marketing)
	}
	if marketing.Variaveis == nil {
		t.Fatalf("variáveis é lista, mesmo vazia: %s", rec.Body.String())
	}
}

func TestCatalogoDeTemplatesRecusas(t *testing.T) {
	t.Run("professora não usa a inbox", func(t *testing.T) {
		bank := bankWithRole(t, "professora")
		catalogo := catalogoPadrao()
		h := routerDeTemplate(t, bank, janelaAberta(), &envioDeTeste{}, catalogo)
		login := loginAs(t, h, "dona@escola.test", testPassword)

		rec := login.enviar(h, http.MethodGet, "/api/v1/templates", "")
		if rec.Code != http.StatusForbidden {
			t.Fatalf("esperava 403, veio %d", rec.Code)
		}
		if catalogo.lidos != 0 {
			t.Fatalf("o canal não é consultado")
		}
	})
	t.Run("sem canal ligado", func(t *testing.T) {
		bank := bankWithRole(t, "atendente")
		h := routerDeEnvio(t, bank, janelaAberta(), &envioDeTeste{})
		login := loginAs(t, h, "dona@escola.test", testPassword)

		rec := login.enviar(h, http.MethodGet, "/api/v1/templates", "")
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("esperava 503, veio %d", rec.Code)
		}
		assertProblemCode(t, rec, "CHANNEL_UNAVAILABLE")
	})
	t.Run("canal fora", func(t *testing.T) {
		bank := bankWithRole(t, "atendente")
		h := routerDeTemplate(t, bank, janelaAberta(), &envioDeTeste{}, &catalogoDeTeste{err: errors.New("timeout")})
		login := loginAs(t, h, "dona@escola.test", testPassword)

		rec := login.enviar(h, http.MethodGet, "/api/v1/templates", "")
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("esperava 503, veio %d", rec.Code)
		}
		assertProblemCode(t, rec, "PROVIDER_UNAVAILABLE")
	})
}

// Com a janela fechada, o template sai: pelo id do catálogo, com as variáveis, e a thread guarda o
// texto aprovado preenchido, o template e a categoria.
func TestEnvioDeTemplateComAJanelaFechada(t *testing.T) {
	bank := bankWithRole(t, "atendente")
	bank.conversa = conversaComDono(bank.user.ID)
	canal, janela := &envioDeTeste{}, janelaFechada()
	h := routerDeTemplate(t, bank, janela, canal, catalogoPadrao())
	login := loginAs(t, h, "dona@escola.test", testPassword)

	rec := login.enviarComChave(h, "composta-1",
		`{"template":{"nome":"retomar_visita","variaveis":{"nome":"Ana","dia":"sexta"}}}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("esperava 201, veio %d (%s)", rec.Code, rec.Body.String())
	}
	m := lerMensagemEnviada(t, rec)
	if m.Tipo != api.MensagemTipoTemplate || m.Corpo == nil || *m.Corpo != "Olá Ana, a visita de sexta continua de pé?" {
		t.Fatalf("o texto aprovado, preenchido: %s", rec.Body.String())
	}
	if m.Template == nil || m.Template.Nome != "retomar_visita" || m.Template.Categoria != api.CategoriaDeTemplateUtilidade {
		t.Fatalf("o template e a categoria: %s", rec.Body.String())
	}
	if m.Autor == nil || m.Autor.Id.String() != bank.user.ID {
		t.Fatalf("o autor é quem está na sessão: %s", rec.Body.String())
	}

	if len(canal.templates) != 1 || len(canal.pedidos) != 0 {
		t.Fatalf("um envio de template, nenhum de texto: %+v %+v", canal.templates, canal.pedidos)
	}
	pedido := canal.templates[0]
	if pedido.Template != "tpl_visita" || pedido.Variaveis["nome"] != "Ana" || pedido.Variaveis["dia"] != "sexta" ||
		pedido.Destino.Telefone != "+5511999999999" || pedido.ChaveDeIdempotencia == "composta-1" {
		t.Fatalf("o envio ao canal: %+v", pedido)
	}
	if janela.consultadas != 0 {
		t.Fatalf("o template não olha a janela: %d consultas", janela.consultadas)
	}
	gravado := bank.pedidosDeEnvio[0]
	if gravado.Template == nil || gravado.Template.Nome != "retomar_visita" || gravado.Template.Categoria != "UTILITY" ||
		gravado.AutorID != bank.user.ID {
		t.Fatalf("o banco grava autor, template e categoria: %+v", gravado)
	}
}

// O que o catálogo e as variáveis recusam, recusa antes do canal e do banco.
func TestEnvioDeTemplateRecusadoAntesDoCanal(t *testing.T) {
	casos := []struct {
		nome   string
		corpo  string
		status int
		codigo string
		campo  string
	}{
		{"fora do catálogo", `{"template":{"nome":"nao_existe"}}`, http.StatusUnprocessableEntity, "TEMPLATE_NAO_APROVADO", ""},
		{"pendente", `{"template":{"nome":"aguardando_meta"}}`, http.StatusUnprocessableEntity, "TEMPLATE_NAO_APROVADO", ""},
		{"de outra origem", `{"template":{"nome":"so_no_pilot"}}`, http.StatusUnprocessableEntity, "TEMPLATE_NAO_APROVADO", ""},
		{"marketing sem opt-in", `{"template":{"nome":"matricula_aberta"}}`, http.StatusUnprocessableEntity, "CLIENTE_SEM_OPT_IN", ""},
		{"variável faltando", `{"template":{"nome":"retomar_visita","variaveis":{"nome":"Ana"}}}`,
			http.StatusUnprocessableEntity, "REQUIRED_FIELD", "template.variaveis.dia"},
		{"sem variáveis", `{"template":{"nome":"retomar_visita"}}`,
			http.StatusUnprocessableEntity, "REQUIRED_FIELD", "template.variaveis.nome"},
		{"variável em branco", `{"template":{"nome":"retomar_visita","variaveis":{"nome":" ","dia":"sexta"}}}`,
			http.StatusUnprocessableEntity, "REQUIRED_FIELD", "template.variaveis.nome"},
		{"variável que o template não tem", `{"template":{"nome":"retomar_visita","variaveis":{"nome":"Ana","dia":"sexta","hora":"18h"}}}`,
			http.StatusBadRequest, "VALIDATION_FAILED", "template.variaveis.hora"},
		{"quebra de linha", `{"template":{"nome":"retomar_visita","variaveis":{"nome":"Ana\nMaria","dia":"sexta"}}}`,
			http.StatusBadRequest, "VALIDATION_FAILED", "template.variaveis.nome"},
		{"texto e template", `{"texto":"oi","template":{"nome":"retomar_visita"}}`, http.StatusBadRequest, "VALIDATION_FAILED", ""},
		{"nem texto nem template", `{}`, http.StatusUnprocessableEntity, "REQUIRED_FIELD", ""},
	}
	for _, caso := range casos {
		t.Run(caso.nome, func(t *testing.T) {
			bank := bankWithRole(t, "atendente")
			bank.conversa = conversaComDono(bank.user.ID)
			canal := &envioDeTeste{}
			h := routerDeTemplate(t, bank, janelaFechada(), canal, catalogoPadrao())
			login := loginAs(t, h, "dona@escola.test", testPassword)

			rec := login.enviarComChave(h, "composta-1", caso.corpo)
			if rec.Code != caso.status {
				t.Fatalf("esperava %d, veio %d (%s)", caso.status, rec.Code, rec.Body.String())
			}
			assertProblemCode(t, rec, caso.codigo)
			if caso.campo != "" {
				var problema struct {
					Errors []struct {
						Field string `json:"field"`
					} `json:"errors"`
				}
				_ = json.Unmarshal(rec.Body.Bytes(), &problema)
				if len(problema.Errors) == 0 || problema.Errors[0].Field != caso.campo {
					t.Fatalf("o campo %s em errors[]: %s", caso.campo, rec.Body.String())
				}
			}
			if len(canal.templates) != 0 || len(canal.pedidos) != 0 || len(bank.pedidosDeEnvio) != 0 {
				t.Fatalf("nada vai ao canal nem ao banco: %+v %+v", canal.templates, bank.pedidosDeEnvio)
			}
		})
	}
}

// O canal pode tirar a aprovação entre o catálogo e o envio: a recusa dele vira a mesma do catálogo.
func TestEnvioDeTemplateRecusadoPeloCanal(t *testing.T) {
	casos := []struct {
		codigoDoCanal string
		status        int
		codigo        string
	}{
		{"META_TEMPLATE_NOT_APPROVED", http.StatusUnprocessableEntity, "TEMPLATE_NAO_APROVADO"},
		{"TEMPLATE_NOT_FOUND", http.StatusUnprocessableEntity, "TEMPLATE_NAO_APROVADO"},
		{"WHATSAPP_INSTANCE_NOT_CONNECTED", http.StatusServiceUnavailable, "CHANNEL_UNAVAILABLE"},
	}
	for _, caso := range casos {
		t.Run(caso.codigoDoCanal, func(t *testing.T) {
			bank := bankWithRole(t, "atendente")
			bank.conversa = conversaComDono(bank.user.ID)
			canal := &envioDeTeste{err: &whatsapp.ProviderError{Status: http.StatusBadRequest, Codigo: caso.codigoDoCanal}}
			h := routerDeTemplate(t, bank, janelaFechada(), canal, catalogoPadrao())
			login := loginAs(t, h, "dona@escola.test", testPassword)

			rec := login.enviarComChave(h, "composta-1",
				`{"template":{"nome":"retomar_visita","variaveis":{"nome":"Ana","dia":"sexta"}}}`)
			if rec.Code != caso.status {
				t.Fatalf("esperava %d, veio %d (%s)", caso.status, rec.Code, rec.Body.String())
			}
			assertProblemCode(t, rec, caso.codigo)
			if len(bank.enviadas) != 0 {
				t.Fatalf("a recusa do canal não grava")
			}
		})
	}
}

func TestEnvioDeTemplateComOCanalFora(t *testing.T) {
	bank := bankWithRole(t, "atendente")
	bank.conversa = conversaComDono(bank.user.ID)
	canal := &envioDeTeste{}
	h := routerDeTemplate(t, bank, janelaFechada(), canal, &catalogoDeTeste{err: errors.New("timeout")})
	login := loginAs(t, h, "dona@escola.test", testPassword)

	rec := login.enviarComChave(h, "composta-1", `{"template":{"nome":"retomar_visita","variaveis":{"nome":"Ana","dia":"sexta"}}}`)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("esperava 503, veio %d (%s)", rec.Code, rec.Body.String())
	}
	assertProblemCode(t, rec, "PROVIDER_UNAVAILABLE")
	if len(canal.templates) != 0 {
		t.Fatalf("sem catálogo, nada sai")
	}
}

// O preço do template é configuração (ADR-001), e o catálogo o devolve pela categoria do template —
// inclusive o **nulo** de quem não tem preço configurado, que é o caso de `autenticacao` aqui.
func TestCatalogoDeTemplatesTrazOCustoDaCategoria(t *testing.T) {
	bank := bankWithRole(t, "atendente")
	catalogo := &catalogoDeTeste{templates: []whatsapp.Template{
		{ID: "t1", Nome: "promo", Categoria: "MARKETING", StatusMeta: "APPROVED", Enviavel: true},
		{ID: "t2", Nome: "visita", Categoria: "UTILITY", StatusMeta: "APPROVED", Enviavel: true},
		{ID: "t3", Nome: "codigo", Categoria: "AUTHENTICATION", StatusMeta: "APPROVED", Enviavel: true},
		{ID: "t4", Nome: "novidade", Categoria: "CATEGORIA_QUE_NAO_CONHECEMOS", StatusMeta: "APPROVED", Enviavel: true},
	}}
	h := routerDeTemplate(t, bank, janelaAberta(), &envioDeTeste{}, catalogo)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	rec := login.enviar(h, http.MethodGet, "/api/v1/templates", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("esperava 200, veio %d (%s)", rec.Code, rec.Body.String())
	}
	var corpo struct {
		Data []api.Template `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &corpo); err != nil {
		t.Fatalf("resposta: %v", err)
	}
	custos := map[string]*int{}
	for _, tpl := range corpo.Data {
		custos[tpl.Nome] = tpl.CustoCentavos
	}
	if len(custos) != 4 {
		t.Fatalf("os quatro templates deveriam estar no catálogo: %s", rec.Body.String())
	}
	for nome, esperado := range map[string]int{"promo": 35, "visita": 8} {
		if custos[nome] == nil || *custos[nome] != esperado {
			t.Fatalf("custo de %s: esperava %d centavos, veio %v", nome, esperado, custos[nome])
		}
	}
	for _, nome := range []string{"codigo", "novidade"} {
		if custos[nome] != nil {
			t.Fatalf("%s não tem preço configurado: o custo deveria ser nulo, veio %d", nome, *custos[nome])
		}
	}
}
