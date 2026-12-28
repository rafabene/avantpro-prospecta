package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/labstack/echo/v4"

	"github.com/rafabene/avantpro-prospecta/apps/api/internal/api"
	"github.com/rafabene/avantpro-prospecta/apps/api/internal/store"
)

// Politica é o que a API precisa da política da escola (#228): ler (a cada requisição, para valer
// sem restart) e substituir (o PUT do conjunto inteiro, numa transação com a auditoria).
type Politica interface {
	PoliticaDeAtendimento(ctx context.Context, loc *time.Location) (store.PoliticaDeAtendimento, error)
	SubstituirPoliticaDeAtendimento(ctx context.Context, faixas []store.Faixa, sla time.Duration, autor store.AuditEvent) error
}

// getPoliticaDeAtendimento atende GET /api/v1/politica-de-atendimento. Só admin (checado no
// middleware). A leitura é a cada requisição: mudar a política vale **sem restart**.
func (a *authenticator) getPoliticaDeAtendimento(c echo.Context) error {
	politica, err := a.politica.PoliticaDeAtendimento(c.Request().Context(), a.fuso)
	if err != nil {
		a.logger.ErrorContext(c.Request().Context(), "falha ao ler a política de atendimento", "error", err)
		return problem(c, http.StatusInternalServerError, "INTERNAL", "Não foi possível ler a política de atendimento.")
	}
	return c.JSON(http.StatusOK, recursoDaPolitica(politica))
}

// substituirPoliticaDeAtendimento atende PUT /api/v1/politica-de-atendimento. Só admin. É a
// substituição **completa** do conjunto — as faixas e o SLA —, e não operações por faixa: a tela
// edita a política toda, a validação é de uma vez, e o banco não fica meio-editado. O SLA é
// validado aqui (escalar, com o texto da tela); as faixas, no store, sobre o conjunto inteiro. O
// ator e o request_id vêm da requisição, e a auditoria entra na transação do store.
func (a *authenticator) substituirPoliticaDeAtendimento(c echo.Context) error {
	var body api.PoliticaDeAtendimento
	if err := c.Bind(&body); err != nil {
		return problem(c, http.StatusBadRequest, "VALIDATION_FAILED", "Não foi possível ler a política enviada.")
	}
	if body.SlaMinutos < 1 {
		return problemFields(c, "VALIDATION_FAILED", []erroDeCampo{{
			Campo: "sla_minutos", Codigo: "minimo", Mensagem: "O SLA precisa ser de pelo menos 1 minuto.",
		}})
	}

	faixas := make([]store.Faixa, 0, len(body.Faixas))
	for _, f := range body.Faixas {
		faixas = append(faixas, store.Faixa{
			DiaDaSemana: time.Weekday(f.DiaDaSemana), Inicio: f.Inicio, Fim: f.Fim,
		})
	}
	sla := time.Duration(body.SlaMinutos) * time.Minute
	autor := store.AuditEvent{AtorID: atorDaSessao(c), RequestID: c.Response().Header().Get(echo.HeaderXRequestID)}

	if err := a.politica.SubstituirPoliticaDeAtendimento(c.Request().Context(), faixas, sla, autor); err != nil {
		var invalida *store.PoliticaInvalida
		if errors.As(err, &invalida) {
			return problemaDaPolitica(c, invalida.Violacoes)
		}
		a.logger.ErrorContext(c.Request().Context(), "falha ao salvar a política de atendimento", "error", err)
		return problem(c, http.StatusInternalServerError, "INTERNAL", "Não foi possível salvar a política de atendimento.")
	}

	// Devolve a política **gravada**, relida: é a forma do recurso, e é o que a tela mostra.
	politica, err := a.politica.PoliticaDeAtendimento(c.Request().Context(), a.fuso)
	if err != nil {
		a.logger.ErrorContext(c.Request().Context(), "falha ao reler a política de atendimento", "error", err)
		return problem(c, http.StatusInternalServerError, "INTERNAL", "A política foi salva, mas não foi possível lê-la de volta.")
	}
	return c.JSON(http.StatusOK, recursoDaPolitica(politica))
}

// recursoDaPolitica traduz a política para o contrato: as faixas como minutos desde a meia-noite e
// o SLA em minutos. A ordem das faixas é a canônica (dia e início), a mesma em que o horário as
// guarda.
func recursoDaPolitica(p store.PoliticaDeAtendimento) api.PoliticaDeAtendimento {
	origem := p.Horario.Faixas()
	faixas := make([]api.FaixaDeAtendimento, 0, len(origem))
	for _, f := range origem {
		faixas = append(faixas, api.FaixaDeAtendimento{
			DiaDaSemana: int(f.DiaDaSemana), Inicio: f.Inicio, Fim: f.Fim,
		})
	}
	return api.PoliticaDeAtendimento{Faixas: faixas, SlaMinutos: int(p.SLA / time.Minute)}
}

// problemaDaPolitica traduz as violações para o `422` do contrato. O `code` do topo é o da
// primeira regra (o `code` decide o comportamento: corrigir o formulário e reenviar), e cada
// violação vira um `errors[]` com o campo do contrato e o texto para a tela. Como as faixas podem
// falhar por duas regras, o topo prioriza `HORARIO_INVALIDO` sobre `HORARIO_SOBREPOSTO` — sem
// prioridade, um mapa de índices por dia daria ordem não determinística.
func problemaDaPolitica(c echo.Context, violacoes []store.ViolacaoDaPolitica) error {
	codigo := "HORARIO_SOBREPOSTO"
	campos := make([]erroDeCampo, 0, len(violacoes))
	for _, v := range violacoes {
		if v.Codigo == "HORARIO_INVALIDO" {
			codigo = "HORARIO_INVALIDO"
		}
		campo := v.Campo
		if v.Indice >= 0 {
			campo = fmt.Sprintf("faixas[%d].%s", v.Indice, v.Campo)
		}
		campos = append(campos, erroDeCampo{Campo: campo, Codigo: v.Codigo, Mensagem: v.Mensagem})
	}
	return problemFieldsCom(c, http.StatusUnprocessableEntity, codigo, campos)
}
