package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/labstack/echo/v4"

	"github.com/rafabene/avantpro-prospecta/apps/api/internal/api"
)

// problem responde RFC 9457. O `type` deriva do código estável, e `detail` nunca carrega
// erro interno nem dado pessoal.
func problem(c echo.Context, status int, code, title, detail string) error {
	p := api.Problem{
		Type:   "https://prospecta/errors/" + strings.ToLower(strings.ReplaceAll(code, "_", "-")),
		Title:  title,
		Status: status,
		Code:   code,
	}
	if detail != "" {
		p.Detail = &detail
	}
	instance := c.Request().URL.Path
	p.Instance = &instance

	body, err := json.Marshal(p)
	if err != nil {
		return c.NoContent(http.StatusInternalServerError)
	}
	return c.Blob(status, "application/problem+json", body)
}
