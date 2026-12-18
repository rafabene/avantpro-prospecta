package webui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/labstack/echo/v4"
)

func comFront() fstest.MapFS {
	return fstest.MapFS{
		"dist/index.html":         {Data: []byte("<!doctype html><title>inbox</title>")},
		"dist/assets/app-x1y2.js": {Data: []byte("console.log('inbox')")},
	}
}

func semFront() fstest.MapFS {
	return fstest.MapFS{"dist/.gitkeep": {Data: nil}}
}

func chamar(t *testing.T, fsys fstest.MapFS, metodo, alvo string) *httptest.ResponseRecorder {
	t.Helper()
	e := echo.New()
	req := httptest.NewRequest(metodo, alvo, nil)
	rec := httptest.NewRecorder()
	if err := novoHandler(fsys)(e.NewContext(req, rec)); err != nil {
		e.DefaultHTTPErrorHandler(err, e.NewContext(req, rec))
	}
	return rec
}

func TestDisponivelDependeDoIndex(t *testing.T) {
	if disponivelEm(semFront()) {
		t.Fatal("placeholder não é front: Disponivel deveria ser falso")
	}
	if !disponivelEm(comFront()) {
		t.Fatal("com index.html, Disponivel deveria ser verdadeiro")
	}
}

func TestBinarioSemFrontRespondeErroLegivel(t *testing.T) {
	rec := chamar(t, semFront(), http.MethodGet, "/")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("esperava 404, veio %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "make build") {
		t.Fatalf("mensagem deveria dizer como gerar o binário; veio %q", rec.Body.String())
	}
}

func TestRaizServeIndexSemCache(t *testing.T) {
	rec := chamar(t, comFront(), http.MethodGet, "/")
	if rec.Code != http.StatusOK {
		t.Fatalf("esperava 200, veio %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "inbox") {
		t.Fatalf("corpo inesperado: %q", rec.Body.String())
	}
	if cache := rec.Header().Get("Cache-Control"); cache != "no-cache" {
		t.Fatalf("index.html não pode ficar em cache; veio %q", cache)
	}
}

func TestRotaDesconhecidaCaiNoIndex(t *testing.T) {
	rec := chamar(t, comFront(), http.MethodGet, "/conversas/42")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "inbox") {
		t.Fatalf("esperava fallback da SPA, veio %d %q", rec.Code, rec.Body.String())
	}
}

func TestRotaDeApiNaoCaiNoIndex(t *testing.T) {
	for _, alvo := range []string{"/api/v1/inexistente", "/health/inexistente", "/webhooks/whatsapp"} {
		rec := chamar(t, comFront(), http.MethodGet, alvo)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s: esperava 404 de API, veio %d", alvo, rec.Code)
		}
		if strings.Contains(rec.Body.String(), "inbox") {
			t.Fatalf("%s: rota de API não pode responder HTML", alvo)
		}
	}
}

func TestAssetComHashEhImutavel(t *testing.T) {
	rec := chamar(t, comFront(), http.MethodGet, "/assets/app-x1y2.js")
	if rec.Code != http.StatusOK {
		t.Fatalf("esperava 200, veio %d", rec.Code)
	}
	if cache := rec.Header().Get("Cache-Control"); !strings.Contains(cache, "immutable") {
		t.Fatalf("asset com hash deveria ser immutable; veio %q", cache)
	}
	if tipo := rec.Header().Get("Content-Type"); !strings.Contains(tipo, "javascript") {
		t.Fatalf("content-type inesperado: %q", tipo)
	}
}
