package httpapi

import (
	"bytes"
	"context"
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

type verificadorFalso struct{ err error }

func (v *verificadorFalso) Ping(context.Context) error { return v.err }

func roteadorDeTeste(t *testing.T, log *slog.Logger, cfg *config.Config, v Verificador) http.Handler {
	t.Helper()
	if log == nil {
		log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	if cfg == nil {
		cfg = &config.Config{OrigemCORS: "http://localhost:5173"}
	}
	return NovoRoteador(cfg, log, v)
}

func pedir(h http.Handler, alvo string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, alvo, nil))
	return rec
}

func lerSaude(t *testing.T, rec *httptest.ResponseRecorder) saude {
	t.Helper()
	var relatorio saude
	if err := json.Unmarshal(rec.Body.Bytes(), &relatorio); err != nil {
		t.Fatalf("resposta de prontidão deveria ser JSON: %v (%s)", err, rec.Body.String())
	}
	return relatorio
}

func TestReadyReportaDependenciaEVoltaSozinho(t *testing.T) {
	banco := &verificadorFalso{err: errors.New("conexão recusada")}
	h := roteadorDeTeste(t, nil, nil, banco)

	rec := pedir(h, "/health/ready")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("sem banco, esperava 503, veio %d", rec.Code)
	}
	relatorio := lerSaude(t, rec)
	if relatorio.Status != estadoFalha || relatorio.Dependencias["banco"] != estadoFalha {
		t.Fatalf("relatório deveria acusar falha do banco: %+v", relatorio)
	}
	if strings.Contains(rec.Body.String(), "recusada") {
		t.Fatalf("resposta não pode vazar erro interno: %s", rec.Body.String())
	}

	banco.err = nil
	rec = pedir(h, "/health/ready")
	if rec.Code != http.StatusOK {
		t.Fatalf("com banco de volta, esperava 200, veio %d", rec.Code)
	}
	if relatorio := lerSaude(t, rec); relatorio.Status != estadoOK {
		t.Fatalf("relatório deveria estar ok: %+v", relatorio)
	}
}

func TestReadyAcusaCredencialAusenteComCanalConfigurado(t *testing.T) {
	cfg := &config.Config{OrigemCORS: "http://localhost:5173", ProvedorCanal: "pilot"}
	h := roteadorDeTeste(t, nil, cfg, &verificadorFalso{})

	rec := pedir(h, "/health/ready")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("credencial ausente com canal configurado, esperava 503, veio %d", rec.Code)
	}
	relatorio := lerSaude(t, rec)
	if relatorio.Dependencias["banco"] != estadoOK || relatorio.Dependencias["credencial"] != estadoFalha {
		t.Fatalf("só a credencial deveria falhar: %+v", relatorio)
	}
}

func TestLiveNaoDependeDoBanco(t *testing.T) {
	h := roteadorDeTeste(t, nil, nil, &verificadorFalso{err: errors.New("sem banco")})
	rec := pedir(h, "/health/live")
	if rec.Code != http.StatusOK {
		t.Fatalf("liveness não pode depender de dependência: veio %d", rec.Code)
	}
	if body := rec.Body.String(); body != "" {
		t.Errorf("liveness responde 200 e nada mais; veio %q", body)
	}
}

func TestLogEstruturadoTemRequestID(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&buf, nil))
	h := roteadorDeTeste(t, log, nil, &verificadorFalso{})

	pedir(h, "/health/live")

	linha := buf.String()
	for _, campo := range []string{`"request_id"`, `"method"`, `"path"`, `"http_status"`, `"duracao_ms"`} {
		if !strings.Contains(linha, campo) {
			t.Errorf("log deveria conter %s; recebido: %s", campo, linha)
		}
	}
	if strings.Contains(linha, `"request_id":""`) {
		t.Errorf("request_id não pode ser vazio: %s", linha)
	}
}

func TestCabecalhosDeSeguranca(t *testing.T) {
	rec := pedir(roteadorDeTeste(t, nil, nil, &verificadorFalso{}), "/health/live")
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
