package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/labstack/echo/v4"

	"github.com/rafabene/avantpro-prospecta/apps/api/internal/auth"
	"github.com/rafabene/avantpro-prospecta/apps/api/internal/store"
)

// Eventos é o que o SSE lê do banco.
type Eventos interface {
	UltimoEvento(ctx context.Context) (int64, error)
	EventosDepois(ctx context.Context, depois int64, limite int) ([]store.Evento, error)
}

// papeisDoTempoReal é quem recebe o SSE: todo evento hoje é de conversa, e conversa é de quem
// atende (ADR-018). A rota e a conferência periódica da sessão usam a mesma lista.
var papeisDoTempoReal = []role{roleAdmin, roleAtendente}

// pulsoDoTempoReal é o intervalo do comentário que mantém a conexão viva em proxies, e também o
// de conferir a sessão e o banco quando nenhum aviso chega. Variável para o teste encurtar.
var pulsoDoTempoReal = 15 * time.Second

// loteDeEventos é quantos eventos saem por consulta; a reconexão longa sai em vários lotes.
const loteDeEventos = 100

// Avisos acorda os streams abertos quando há evento novo no banco. Quem avisa é o LISTEN, na
// raiz de composição; o aviso não carrega o evento, só diz "olhe o banco" — o banco é a fonte, e
// assim aviso perdido ou repetido não perde nem duplica evento.
type Avisos struct {
	mu        sync.Mutex
	inscritos map[chan struct{}]struct{}
}

// NovosAvisos cria o hub vazio.
func NovosAvisos() *Avisos {
	return &Avisos{inscritos: map[chan struct{}]struct{}{}}
}

// Avisar acorda todos os streams. Não bloqueia: quem já tem aviso pendente não precisa de outro.
func (a *Avisos) Avisar() {
	if a == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for ch := range a.inscritos {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// assinar devolve o canal de avisos e o cancelamento. Sem hub, o canal é nil e nunca dispara: o
// stream confere o banco só no pulso.
func (a *Avisos) assinar() (<-chan struct{}, func()) {
	if a == nil {
		return nil, func() {}
	}
	ch := make(chan struct{}, 1)
	a.mu.Lock()
	a.inscritos[ch] = struct{}{}
	a.mu.Unlock()
	return ch, func() {
		a.mu.Lock()
		delete(a.inscritos, ch)
		a.mu.Unlock()
	}
}

// eventoDoStream é o `data` de cada evento: o tipo e o id da conversa, e o cliente busca o resto.
type eventoDoStream struct {
	Tipo string `json:"tipo"`
	ID   string `json:"id"`
}

// streamEvents atende GET /api/v1/eventos (SSE, ADR-006). Com `Last-Event-ID`, entrega primeiro
// o que veio depois dele; sem, só o que vier a partir de agora. A sessão é conferida a cada pulso:
// quem perde o papel, é desativado ou deixa a sessão expirar tem o stream fechado.
func (a *authenticator) streamEvents(c echo.Context) error {
	ctx := c.Request().Context()
	ultimo, err := a.inicioDoStream(ctx, c.Request().Header.Get("Last-Event-ID"))
	if errors.Is(err, errLastEventIDInvalido) {
		return problem(c, http.StatusBadRequest, "VALIDATION_FAILED", "Last-Event-ID inválido: use o id de um evento.")
	}
	if err != nil {
		a.logger.ErrorContext(ctx, "falha ao abrir o tempo real", "error", err)
		return problem(c, http.StatusInternalServerError, "INTERNAL", "Não foi possível abrir o tempo real.")
	}

	resp := c.Response()
	// O servidor não tem timeout de escrita, e esta rota não pode ter: a conexão fica aberta.
	_ = http.NewResponseController(resp.Writer).SetWriteDeadline(time.Time{})
	resp.Header().Set(echo.HeaderContentType, "text/event-stream")
	resp.Header().Set("Cache-Control", "no-cache")
	resp.Header().Set("X-Accel-Buffering", "no")
	resp.WriteHeader(http.StatusOK)
	resp.Flush()

	avisos, cancelar := a.avisos.assinar()
	defer cancelar()
	pulso := time.NewTicker(pulsoDoTempoReal)
	defer pulso.Stop()

	for {
		ultimo, err = a.entregarEventos(c, ultimo)
		if err != nil {
			// O cabeçalho já saiu: não há resposta de erro a dar. Fechar faz o EventSource
			// reconectar com o último id que recebeu, e nada se perde.
			if ctx.Err() == nil {
				a.logger.ErrorContext(ctx, "falha no tempo real", "error", err)
			}
			return nil
		}
		select {
		case <-ctx.Done():
			return nil
		case <-avisos:
		case <-pulso.C:
			if !a.sessaoDoStreamValida(c) {
				return nil
			}
			if _, err := fmt.Fprint(resp, ": pulso\n\n"); err != nil {
				return nil
			}
			resp.Flush()
		}
	}
}

var errLastEventIDInvalido = errors.New("last-event-id inválido")

// inicioDoStream é o id a partir do qual entregar. Um `Last-Event-ID` à frente do banco — de outro
// ambiente, ou de antes de uma restauração — parte do último que existe, senão o cliente ficaria
// sem evento até os ids o alcançarem.
func (a *authenticator) inicioDoStream(ctx context.Context, cabecalho string) (int64, error) {
	maior, err := a.eventos.UltimoEvento(ctx)
	if err != nil {
		return 0, err
	}
	if cabecalho == "" {
		return maior, nil
	}
	visto, err := strconv.ParseInt(cabecalho, 10, 64)
	if err != nil || visto < 0 {
		return 0, errLastEventIDInvalido
	}
	return min(visto, maior), nil
}

// entregarEventos escreve tudo o que há depois de `ultimo` e devolve o novo último.
func (a *authenticator) entregarEventos(c echo.Context, ultimo int64) (int64, error) {
	resp := c.Response()
	for {
		lote, err := a.eventos.EventosDepois(c.Request().Context(), ultimo, loteDeEventos)
		if err != nil {
			return ultimo, err
		}
		for _, e := range lote {
			dado, err := json.Marshal(eventoDoStream{Tipo: e.Tipo, ID: e.ConversaID})
			if err != nil {
				return ultimo, err
			}
			if _, err := fmt.Fprintf(resp, "id: %d\ndata: %s\n\n", e.ID, dado); err != nil {
				return ultimo, err
			}
			ultimo = e.ID
		}
		if len(lote) > 0 {
			resp.Flush()
		}
		if len(lote) < loteDeEventos {
			return ultimo, nil
		}
	}
}

// sessaoDoStreamValida confere a sessão sem renová-la: o stream aberto não é atividade.
func (a *authenticator) sessaoDoStreamValida(c echo.Context) bool {
	sessao, err := a.sessions.Check(c.Request().Context(), sessionTokenFromCookie(c))
	if err != nil {
		if !errors.Is(err, auth.ErrInvalidSession) && !errors.Is(err, auth.ErrExpiredSession) {
			a.logger.ErrorContext(c.Request().Context(), "falha ao conferir a sessão do tempo real", "error", err)
		}
		return false
	}
	return !sessao.MustChangePassword && slices.Contains(papeisDoTempoReal, role(sessao.Role))
}
