package httpapi

import (
	"errors"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/rafabene/avantpro-prospecta/apps/api/internal/api"
	"github.com/rafabene/avantpro-prospecta/apps/api/internal/auth"
	"github.com/rafabene/avantpro-prospecta/apps/api/internal/store"
)

// me devolve o dono da sessão. A tela precisa dele **antes** de escolher o que mostrar: com senha
// temporária pendente o lugar é a troca, e descobrir isso pelo `403` das outras rotas seria
// decidir a tela certa falhando uma requisição. Por isso a rota é liberada para a temporária.
func (a *authenticator) me(c echo.Context) error {
	usuario, err := a.users.UserByID(c.Request().Context(), atorDaSessao(c))
	if err != nil {
		// Sessão de usuário que não existe mais: desativar revoga as sessões, então isto é sessão
		// órfã — e a resposta certa é voltar ao login, não `500`.
		return problem(c, http.StatusUnauthorized, "UNAUTHENTICATED", "Sessão inválida", "")
	}
	return c.JSON(http.StatusOK, api.Me{
		Id:                 uuid.MustParse(usuario.ID),
		Email:              openapi_types.Email(usuario.Email),
		Role:               api.MeRole(usuario.Role),
		MustChangePassword: usuario.MustChangePassword,
	})
}

// papeisValidos espelha o CHECK da tabela: papel é decisão de negócio (ADR-018), não
// configuração.
var papeisValidos = map[string]bool{"admin": true, "atendente": true, "professora": true}

// createUser atende POST /api/v1/users. Só admin (checado no middleware) e a senha
// temporária aparece uma única vez nesta resposta.
func (a *authenticator) createUser(c echo.Context) error {
	var body api.CreateUserBody
	if err := c.Bind(&body); err != nil {
		return problem(c, http.StatusBadRequest, "VALIDATION_FAILED", "Corpo inválido", "")
	}

	email := strings.TrimSpace(body.Email)
	role := strings.TrimSpace(string(body.Role))

	// Coleta todos os erros antes de responder: um de cada vez obriga o admin a reenviar
	// só para descobrir o próximo. Os sub-códigos saem do vocabulário do padrão de erros.
	var campos []erroDeCampo
	switch {
	case email == "":
		campos = append(campos, erroDeCampo{Campo: "email", Codigo: "REQUIRED", Mensagem: "Informe o e-mail"})
	case !validEmail(email):
		campos = append(campos, erroDeCampo{Campo: "email", Codigo: "INVALID_FORMAT", Mensagem: "E-mail inválido"})
	}
	switch {
	case role == "":
		campos = append(campos, erroDeCampo{Campo: "role", Codigo: "REQUIRED", Mensagem: "Informe o papel"})
	case !papeisValidos[role]:
		campos = append(campos, erroDeCampo{Campo: "role", Codigo: "INVALID_VALUE", Mensagem: "Papel inválido: use admin, atendente ou professora"})
	}
	if len(campos) > 0 {
		return problemFields(c, "VALIDATION_FAILED", "Dados inválidos", campos)
	}

	ctx := c.Request().Context()

	senha, err := auth.NewTemporaryPassword()
	if err != nil {
		a.logger.ErrorContext(ctx, "falha ao gerar senha temporária", "error", err)
		return problem(c, http.StatusInternalServerError, "INTERNAL", "Não foi possível criar o usuário", "")
	}
	hash, err := auth.HashPassword(senha)
	if err != nil {
		a.logger.ErrorContext(ctx, "falha ao gerar hash da senha temporária", "error", err)
		return problem(c, http.StatusInternalServerError, "INTERNAL", "Não foi possível criar o usuário", "")
	}
	id, err := uuid.NewV7()
	if err != nil {
		a.logger.ErrorContext(ctx, "falha ao gerar id do usuário", "error", err)
		return problem(c, http.StatusInternalServerError, "INTERNAL", "Não foi possível criar o usuário", "")
	}

	// A auditoria vai na mesma transação do cadastro: sem prova, não há ato.
	novo := store.User{ID: id.String(), Email: email, Role: role, MustChangePassword: true}
	// O evento registra o ato, não uma anotação: ator e alvo vêm da sessão e do cadastro.
	// Motivo é dado da operação, e esta não tem um.
	evento := eventoComContexto(c, store.AuditEvent{
		AtorID: atorDaSessao(c),
		Acao:   store.ActionUserCreated,
		Alvo:   id.String(),
	})
	if err := a.users.CreateUser(ctx, novo, hash, &evento); err != nil {
		if errors.Is(err, store.ErrEmailInUse) {
			return problem(c, http.StatusConflict, "EMAIL_EM_USO", "E-mail já cadastrado", "")
		}
		a.logger.ErrorContext(ctx, "falha ao criar usuário", "error", err)
		return problem(c, http.StatusInternalServerError, "INTERNAL", "Não foi possível criar o usuário", "")
	}

	return c.JSON(http.StatusCreated, api.CreatedUser{
		Id:                id,
		Email:             openapi_types.Email(email),
		Role:              api.Role(role),
		TemporaryPassword: senha,
	})
}

// resetUserPassword atende POST /api/v1/users/{id}/password. Marca troca obrigatória
// e derruba as sessões do usuário; sem e-mail transacional, a senha volta para o admin.
func (a *authenticator) resetUserPassword(c echo.Context) error {
	ctx := c.Request().Context()

	usuario, err := a.users.UserByID(ctx, c.Param("id"))
	if errors.Is(err, store.ErrNotFound) {
		return problem(c, http.StatusNotFound, "NOT_FOUND", "Usuário não encontrado", "")
	}
	if err != nil {
		a.logger.ErrorContext(ctx, "falha ao buscar usuário no reset de senha", "error", err)
		return problem(c, http.StatusInternalServerError, "INTERNAL", "Não foi possível resetar a senha", "")
	}

	senha, err := auth.NewTemporaryPassword()
	if err != nil {
		a.logger.ErrorContext(ctx, "falha ao gerar senha temporária", "error", err)
		return problem(c, http.StatusInternalServerError, "INTERNAL", "Não foi possível resetar a senha", "")
	}
	hash, err := auth.HashPassword(senha)
	if err != nil {
		a.logger.ErrorContext(ctx, "falha ao gerar hash da senha temporária", "error", err)
		return problem(c, http.StatusInternalServerError, "INTERNAL", "Não foi possível resetar a senha", "")
	}

	evento := eventoComContexto(c, store.AuditEvent{
		AtorID: atorDaSessao(c),
		Acao:   store.ActionUserPasswordReset,
		Alvo:   usuario.ID,
	})
	// Nova senha, sessões do usuário derrubadas e prova: uma transação só.
	if err := a.users.ChangePassword(ctx, usuario.ID, hash, true, &evento); err != nil {
		a.logger.ErrorContext(ctx, "falha ao resetar a senha", "error", err)
		return problem(c, http.StatusInternalServerError, "INTERNAL", "Não foi possível resetar a senha", "")
	}

	return c.JSON(http.StatusOK, api.TemporaryPassword{TemporaryPassword: senha})
}
