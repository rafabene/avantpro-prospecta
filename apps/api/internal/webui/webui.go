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

// Available informa se o binário carrega o front de verdade, e não só o placeholder.
func Available() bool {
	return availableIn(arquivos)
}

// NewHandler devolve o handler do front embutido, com fallback de SPA restrito.
func NewHandler() echo.HandlerFunc {
	return newHandler(arquivos)
}

func availableIn(fsys fs.FS) bool {
	content, err := fs.Sub(fsys, "dist")
	if err != nil {
		return false
	}
	info, err := fs.Stat(content, "index.html")
	return err == nil && !info.IsDir()
}

func newHandler(fsys fs.FS) echo.HandlerFunc {
	content, err := fs.Sub(fsys, "dist")
	if err != nil {
		content = nil
	}

	return func(c echo.Context) error {
		if content == nil || !availableIn(fsys) {
			return c.String(http.StatusNotFound, "front não embutido neste binário: rode make build")
		}

		path := strings.TrimPrefix(c.Request().URL.Path, "/")
		if path == "" {
			return serve(c, content, "index.html")
		}

		if info, err := fs.Stat(content, path); err == nil && !info.IsDir() {
			return serve(c, content, path)
		}

		if !allowsFallback(c.Request().URL.Path) {
			return echo.ErrNotFound
		}
		return serve(c, content, "index.html")
	}
}

// aceitaFallback evita que rota de API errada responda HTML 200: /api, /health e
// /webhooks continuam dando 404 de API, que é o erro legível para o front.
func allowsFallback(path string) bool {
	for _, prefix := range []string{"/api/", "/health/", "/webhooks/"} {
		if strings.HasPrefix(path, prefix) {
			return false
		}
	}
	return path != "/api" && path != "/health" && path != "/webhooks"
}

func serve(c echo.Context, fsys fs.FS, name string) error {
	data, err := fs.ReadFile(fsys, name)
	if err != nil {
		return echo.ErrNotFound
	}

	kind := mime.TypeByExtension(path.Ext(name))
	if kind == "" {
		kind = http.DetectContentType(data)
	}

	c.Response().Header().Set("Cache-Control", cacheControl(name))
	return c.Blob(http.StatusOK, kind, data)
}

// cacheDe: asset do Vite tem hash no nome e é imutável; o resto (index.html) não pode
// ficar em cache, senão cliente antigo abre bundle antigo depois do deploy.
func cacheControl(name string) string {
	if strings.HasPrefix(name, "assets/") {
		return "public, max-age=31536000, immutable"
	}
	return "no-cache"
}
