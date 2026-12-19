package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/labstack/echo/v4"

	"github.com/rafabene/avantpro-prospecta/apps/api/internal/api"
)

// erroDeCampo é um erro de validação de um campo do corpo, para o array `errors[]`.
type erroDeCampo struct {
	Campo    string
	Codigo   string
	Mensagem string
}

// problem responde RFC 9457. O `type` deriva do código estável, e `detail` nunca carrega
// erro interno nem dado pessoal.
func problem(c echo.Context, status int, code, title, detail string) error {
	p := newProblem(c, status, code, title)
	if detail != "" {
		p.Detail = &detail
	}
	return writeProblem(c, status, p)
}

// problemFields responde 400 com **todos** os erros de campo de uma vez. Devolver um por
// vez obrigaria o cliente a reenviar só para descobrir o próximo.
func problemFields(c echo.Context, code, title string, campos []erroDeCampo) error {
	p := newProblem(c, http.StatusBadRequest, code, title)
	erros := make([]api.ProblemError, 0, len(campos))
	for _, campo := range campos {
		nome, codigo, mensagem := campo.Campo, campo.Codigo, campo.Mensagem
		erros = append(erros, api.ProblemError{Field: &nome, Code: &codigo, Message: &mensagem})
	}
	p.Errors = &erros
	return writeProblem(c, http.StatusBadRequest, p)
}

func newProblem(c echo.Context, status int, code, title string) api.Problem {
	p := api.Problem{
		Type:   "https://prospecta/errors/" + strings.ToLower(strings.ReplaceAll(code, "_", "-")),
		Title:  title,
		Status: status,
		Code:   code,
	}
	instance := c.Request().URL.Path
	p.Instance = &instance
	return p
}

func writeProblem(c echo.Context, status int, p api.Problem) error {
	body, err := json.Marshal(p)
	if err != nil {
		return c.NoContent(http.StatusInternalServerError)
	}
	return c.Blob(status, "application/problem+json", body)
}
