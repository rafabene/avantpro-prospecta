package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rafabene/avantpro-prospecta/apps/api/internal/config"
	"github.com/rafabene/avantpro-prospecta/apps/api/internal/store"
	"github.com/rafabene/avantpro-prospecta/apps/api/internal/whatsapp"
)

func lerRelatorioDoCanal(t *testing.T, rec *httptest.ResponseRecorder) canalReport {
	t.Helper()
	var relatorio canalReport
	if err := json.Unmarshal(rec.Body.Bytes(), &relatorio); err != nil {
		t.Fatalf("a resposta do canal deveria ser JSON: %v (%s)", err, rec.Body.String())
	}
	return relatorio
}

// O canal tem relatório **próprio**, e não é dependência do `ready`: com o canal caído a API
// continua servindo o inbox, e um `fail` no `ready` responderia `503` — que tira a instância de
// rotação, que é o que a ADR-016 não quer.
func TestCanalCaidoNaoDerrubaOReady(t *testing.T) {
	db := &fakeBanco{
		canal: store.EstadoDoCanal{
			State:       whatsapp.ChannelDisconnected,
			Event:       "PARTNER_REMOVED",
			Reason:      "PRIMARY_INACTIVITY",
			InitiatedBy: "SYSTEM",
			OccurredAt:  time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC),
		},
		canalConhecido: true,
	}
	h := routerForTest(t, nil, nil, db)

	if rec := doGet(h, "/health/ready"); rec.Code != http.StatusOK {
		t.Fatalf("o canal caído não pode derrubar o ready: veio %d", rec.Code)
	}

	rec := doGet(h, "/health/channel")
	if rec.Code != http.StatusOK {
		t.Fatalf("o relatório do canal responde 200, veio %d", rec.Code)
	}
	relatorio := lerRelatorioDoCanal(t, rec)
	if relatorio.State != whatsapp.ChannelDisconnected || relatorio.Event != "PARTNER_REMOVED" ||
		relatorio.Reason != "PRIMARY_INACTIVITY" || relatorio.InitiatedBy != "SYSTEM" {
		t.Fatalf("relatório: %+v", relatorio)
	}
	if relatorio.Since != "2026-12-20T12:00:00Z" {
		t.Fatalf("since: %q", relatorio.Since)
	}
}

// Nunca soubemos de nada do canal: o silêncio não é "conectado".
func TestCanalSemAvisoNenhum(t *testing.T) {
	h := routerForTest(t, nil, nil, &fakeBanco{})

	rec := doGet(h, "/health/channel")
	if rec.Code != http.StatusOK {
		t.Fatalf("veio %d", rec.Code)
	}
	if relatorio := lerRelatorioDoCanal(t, rec); relatorio.State != stateUnknown {
		t.Fatalf("relatório: %+v", relatorio)
	}
}

// Não conseguir ler é falha de verdade: `503`, e sem o erro interno na resposta.
func TestCanalComFalhaDeLeitura(t *testing.T) {
	h := routerForTest(t, nil, nil, &fakeBanco{canalErr: errors.New("conexão recusada")})

	rec := doGet(h, "/health/channel")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("veio %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "recusada") {
		t.Fatalf("resposta não pode vazar erro interno: %s", rec.Body.String())
	}
}

// O aceite pede duas coisas: o evento auditado (a ingestão grava) **e** o log de aviso. A trilha
// é de quem audita depois; o log é de quem está de plantão agora — e nenhum dos dois substitui o
// outro.
func TestAvisoDeContaViraLogDeAviso(t *testing.T) {
	var registros bytes.Buffer
	log := slog.New(slog.NewTextHandler(&registros, &slog.HandlerOptions{Level: slog.LevelWarn}))

	h := NewRouter(&config.Config{CORSOrigin: "http://localhost:5173"}, log, &fakeBanco{},
		&Canal{
			Recebedor: &recebedorFalso{evento: whatsapp.Evento{
				AccountUpdates: []whatsapp.AccountUpdate{{
					Event: "PARTNER_REMOVED", Reason: "PRIMARY_INACTIVITY", InitiatedBy: "SYSTEM",
				}},
			}},
			Processador: &processadorFalso{},
		}, nil)

	entregar(h, `{}`, "assinatura")

	saida := registros.String()
	if !strings.Contains(saida, "level=WARN") {
		t.Fatalf("aviso de operação é warn: %s", saida)
	}
	if !strings.Contains(saida, "PARTNER_REMOVED") || !strings.Contains(saida, "PRIMARY_INACTIVITY") {
		t.Fatalf("o aviso de conta tem de aparecer no log: %s", saida)
	}
}
