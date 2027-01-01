package httpapi

import (
	"context"
	"net/http"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/labstack/echo/v4"

	"github.com/rafabene/avantpro-prospecta/apps/api/internal/api"
	"github.com/rafabene/avantpro-prospecta/apps/api/internal/whatsapp"
)

// CatalogoDoCanal é o catálogo de templates do canal; o adaptador é montado na raiz de composição
// (ADR-017).
type CatalogoDoCanal interface {
	Templates(ctx context.Context) ([]whatsapp.Template, error)
}

// maxVariavelDoTemplate é o teto de um valor de variável: o corpo do template não passa de 1024.
const maxVariavelDoTemplate = 1024

// categoriasDeTemplate traduz a categoria do canal para a do contrato.
var categoriasDeTemplate = map[string]api.CategoriaDeTemplate{
	whatsapp.CategoriaMarketing:    api.CategoriaDeTemplateMarketing,
	whatsapp.CategoriaUtilidade:    api.CategoriaDeTemplateUtilidade,
	whatsapp.CategoriaAutenticacao: api.CategoriaDeTemplateAutenticacao,
}

func categoriaDoTemplate(categoria string) api.CategoriaDeTemplate {
	if traduzida, ok := categoriasDeTemplate[strings.ToUpper(categoria)]; ok {
		return traduzida
	}
	return api.CategoriaDeTemplateOutra
}

// semOptIn diz se o template precisa de opt-in que ainda não guardamos: sem evidência de opt-in,
// não sai template de marketing (regras de negócio). Quando o opt-in existir, a regra passa a
// olhar o contato.
func semOptIn(t whatsapp.Template) bool {
	return categoriaDoTemplate(t.Categoria) == api.CategoriaDeTemplateMarketing
}

// custoDaCategoria é o preço estimado da categoria, em centavos, ou nulo quando não há preço
// configurado para ela. O catálogo **não** inventa valor: sem configuração, a tela não mostra
// preço, e é melhor do que mostrar um número errado (ADR-001).
func custoDaCategoria(custos map[string]int, categoria api.CategoriaDeTemplate) *int {
	centavos, ok := custos[string(categoria)]
	if !ok {
		return nil
	}
	return &centavos
}

// listTemplates atende GET /api/v1/templates: o catálogo do canal, só com o que ele aceita enviar.
func (a *authenticator) listTemplates(c echo.Context) error {
	if a.templates == nil {
		return problem(c, http.StatusServiceUnavailable, "CHANNEL_UNAVAILABLE", "O canal de mensagens não está ligado.")
	}
	ctx := c.Request().Context()
	catalogo, err := a.templates.Templates(ctx)
	if err != nil {
		a.logger.WarnContext(ctx, "o canal não entregou o catálogo de templates", "error", err)
		return problem(c, http.StatusServiceUnavailable, "PROVIDER_UNAVAILABLE", "O canal de mensagens não respondeu. Tente de novo.")
	}

	data := make([]api.Template, 0, len(catalogo))
	for _, t := range catalogo {
		if !t.Enviavel {
			continue
		}
		recurso := api.Template{
			Nome:      t.Nome,
			Categoria: categoriaDoTemplate(t.Categoria),
			Idioma:    t.IdiomaMeta,
			Corpo:     t.Corpo,
			Variaveis: append([]string{}, t.Variaveis...),
			Enviavel:  true,
		}
		recurso.CustoCentavos = custoDaCategoria(a.custosDoTemplate, recurso.Categoria)
		if semOptIn(t) {
			motivo := api.SemOptIn
			recurso.Enviavel, recurso.Motivo = false, &motivo
		}
		data = append(data, recurso)
	}
	sort.Slice(data, func(i, j int) bool { return data[i].Nome < data[j].Nome })
	return c.JSON(http.StatusOK, map[string]any{"data": data, "meta": map[string]int{"total": len(data)}})
}

// recusaDoTemplate é o que impede o envio do template antes do canal; nulo quando ele pode sair.
type recusaDoTemplate struct {
	status int
	code   string
	detail string
	campos []erroDeCampo
}

func (r *recusaDoTemplate) responder(c echo.Context) error {
	if len(r.campos) > 0 {
		return problemFieldsCom(c, r.status, r.code, r.campos)
	}
	return problem(c, r.status, r.code, r.detail)
}

// templateDoEnvio acha o template pedido no catálogo e confere as variáveis. Template que o canal
// não aceita enviar é o mesmo que não aprovado: a tela não o oferece, e quem o pede por fora
// recebe a mesma recusa.
func templateDoEnvio(catalogo []whatsapp.Template, pedido api.EnvioDeTemplate) (whatsapp.Template, map[string]string, *recusaDoTemplate) {
	var achado *whatsapp.Template
	for i := range catalogo {
		if catalogo[i].Nome == pedido.Nome && catalogo[i].Enviavel {
			achado = &catalogo[i]
			break
		}
	}
	if achado == nil {
		return whatsapp.Template{}, nil, &recusaDoTemplate{
			status: http.StatusUnprocessableEntity, code: "TEMPLATE_NAO_APROVADO",
			detail: "Este template não está aprovado para envio.",
		}
	}
	if semOptIn(*achado) {
		return whatsapp.Template{}, nil, &recusaDoTemplate{
			status: http.StatusUnprocessableEntity, code: "CLIENTE_SEM_OPT_IN",
			detail: "Template de marketing só sai com o consentimento do contato.",
		}
	}

	variaveis := map[string]string{}
	if pedido.Variaveis != nil {
		variaveis = *pedido.Variaveis
	}
	exigidas := make(map[string]bool, len(achado.Variaveis))
	var invalidas, faltando []erroDeCampo
	for _, nome := range achado.Variaveis {
		exigidas[nome] = true
		if _, ok := variaveis[nome]; !ok {
			faltando = append(faltando, erroDeCampo{
				Campo: "template.variaveis." + nome, Codigo: "REQUIRED", Mensagem: "Preencha a variável " + nome,
			})
		}
	}
	nomes := make([]string, 0, len(variaveis))
	for nome := range variaveis {
		nomes = append(nomes, nome)
	}
	sort.Strings(nomes)
	for _, nome := range nomes {
		valor, campo := variaveis[nome], "template.variaveis."+nome
		switch {
		case !exigidas[nome]:
			invalidas = append(invalidas, erroDeCampo{Campo: campo, Codigo: "UNKNOWN", Mensagem: "O template não tem esta variável"})
		case strings.TrimSpace(valor) == "":
			faltando = append(faltando, erroDeCampo{Campo: campo, Codigo: "REQUIRED", Mensagem: "Preencha a variável " + nome})
		case utf8.RuneCountInString(valor) > maxVariavelDoTemplate:
			invalidas = append(invalidas, erroDeCampo{Campo: campo, Codigo: "TOO_LONG", Mensagem: "A variável passa de 1024 caracteres"})
		case strings.ContainsAny(valor, "\n\t"):
			// A Meta recusa quebra de linha e tabulação em variável de template.
			invalidas = append(invalidas, erroDeCampo{Campo: campo, Codigo: "INVALID", Mensagem: "A variável não pode ter quebra de linha nem tabulação"})
		}
	}
	if len(invalidas) > 0 {
		return whatsapp.Template{}, nil, &recusaDoTemplate{status: http.StatusBadRequest, code: "VALIDATION_FAILED", campos: invalidas}
	}
	if len(faltando) > 0 {
		return whatsapp.Template{}, nil, &recusaDoTemplate{status: http.StatusUnprocessableEntity, code: "REQUIRED_FIELD", campos: faltando}
	}
	return *achado, variaveis, nil
}
