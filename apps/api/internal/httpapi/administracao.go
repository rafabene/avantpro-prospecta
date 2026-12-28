package httpapi

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/rafabene/avantpro-prospecta/apps/api/internal/api"
	"github.com/rafabene/avantpro-prospecta/apps/api/internal/store"
)

// A paginação do contrato: `page`/`per_page` com padrão 20 e teto 100 (padrão de API). O
// servidor sanea os dois — o cliente pode pedir qualquer coisa, e o teto é nosso.
const (
	paginaPadrao = 20
	paginaMaxima = 100
)

// pagina é o par (page, per_page) já saneado, com o deslocamento pronto para o SQL.
type pagina struct {
	numero       int
	porPagina    int
	deslocamento int
}

func paginar(page, perPage *int) pagina {
	numero := 1
	if page != nil && *page > 0 {
		numero = *page
	}
	tamanho := paginaPadrao
	if perPage != nil && *perPage > 0 {
		tamanho = *perPage
	}
	if tamanho > paginaMaxima {
		tamanho = paginaMaxima
	}
	return pagina{numero: numero, porPagina: tamanho, deslocamento: (numero - 1) * tamanho}
}

// A leitura dos parâmetros de consulta é à mão (`c.QueryParam`), e não por `c.Bind`: o
// gerador marca os parâmetros com `form:`, e o binder do Echo só lê a query pelos tags
// `query:`. Bind silencioso que não bind a é pior que ler explícito.

// paginacaoDaConsulta lê `page`/`per_page`, com os defaults e o teto do contrato. Devolve
// `false` para valor não numérico, e o handler responde 400.
func paginacaoDaConsulta(c echo.Context) (pagina, bool) {
	numero, ok := inteiroDaConsulta(c, "page")
	if !ok {
		return pagina{}, false
	}
	tamanho, ok := inteiroDaConsulta(c, "per_page")
	if !ok {
		return pagina{}, false
	}
	return paginar(numero, tamanho), true
}

func inteiroDaConsulta(c echo.Context, nome string) (*int, bool) {
	bruto := c.QueryParam(nome)
	if bruto == "" {
		return nil, true
	}
	valor, err := strconv.Atoi(bruto)
	if err != nil {
		return nil, false
	}
	return &valor, true
}

// lista é o envelope de coleção do contrato: `data` + `meta`. `data` nunca sai nulo — lista
// vazia é `[]`, e o front não precisa distinguir "sem item" de "sem resposta".
type lista[T any] struct {
	Data []T            `json:"data"`
	Meta api.Pagination `json:"meta"`
}

func (p pagina) meta(total int) api.Pagination {
	return api.Pagination{Page: p.numero, PerPage: p.porPagina, Total: total}
}

// resumoDoUsuario traduz a linha do banco para o recurso do contrato, sem hash de senha nem
// token. O e-mail do próprio usuário do sistema não é PII de contato: é o que a tela mostra.
func resumoDoUsuario(u store.User) api.UserSummary {
	return api.UserSummary{
		Id:          openapi_types.UUID(uuid.MustParse(u.ID)),
		Email:       openapi_types.Email(u.Email),
		Role:        api.Role(u.Role),
		Active:      u.Active,
		LastLoginAt: u.LastLoginAt,
	}
}

// listUsers atende GET /api/v1/users. Só admin (checado no middleware).
func (a *authenticator) listUsers(c echo.Context) error {
	p, ok := paginacaoDaConsulta(c)
	if !ok {
		return problem(c, http.StatusBadRequest, "VALIDATION_FAILED", "Os parâmetros de paginação precisam ser números.")
	}

	filtro := store.UserFiltro{Limit: p.porPagina, Offset: p.deslocamento}
	// Papel é decisão de negócio, não consulta livre: valor fora do CHECK seria erro de SQL,
	// e responder 500 por um filtro de tela seria culpar o servidor pelo pedido.
	if papel := c.QueryParam("role"); papel != "" {
		if !papeisValidos[papel] {
			return problem(c, http.StatusBadRequest, "VALIDATION_FAILED", "Papel inválido: use admin, atendente ou professora.")
		}
		filtro.Role = papel
	}
	if bruto := c.QueryParam("ativo"); bruto != "" {
		ativo, err := strconv.ParseBool(bruto)
		if err != nil {
			return problem(c, http.StatusBadRequest, "VALIDATION_FAILED", "O filtro de situação aceita true ou false.")
		}
		filtro.Ativo = &ativo
	}

	usuarios, total, err := a.users.ListUsers(c.Request().Context(), filtro)
	if err != nil {
		a.logger.ErrorContext(c.Request().Context(), "falha ao listar usuários", "error", err)
		return problem(c, http.StatusInternalServerError, "INTERNAL", "Não foi possível listar os usuários.")
	}

	data := make([]api.UserSummary, 0, len(usuarios))
	for _, u := range usuarios {
		data = append(data, resumoDoUsuario(u))
	}
	return c.JSON(http.StatusOK, lista[api.UserSummary]{Data: data, Meta: p.meta(total)})
}

// updateUser atende PATCH /api/v1/users/{id}. Só admin. Atualização parcial: só o que vem
// no corpo muda, com pelo menos um campo.
func (a *authenticator) updateUser(c echo.Context) error {
	id := c.Param("id")
	// id que não é uuid não chega ao banco: `where id = $1` com texto inválido viraria erro
	// de sintaxe e 500. Para o cliente, usuário inexistente e id malformado são a mesma coisa.
	if _, err := uuid.Parse(id); err != nil {
		return problem(c, http.StatusNotFound, "NOT_FOUND", "Usuário não encontrado.")
	}

	var body api.UpdateUserBody
	if err := c.Bind(&body); err != nil {
		return problem(c, http.StatusBadRequest, "VALIDATION_FAILED", "Não foi possível ler os dados enviados.")
	}
	if body.Role == nil && body.Active == nil {
		return problem(c, http.StatusBadRequest, "VALIDATION_FAILED", "Informe o papel ou a situação do usuário.")
	}
	if body.Role != nil && !papeisValidos[string(*body.Role)] {
		return problem(c, http.StatusBadRequest, "VALIDATION_FAILED", "Papel inválido: use admin, atendente ou professora.")
	}
	// O admin não desativa a própria conta: sem ninguém para reativá-la na hora, ele se
	// tranca fora do sistema que administra.
	if body.Active != nil && !*body.Active && id == atorDaSessao(c) {
		return problem(c, http.StatusUnprocessableEntity, "AUTO_DESATIVACAO", "Você não pode desativar a própria conta.")
	}

	alt := store.AlteracaoDeUsuario{Active: body.Active}
	if body.Role != nil {
		papel := string(*body.Role)
		alt.Role = &papel
	}
	// O ator e o request_id vêm da requisição; a ação e o alvo, de quem aplica a mudança — é a
	// transação do ato que decide o que foi feito.
	autor := store.AuditEvent{AtorID: atorDaSessao(c), RequestID: c.Response().Header().Get(echo.HeaderXRequestID)}

	usuario, err := a.users.UpdateUser(c.Request().Context(), id, alt, autor)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return problem(c, http.StatusNotFound, "NOT_FOUND", "Usuário não encontrado.")
	case errors.Is(err, store.ErrUltimoAdmin):
		return problem(c, http.StatusConflict, "ULTIMO_ADMIN", "O sistema precisa de pelo menos um admin ativo.")
	case err != nil:
		a.logger.ErrorContext(c.Request().Context(), "falha ao atualizar usuário", "error", err)
		return problem(c, http.StatusInternalServerError, "INTERNAL", "Não foi possível atualizar o usuário.")
	}
	return c.JSON(http.StatusOK, resumoDoUsuario(usuario))
}

// listAudit atende GET /api/v1/auditoria. Só admin. Filtra por ator e por ação.
func (a *authenticator) listAudit(c echo.Context) error {
	p, ok := paginacaoDaConsulta(c)
	if !ok {
		return problem(c, http.StatusBadRequest, "VALIDATION_FAILED", "Os parâmetros de paginação precisam ser números.")
	}

	filtro := store.AuditFiltro{Limit: p.porPagina, Offset: p.deslocamento}
	if ator := c.QueryParam("ator_id"); ator != "" {
		if _, err := uuid.Parse(ator); err != nil {
			return problem(c, http.StatusBadRequest, "VALIDATION_FAILED", "O filtro por ator precisa de um id válido.")
		}
		filtro.AtorID = ator
	}
	if acao := c.QueryParam("acao"); acao != "" {
		filtro.Acao = acao
	}

	eventos, total, err := a.audit.ListAudit(c.Request().Context(), filtro)
	if err != nil {
		a.logger.ErrorContext(c.Request().Context(), "falha ao ler a auditoria", "error", err)
		return problem(c, http.StatusInternalServerError, "INTERNAL", "Não foi possível ler a auditoria.")
	}

	data := make([]api.AuditEntry, 0, len(eventos))
	for _, e := range eventos {
		data = append(data, api.AuditEntry{
			Id:          openapi_types.UUID(uuid.MustParse(e.ID)),
			AtorId:      ponteiroUUID(e.AtorID),
			AtorEmail:   e.AtorEmail,
			AlvoEmail:   e.AlvoEmail,
			MotivoEmail: e.MotivoEmail,
			ConversaId:  ponteiroUUID(e.ConversaID),
			Action:      e.Acao,
			Target:      e.Alvo,
			Reason:      e.Motivo,
			CreatedAt:   e.CriadoEm,
		})
	}
	return c.JSON(http.StatusOK, lista[api.AuditEntry]{Data: data, Meta: p.meta(total)})
}

// ponteiroUUID converte o id opcional do ator: a trilha tem evento sem ator (falha de
// login), e o contrato o representa como nulo.
func ponteiroUUID(id *string) *openapi_types.UUID {
	if id == nil {
		return nil
	}
	u := openapi_types.UUID(uuid.MustParse(*id))
	return &u
}
