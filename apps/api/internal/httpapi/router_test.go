package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rafabene/avantpro-prospecta/apps/api/internal/config"
)

func routerForTest(t *testing.T, log *slog.Logger, cfg *config.Config, v Banco) http.Handler {
	t.Helper()
	if log == nil {
		log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	if cfg == nil {
		cfg = &config.Config{CORSOrigin: "http://localhost:5173"}
	}
	return NewRouter(cfg, log, v, nil, nil)
}

func doGet(h http.Handler, alvo string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, alvo, nil))
	return rec
}

func readHealth(t *testing.T, rec *httptest.ResponseRecorder) healthReport {
	t.Helper()
	var report healthReport
	if err := json.Unmarshal(rec.Body.Bytes(), &report); err != nil {
		t.Fatalf("resposta de prontidão deveria ser JSON: %v (%s)", err, rec.Body.String())
	}
	return report
}

func TestReadyReportsDependencyAndRecovers(t *testing.T) {
	db := &fakeBanco{pingErr: errors.New("conexão recusada")}
	h := routerForTest(t, nil, nil, db)

	rec := doGet(h, "/health/ready")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("sem db, esperava 503, veio %d", rec.Code)
	}
	report := readHealth(t, rec)
	if report.Status != stateFailure || report.Dependencies["database"] != stateFailure {
		t.Fatalf("relatório deveria acusar falha do db: %+v", report)
	}
	if strings.Contains(rec.Body.String(), "recusada") {
		t.Fatalf("resposta não pode vazar erro interno: %s", rec.Body.String())
	}

	db.pingErr = nil
	rec = doGet(h, "/health/ready")
	if rec.Code != http.StatusOK {
		t.Fatalf("com db de volta, esperava 200, veio %d", rec.Code)
	}
	if report := readHealth(t, rec); report.Status != stateOK {
		t.Fatalf("relatório deveria estar ok: %+v", report)
	}
}

func TestReadyFlagsMissingCredential(t *testing.T) {
	cfg := &config.Config{CORSOrigin: "http://localhost:5173", ChannelProvider: "pilot"}
	h := routerForTest(t, nil, cfg, &fakeBanco{})

	rec := doGet(h, "/health/ready")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("credencial ausente com canal configurado, esperava 503, veio %d", rec.Code)
	}
	report := readHealth(t, rec)
	if report.Dependencies["database"] != stateOK || report.Dependencies["credential"] != stateFailure {
		t.Fatalf("só a credencial deveria falhar: %+v", report)
	}
}

func TestLiveReportsProcessOnly(t *testing.T) {
	h := routerForTest(t, nil, nil, &fakeBanco{pingErr: errors.New("sem db")})
	rec := doGet(h, "/health/live")

	if rec.Code != http.StatusOK {
		t.Fatalf("liveness não pode depender de dependência: veio %d", rec.Code)
	}

	var body liveReport
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("liveness deveria devolver JSON: %v (%s)", err, rec.Body.String())
	}
	if body.Status != stateOK {
		t.Fatalf("status deveria ser %q: %s", stateOK, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "dependencies") {
		t.Errorf("liveness não carrega dependência: %s", rec.Body.String())
	}
}

func TestStructuredLogHasRequestID(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&buf, nil))
	h := routerForTest(t, log, nil, &fakeBanco{})

	doGet(h, "/health/live")

	linha := buf.String()
	for _, campo := range []string{`"request_id"`, `"method"`, `"path"`, `"http_status"`, `"duration_ms"`} {
		if !strings.Contains(linha, campo) {
			t.Errorf("log deveria conter %s; recebido: %s", campo, linha)
		}
	}
	if strings.Contains(linha, `"request_id":""`) {
		t.Errorf("request_id não pode ser vazio: %s", linha)
	}
}

func TestSecurityHeaders(t *testing.T) {
	rec := doGet(routerForTest(t, nil, nil, &fakeBanco{}), "/health/live")
	for cabecalho, esperado := range map[string]string{
		"X-Content-Type-Options": "nosniff",
		"Referrer-Policy":        "no-referrer",
		"X-Frame-Options":        "DENY",
	} {
		if obtido := rec.Header().Get(cabecalho); obtido != esperado {
			t.Errorf("%s: esperado %q, veio %q", cabecalho, esperado, obtido)
		}
	}
}

func TestSpecJSONVemDoBinario(t *testing.T) {
	// A spec é embutida, mas só fica registrada em desenvolvimento: em produção, serví-la
	// é entregar o inventário de rotas de graça.
	rec := doGet(routerForTest(t, nil, sessionConfig(), &fakeBanco{}), "/api/openapi.json")

	if rec.Code != http.StatusOK {
		t.Fatalf("esperava 200, veio %d", rec.Code)
	}
	if tipo := rec.Header().Get("Content-Type"); !strings.Contains(tipo, "json") {
		t.Fatalf("content-type inesperado: %q", tipo)
	}
	corpo := rec.Body.String()
	for _, esperado := range []string{`"openapi"`, "/api/v1/conversas", "/api/v1/login"} {
		if !strings.Contains(corpo, esperado) {
			t.Errorf("spec deveria conter %s", esperado)
		}
	}
}

func TestDocsSoEmDesenvolvimento(t *testing.T) {
	dev := routerForTest(t, nil, &config.Config{Environment: "development", CORSOrigin: "http://localhost:5173"}, &fakeBanco{})
	rec := doGet(dev, "/api/docs")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "/api/openapi.json") {
		t.Fatalf("em dev, /api/docs deveria servir o visualizador: %d", rec.Code)
	}

	producao := routerForTest(t, nil, &config.Config{Environment: "production", CORSOrigin: "https://exemplo"}, &fakeBanco{})
	for _, alvo := range []string{"/api/openapi.json", "/api/docs", "/api/docs/swagger-ui-bundle.js", "/api/docs/swagger-ui.css"} {
		if rec := doGet(producao, alvo); rec.Code != http.StatusNotFound {
			t.Errorf("%s em produção deveria dar 404, veio %d", alvo, rec.Code)
		}
	}
}

func TestDocsServeAssetVendorizado(t *testing.T) {
	dev := routerForTest(t, nil, &config.Config{Environment: "development", CORSOrigin: "http://localhost:5173"}, &fakeBanco{})

	js := doGet(dev, "/api/docs/swagger-ui-bundle.js")
	if js.Code != http.StatusOK || js.Body.Len() < 1000 {
		t.Fatalf("bundle deveria vir embutido: %d (%d bytes)", js.Code, js.Body.Len())
	}

	css := doGet(dev, "/api/docs/swagger-ui.css")
	if css.Code != http.StatusOK || css.Body.Len() < 1000 {
		t.Fatalf("css deveria vir embutido: %d (%d bytes)", css.Code, css.Body.Len())
	}
}
