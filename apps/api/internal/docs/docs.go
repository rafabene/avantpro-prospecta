// Package docs serve a documentação do contrato: a spec embutida e um visualizador
// vendorizado, disponível apenas em desenvolvimento.
//
// A UI é vendorizada de propósito: CDN quebra em rede sem saída para internet, e é
// justamente homologação/rede de escola onde isso acontece. A versão fica fixa aqui e
// sobe por PR.
package docs

import (
	"embed"
	"net/http"

	"github.com/labstack/echo/v4"
)

// VersaoSwagger é a versão do swagger-ui-dist copiada para swagger-ui/.
const VersaoSwagger = "5.32.4"

//go:embed index.html swagger-ui/swagger-ui-bundle.js swagger-ui/swagger-ui.css
var arquivos embed.FS

// Pagina devolve o HTML do visualizador.
func Pagina(c echo.Context) error {
	html, err := arquivos.ReadFile("index.html")
	if err != nil {
		return err
	}
	c.Response().Header().Set("Cache-Control", "no-cache")
	return c.Blob(http.StatusOK, "text/html; charset=utf-8", html)
}

// Bundle devolve o JavaScript do visualizador.
func Bundle(c echo.Context) error {
	return asset(c, "swagger-ui/swagger-ui-bundle.js", "text/javascript; charset=utf-8")
}

// Estilo devolve o CSS do visualizador.
func Estilo(c echo.Context) error {
	return asset(c, "swagger-ui/swagger-ui.css", "text/css; charset=utf-8")
}

func asset(c echo.Context, nome, tipo string) error {
	conteudo, err := arquivos.ReadFile(nome)
	if err != nil {
		return err
	}
	c.Response().Header().Set("Cache-Control", "no-cache")
	return c.Blob(http.StatusOK, tipo, conteudo)
}
