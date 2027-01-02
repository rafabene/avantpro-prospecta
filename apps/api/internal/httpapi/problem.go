package httpapi

import (
	"encoding/json"
	"errors"
	"log/slog"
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

// codigoDaNegativa é onde `problem` deposita o código do 403, para a auditoria registrar a
// causa sem reler um corpo já escrito.
const codigoDaNegativa = "codigo-da-negativa"

// titulos é o `title` de cada código: a **categoria** do erro, estável por tipo (RFC 9457), e
// não a mensagem daquela ocorrência — a mensagem vai no `detail`, e é ela que a tela mostra.
// Código novo entra aqui no mesmo PR que o cria, junto da linha no catálogo.
var titulos = map[string]string{
	"VALIDATION_FAILED":          "Dados inválidos",
	"REQUIRED_FIELD":             "Dados inválidos",
	"TEMPLATE_NAO_APROVADO":      "Dados inválidos",
	"TRANSICAO_INVALIDA":         "Dados inválidos",
	"DATA_NO_PASSADO":            "Dados inválidos",
	"AVALIACAO_OBRIGATORIA":      "Dados inválidos",
	"HORARIO_INVALIDO":           "Dados inválidos",
	"HORARIO_SOBREPOSTO":         "Dados inválidos",
	"PLAYBOOK_INVALIDO":          "Dados inválidos",
	"QUEM_ESCREVE_INVALIDO":      "Dados inválidos",
	"DONO_INVALIDO":              "Dados inválidos",
	"CLIENTE_SEM_OPT_IN":         "Dados inválidos",
	"MEDIA_UNREACHABLE":          "Dados inválidos",
	"UNAUTHENTICATED":            "Não autorizado",
	"INVALID_PASSWORD":           "Não autorizado",
	"INVALID_CSRF":               "Não autorizado",
	"INVALID_ORIGIN":             "Não autorizado",
	"INVALID_SIGNATURE":          "Não autorizado",
	"TEMPORARY_PASSWORD_EXPIRED": "Não autorizado",
	"AUTO_DESATIVACAO":           "Dados inválidos",
	"FORBIDDEN":                  "Acesso negado",
	"NOT_FOUND":                  "Não encontrado",
	"VERSION_CONFLICT":           "Conflito",
	"EMAIL_EM_USO":               "Conflito",
	"ULTIMO_ADMIN":               "Conflito",
	"IDEMPOTENCY_CONFLICT":       "Conflito",
	"JOB_ALREADY_RUN":            "Conflito",
	"POSSE_DE_OUTRO":             "Conflito",
	"SEM_POSSE":                  "Conflito",
	"CONVERSA_ENCERRADA":         "Conflito",
	"JANELA_FECHADA":             "Conflito",
	"OPT_OUT_ATIVO":              "Conflito",
	"TURMA_SEM_VAGA":             "Conflito",
	"ALUNO_JA_AGENDADO":          "Conflito",
	"PAYLOAD_TOO_LARGE":          "Conteúdo grande demais",
	"TOO_MANY_ATTEMPTS":          "Excesso de tentativas",
	"TETO_DE_TEMPLATE":           "Excesso de tentativas",
	"CHANNEL_UNAVAILABLE":        "Serviço indisponível",
	"PROVIDER_UNAVAILABLE":       "Serviço indisponível",
	"INTERNAL":                   "Erro interno",
}

// tituloDe devolve a categoria do código; o genérico existe para um código que escapou do
// mapa, e não para uso normal — `title` próprio é o que o RFC pede.
func tituloDe(code string) string {
	if titulo, ok := titulos[code]; ok {
		return titulo
	}
	return "Erro"
}

// problem responde RFC 9457. O `type` deriva do código estável, o `title` é a categoria do
// código, e o `detail` é a **mensagem para o usuário** — sem erro interno nem dado pessoal.
func problem(c echo.Context, status int, code, detail string) error {
	if status == http.StatusForbidden {
		c.Set(codigoDaNegativa, code)
	}
	p := newProblem(c, status, code, tituloDe(code))
	if detail != "" {
		p.Detail = &detail
	}
	return writeProblem(c, status, p)
}

// problemFields responde 400 com **todos** os erros de campo de uma vez. Devolver um por
// vez obrigaria o cliente a reenviar só para descobrir o próximo.
func problemFields(c echo.Context, code string, campos []erroDeCampo) error {
	return problemFieldsCom(c, http.StatusBadRequest, code, campos)
}

// problemFieldsCom é o problema com `errors[]` e outro status: o `422` da regra que aponta campos.
func problemFieldsCom(c echo.Context, status int, code string, campos []erroDeCampo) error {
	p := newProblem(c, status, code, tituloDe(code))
	erros := make([]api.ProblemError, 0, len(campos))
	for _, campo := range campos {
		nome, codigo, mensagem := campo.Campo, campo.Codigo, campo.Mensagem
		erros = append(erros, api.ProblemError{Field: &nome, Code: &codigo, Message: &mensagem})
	}
	p.Errors = &erros
	return writeProblem(c, status, p)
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

// errorHandler renderiza como Problem todo erro que escapa dos handlers. Sem ele, o 404 de
// rota de API sai no JSON do Echo — fora do padrão e sem código estável.
func errorHandler(log *slog.Logger) echo.HTTPErrorHandler {
	return func(err error, c echo.Context) {
		if c.Response().Committed {
			return
		}
		status, code := classificarErro(err)
		if status >= http.StatusInternalServerError {
			log.ErrorContext(c.Request().Context(), "erro não tratado",
				"error", err, "path", c.Request().URL.Path)
		}
		_ = problem(c, status, code, "")
	}
}

// classificarErro traduz o erro do Echo para o nosso Problem. O par (método, caminho) que
// não está na tabela **não é rota**: caminho inexistente e verbo errado respondem igual,
// porque nenhum dos dois foi declarado.
func classificarErro(err error) (int, string) {
	var he *echo.HTTPError
	if errors.As(err, &he) && (he.Code == http.StatusNotFound || he.Code == http.StatusMethodNotAllowed) {
		return http.StatusNotFound, "NOT_FOUND"
	}
	return http.StatusInternalServerError, "INTERNAL"
}
