package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"

	"github.com/rafabene/avantpro-prospecta/apps/api/internal/api"
	"github.com/rafabene/avantpro-prospecta/apps/api/internal/store"
)

// Leads é o que a API precisa da qualificação (#265): criar o funil de um contato sobre um aluno,
// ler, e corrigir o que a conversa deixou — o nome do aluno, quem escreve e o dono. A `etapa` fica de
// fora: ela muda pelo ato que a causa, com autor (`store.MudarEtapa`), e não por uma rota própria.
type Leads interface {
	CriarLead(ctx context.Context, novo store.NovoLead) (store.Lead, error)
	LeadPorID(ctx context.Context, id string) (store.Lead, error)
	AtualizarLead(ctx context.Context, id string, alt store.AlteracaoDeLead) (store.Lead, error)
}

// limiteDoNomeDoAluno é o teto do nome de quem dança. Existe para o nome não virar um texto livre de
// tamanho arbitrário no banco; o contrato declara o mesmo limite.
const limiteDoNomeDoAluno = 120

// criarLead atende POST /api/v1/leads. Só admin e atendente (checado no middleware). É o caminho de
// escrita do dado que o `boas_vindas` pede: o aluno (nome e idade) e quem escreve, que a entrada
// define a partir da resposta — e que quem atende corrige depois. **O motor da entrada (F1.4) não
// existe**: hoje quem alcança esta rota é a correção do atendente, e o bot a chamará quando souber a
// resposta.
func (a *authenticator) criarLead(c echo.Context) error {
	var body api.CreateLeadBody
	if err := c.Bind(&body); err != nil {
		return problem(c, http.StatusBadRequest, "VALIDATION_FAILED", "Não foi possível ler os dados enviados.")
	}

	// Estrutura e forma primeiro, todas de uma vez: campo ausente ou malformado é `400` com `errors[]`
	// (padrão de erros). A regra do conjunto fechado do `quem_escreve` é do store, e vira `422`.
	if campos := validarAlunoNovo(body.Aluno); len(campos) > 0 {
		return problemFields(c, "VALIDATION_FAILED", campos)
	}
	contatoID := strings.TrimSpace(body.ContatoId)
	if contatoID == "" {
		return problemFields(c, "VALIDATION_FAILED", []erroDeCampo{{
			Campo: "contato_id", Codigo: "REQUIRED", Mensagem: "Informe o contato do lead.",
		}})
	}
	if _, err := uuid.Parse(contatoID); err != nil {
		return problemFields(c, "VALIDATION_FAILED", []erroDeCampo{{
			Campo: "contato_id", Codigo: "INVALID_FORMAT", Mensagem: "O contato precisa ser um id válido.",
		}})
	}

	sessao, ok := sessaoDoContexto(c)
	if !ok {
		return problem(c, http.StatusUnauthorized, "UNAUTHENTICATED", "Sua sessão expirou. Entre de novo.")
	}
	novo := store.NovoLead{
		Autor:      store.AutorUsuario(sessao.UserID),
		ContatoID:  contatoID,
		AlunoNome:  strings.TrimSpace(body.Aluno.Nome),
		AlunoIdade: body.Aluno.Idade,
	}
	if body.QuemEscreve != nil {
		quem := string(*body.QuemEscreve)
		novo.QuemEscreve = &quem
	}

	lead, err := a.leads.CriarLead(c.Request().Context(), novo)
	var invalido *store.LeadInvalido
	switch {
	case errors.As(err, &invalido):
		return problemaDoLead(c, invalido.Violacoes)
	case errors.Is(err, store.ErrNotFound):
		return problem(c, http.StatusNotFound, "NOT_FOUND", "Contato não encontrado.")
	case err != nil:
		a.logger.ErrorContext(c.Request().Context(), "falha ao criar o lead", "error", err)
		return problem(c, http.StatusInternalServerError, "INTERNAL", "Não foi possível criar o lead.")
	}

	c.Response().Header().Set(echo.HeaderLocation, "/api/v1/leads/"+lead.ID)
	return c.JSON(http.StatusCreated, recursoDoLead(lead))
}

// getLead atende GET /api/v1/leads/{id}. A leitura é de quem atende: é o estado da qualificação que a
// inbox mostra.
func (a *authenticator) getLead(c echo.Context) error {
	id := c.Param("id")
	// Id que não é uuid não chega ao banco: `where id = $1` com texto inválido viraria erro de sintaxe
	// e `500`. Para o cliente, lead inexistente e id malformado são a mesma coisa.
	if _, err := uuid.Parse(id); err != nil {
		return problem(c, http.StatusNotFound, "NOT_FOUND", "Lead não encontrado.")
	}

	lead, err := a.leads.LeadPorID(c.Request().Context(), id)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return problem(c, http.StatusNotFound, "NOT_FOUND", "Lead não encontrado.")
	case err != nil:
		a.logger.ErrorContext(c.Request().Context(), "falha ao ler o lead", "error", err)
		return problem(c, http.StatusInternalServerError, "INTERNAL", "Não foi possível ler o lead.")
	}
	return c.JSON(http.StatusOK, recursoDoLead(lead))
}

// atualizarLead atende PATCH /api/v1/leads/{id}. Só admin e atendente. Atualização **parcial**: só o
// que vem no corpo muda, e é o que faz a correção do atendente valer só para o que ele corrigiu. A
// `etapa` não entra — as transições são da F1.4 e de quem atende, com autor (ADR-010).
func (a *authenticator) atualizarLead(c echo.Context) error {
	id := c.Param("id")
	if _, err := uuid.Parse(id); err != nil {
		return problem(c, http.StatusNotFound, "NOT_FOUND", "Lead não encontrado.")
	}

	var body api.UpdateLeadBody
	if err := c.Bind(&body); err != nil {
		return problem(c, http.StatusBadRequest, "VALIDATION_FAILED", "Não foi possível ler os dados enviados.")
	}
	if body.QuemEscreve == nil && body.Aluno == nil && body.DonoId == nil {
		return problem(c, http.StatusBadRequest, "VALIDATION_FAILED", "Informe quem escreve, o aluno ou o dono a corrigir.")
	}
	if body.Aluno != nil {
		if campos := validarAlunoCorrigido(*body.Aluno); len(campos) > 0 {
			return problemFields(c, "VALIDATION_FAILED", campos)
		}
	}

	if body.DonoId != nil {
		if _, err := uuid.Parse(*body.DonoId); err != nil {
			return problemFields(c, "VALIDATION_FAILED", []erroDeCampo{{
				Campo: "dono_id", Codigo: "INVALID_FORMAT", Mensagem: "O dono precisa ser um id válido.",
			}})
		}
	}

	alt := store.AlteracaoDeLead{DonoID: body.DonoId}
	if body.QuemEscreve != nil {
		quem := string(*body.QuemEscreve)
		alt.QuemEscreve = &quem
	}
	if body.Aluno != nil {
		alt.AlunoNome = body.Aluno.Nome
		alt.AlunoIdade = body.Aluno.Idade
	}

	lead, err := a.leads.AtualizarLead(c.Request().Context(), id, alt)
	var invalido *store.LeadInvalido
	switch {
	case errors.As(err, &invalido):
		return problemaDoLead(c, invalido.Violacoes)
	case errors.Is(err, store.ErrNotFound):
		return problem(c, http.StatusNotFound, "NOT_FOUND", "Lead não encontrado.")
	case err != nil:
		a.logger.ErrorContext(c.Request().Context(), "falha ao corrigir o lead", "error", err)
		return problem(c, http.StatusInternalServerError, "INTERNAL", "Não foi possível corrigir o lead.")
	}
	return c.JSON(http.StatusOK, recursoDoLead(lead))
}

// validarAlunoNovo confere a forma do aluno na criação: o nome é obrigatório (nenhuma mensagem que cite
// o aluno sai sem ele) e a idade, quando vem, é uma faixa. A regra de **quem escreve** não está aqui: é
// conjunto fechado do domínio, e vira `422` no store.
func validarAlunoNovo(aluno api.AlunoNovo) []erroDeCampo {
	var campos []erroDeCampo
	switch nome := strings.TrimSpace(aluno.Nome); {
	case nome == "":
		campos = append(campos, erroDeCampo{
			Campo: "aluno.nome", Codigo: "REQUIRED", Mensagem: "Informe o nome de quem vai dançar.",
		})
	case len([]rune(nome)) > limiteDoNomeDoAluno:
		campos = append(campos, erroDeCampo{
			Campo: "aluno.nome", Codigo: "TOO_LONG", Mensagem: "O nome do aluno é longo demais.",
		})
	}
	if aluno.Idade != nil && (*aluno.Idade < 0 || *aluno.Idade > 120) {
		campos = append(campos, erroDeCampo{
			Campo: "aluno.idade", Codigo: "INVALID_VALUE", Mensagem: "A idade precisa estar entre 0 e 120.",
		})
	}
	return campos
}

// validarAlunoCorrigido confere a forma do aluno na correção: os dois campos são opcionais — o que não
// vem não muda —, e o que vem precisa ser válido.
func validarAlunoCorrigido(aluno api.AlunoCorrecao) []erroDeCampo {
	var campos []erroDeCampo
	if aluno.Nome != nil {
		switch nome := strings.TrimSpace(*aluno.Nome); {
		case nome == "":
			campos = append(campos, erroDeCampo{
				Campo: "aluno.nome", Codigo: "REQUIRED", Mensagem: "O nome do aluno não pode ficar vazio.",
			})
		case len([]rune(nome)) > limiteDoNomeDoAluno:
			campos = append(campos, erroDeCampo{
				Campo: "aluno.nome", Codigo: "TOO_LONG", Mensagem: "O nome do aluno é longo demais.",
			})
		}
	}
	if aluno.Idade != nil && (*aluno.Idade < 0 || *aluno.Idade > 120) {
		campos = append(campos, erroDeCampo{
			Campo: "aluno.idade", Codigo: "INVALID_VALUE", Mensagem: "A idade precisa estar entre 0 e 120.",
		})
	}
	return campos
}

// problemaDoLead traduz as violações para o `422` do contrato, com o campo e o texto de cada uma. O
// `code` do topo é o da primeira violação.
func problemaDoLead(c echo.Context, violacoes []store.ViolacaoDoLead) error {
	campos := make([]erroDeCampo, 0, len(violacoes))
	codigo := violacoes[0].Codigo
	for _, v := range violacoes {
		campos = append(campos, erroDeCampo{Campo: v.Campo, Codigo: v.Codigo, Mensagem: v.Mensagem})
	}
	return problemFieldsCom(c, http.StatusUnprocessableEntity, codigo, campos)
}

// recursoDoLead traduz o lead do banco para o contrato. `quem_escreve` e a idade **ausentes** são o
// dado que ainda não veio — a entrada não respondeu, ou a idade não foi perguntada —, e é assim que a
// tela sabe que não há resposta a mostrar.
func recursoDoLead(lead store.Lead) api.Lead {
	recurso := api.Lead{
		Id:        uuid.MustParse(lead.ID),
		ContatoId: uuid.MustParse(lead.ContatoID),
		Etapa:     api.LeadEtapa(lead.Etapa),
		Aluno: api.AlunoDoLead{
			Id:   uuid.MustParse(lead.AlunoID),
			Nome: lead.Aluno.Nome,
		},
	}
	if lead.Aluno.Idade != nil {
		idade := *lead.Aluno.Idade
		recurso.Aluno.Idade = &idade
	}
	if lead.QuemEscreve != nil {
		quem := api.QuemEscreve(*lead.QuemEscreve)
		recurso.QuemEscreve = &quem
	}
	if lead.Origem != nil {
		origem := api.LeadOrigem(*lead.Origem)
		recurso.Origem = &origem
	}
	recurso.Campanha = lead.Campanha
	if lead.DonoID != nil {
		dono := uuid.MustParse(*lead.DonoID)
		recurso.DonoId = &dono
	}
	return recurso
}
