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
	motivo := strings.TrimSpace(body.Reason)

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
	if motivo == "" {
		campos = append(campos, erroDeCampo{Campo: "reason", Codigo: "REQUIRED", Mensagem: "Informe o motivo: ele vai para a auditoria"})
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
	evento := eventoComContexto(c, store.AuditEvent{
		AtorID: atorDaSessao(c),
		Acao:   store.ActionUserCreated,
		Alvo:   id.String(),
		Motivo: motivo,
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
	var body api.PasswordResetBody
	if err := c.Bind(&body); err != nil {
		return problem(c, http.StatusBadRequest, "VALIDATION_FAILED", "Corpo inválido", "")
	}

	motivo := strings.TrimSpace(body.Reason)
	if motivo == "" {
		return problemFields(c, "VALIDATION_FAILED", "Dados inválidos", []erroDeCampo{
			{Campo: "reason", Codigo: "REQUIRED", Mensagem: "Informe o motivo: ele vai para a auditoria"},
		})
	}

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
		Motivo: motivo,
	})
	if err := a.users.UpdatePassword(ctx, usuario.ID, hash, true, &evento); err != nil {
		a.logger.ErrorContext(ctx, "falha ao gravar senha temporária", "error", err)
		return problem(c, http.StatusInternalServerError, "INTERNAL", "Não foi possível resetar a senha", "")
	}
	if err := a.sessions.RevokeAllForUser(ctx, usuario.ID); err != nil {
		a.logger.ErrorContext(ctx, "falha ao revogar sessões do usuário resetado", "error", err)
		return problem(c, http.StatusInternalServerError, "INTERNAL", "Não foi possível resetar a senha", "")
	}

	return c.JSON(http.StatusOK, api.TemporaryPassword{TemporaryPassword: senha})
}
