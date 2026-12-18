// Package webui serve o front embutido no binário da API (ADR-020).
//
// Em desenvolvimento o front roda no Vite; aqui só entra o artefato de produção.
// O diretório dist é versionado apenas com .gitkeep — //go:embed não compila sem o
// diretório existindo, e clone limpo precisa compilar.
package webui

import (
	"embed"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"

	"github.com/labstack/echo/v4"
)

//go:embed all:dist
var arquivos embed.FS

// Disponivel informa se o binário carrega o front de verdade, e não só o placeholder.
func Disponivel() bool {
	return disponivelEm(arquivos)
}

// NovoHandler devolve o handler do front embutido, com fallback de SPA restrito.
func NovoHandler() echo.HandlerFunc {
	return novoHandler(arquivos)
}

func disponivelEm(fsys fs.FS) bool {
	conteudo, err := fs.Sub(fsys, "dist")
	if err != nil {
		return false
	}
	info, err := fs.Stat(conteudo, "index.html")
	return err == nil && !info.IsDir()
}

func novoHandler(fsys fs.FS) echo.HandlerFunc {
	conteudo, err := fs.Sub(fsys, "dist")
	if err != nil {
		conteudo = nil
	}

	return func(c echo.Context) error {
		if conteudo == nil || !disponivelEm(fsys) {
			return c.String(http.StatusNotFound, "front não embutido neste binário: rode make build")
		}

		caminho := strings.TrimPrefix(c.Request().URL.Path, "/")
		if caminho == "" {
			return servir(c, conteudo, "index.html")
		}

		if info, err := fs.Stat(conteudo, caminho); err == nil && !info.IsDir() {
			return servir(c, conteudo, caminho)
		}

		if !aceitaFallback(c.Request().URL.Path) {
			return echo.ErrNotFound
		}
		return servir(c, conteudo, "index.html")
	}
}

// aceitaFallback evita que rota de API errada responda HTML 200: /api, /health e
// /webhooks continuam dando 404 de API, que é o erro legível para o front.
func aceitaFallback(caminho string) bool {
	for _, prefixo := range []string{"/api/", "/health/", "/webhooks/"} {
		if strings.HasPrefix(caminho, prefixo) {
			return false
		}
	}
	return caminho != "/api" && caminho != "/health" && caminho != "/webhooks"
}

func servir(c echo.Context, fsys fs.FS, nome string) error {
	dados, err := fs.ReadFile(fsys, nome)
	if err != nil {
		return echo.ErrNotFound
	}

	tipo := mime.TypeByExtension(path.Ext(nome))
	if tipo == "" {
		tipo = http.DetectContentType(dados)
	}

	c.Response().Header().Set("Cache-Control", cacheDe(nome))
	return c.Blob(http.StatusOK, tipo, dados)
}

// cacheDe: asset do Vite tem hash no nome e é imutável; o resto (index.html) não pode
// ficar em cache, senão cliente antigo abre bundle antigo depois do deploy.
func cacheDe(nome string) string {
	if strings.HasPrefix(nome, "assets/") {
		return "public, max-age=31536000, immutable"
	}
	return "no-cache"
}
