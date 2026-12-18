package httpapi

import (
	"bytes"
	"context"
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

func roteadorDeTeste(t *testing.T, log *slog.Logger, v Verificador) http.Handler {
	t.Helper()
	if log == nil {
		log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	return NovoRoteador(&config.Config{OrigemCORS: "http://localhost:5173"}, log, v)
}

func pedir(h http.Handler, alvo string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, alvo, nil))
	return rec
}

func TestReadyReportaBancoForaESeRecupera(t *testing.T) {
	banco := &verificadorFalso{err: errors.New("conexão recusada")}
	h := roteadorDeTeste(t, nil, banco)

	if rec := pedir(h, "/health/ready"); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("sem banco, esperava 503, veio %d", rec.Code)
	}

	// Banco volta: a próxima chamada já é 200, sem reiniciar o processo.
	banco.err = nil
	if rec := pedir(h, "/health/ready"); rec.Code != http.StatusOK {
		t.Fatalf("com banco de volta, esperava 200, veio %d", rec.Code)
	}
}

func TestLiveNaoDependeDoBanco(t *testing.T) {
	h := roteadorDeTeste(t, nil, &verificadorFalso{err: errors.New("sem banco")})
	if rec := pedir(h, "/health/live"); rec.Code != http.StatusOK {
		t.Fatalf("liveness não pode depender de dependência: veio %d", rec.Code)
	}
}

func TestLogEstruturadoTemRequestID(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&buf, nil))
	h := roteadorDeTeste(t, log, &verificadorFalso{})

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
	rec := pedir(roteadorDeTeste(t, nil, &verificadorFalso{}), "/health/live")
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
