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
	MenorEvento(ctx context.Context) (int64, error)
	EventosDepois(ctx context.Context, depois int64, limite int) ([]store.Evento, error)
}

// papeisDoTempoReal é quem recebe o SSE de conversa: conversa é de quem atende (ADR-018). A rota e
// a conferência periódica da sessão usam a mesma lista. O evento de auditoria é a exceção, e quem
// o decide é eventoDoPapel.
var papeisDoTempoReal = []role{roleAdmin, roleAtendente}

// eventoDoPapel diz se o papel recebe este tipo de evento. O de conversa vai para quem atende; o
// de auditoria é leitura do admin (ADR-018, a mesma regra da tela da trilha), e o atendente **não**
// o recebe. O alerta de SLA estourado é do **admin**: é alerta do administrativo (F0.7), e o
// atendente continua vendo a conversa na fila de sempre.
func eventoDoPapel(tipo string, papel role) bool {
	if !slices.Contains(papeisDoTempoReal, papel) {
		return false
	}
	if tipo == store.EventoAuditoriaRegistro || tipo == store.EventoConversaSLAEstourando {
		return papel == roleAdmin
	}
	return true
}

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
// O id falta no evento de auditoria — a trilha não tem conversa —, e é o tipo que diz ao cliente o
// que recarregar.
type eventoDoStream struct {
	Tipo string  `json:"tipo"`
	ID   *string `json:"id,omitempty"`
}

// streamEvents atende GET /api/v1/eventos (SSE, ADR-006). Com `Last-Event-ID`, entrega primeiro
// o que veio depois dele; sem, só o que vier a partir de agora. A sessão é conferida a cada pulso:
// quem perde o papel, é desativado ou deixa a sessão expirar tem o stream fechado.
func (a *authenticator) streamEvents(c echo.Context) error {
	ctx := c.Request().Context()
	// O papel decide o que este stream recebe (a trilha é do admin), e vem da sessão que o
	// middleware já pôs no contexto.
	sessao, ok := sessaoDoContexto(c)
	if !ok {
		return problem(c, http.StatusUnauthorized, "UNAUTHENTICATED", "Sua sessão expirou. Entre de novo.")
	}
	papel := role(sessao.Role)

	ultimo, recarregar, err := a.inicioDoStream(ctx, c.Request().Header.Get("Last-Event-ID"))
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

	// O `Last-Event-ID` caiu no buraco da retenção: avisar para recarregar tudo é mais honesto que
	// entregar só o que restou como se nada tivesse se perdido. O aviso vai **sem** `id` — não é um
	// evento da sequência, e não deve mover o `Last-Event-ID` do cliente —, e o stream segue do
	// topo: o cliente recarrega o estado pelas consultas, e daqui em diante recebe só o que chega.
	if recarregar {
		if dado, err := json.Marshal(eventoDoStream{Tipo: store.EventoRecarregar}); err == nil {
			_, _ = fmt.Fprintf(resp, "data: %s\n\n", dado)
			resp.Flush()
		}
	}

	avisos, cancelar := a.avisos.assinar()
	defer cancelar()
	pulso := time.NewTicker(pulsoDoTempoReal)
	defer pulso.Stop()

	for {
		ultimo, err = a.entregarEventos(c, ultimo, papel)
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
			// O papel pode ter mudado desde a conexão: quem foi rebaixado de admin deixa de
			// receber a trilha na mesma conexão, sem precisar reconectar.
			novo, continua := a.papelDoStream(c)
			if !continua {
				return nil
			}
			papel = novo
			if _, err := fmt.Fprint(resp, ": pulso\n\n"); err != nil {
				return nil
			}
			resp.Flush()
		}
	}
}

var errLastEventIDInvalido = errors.New("last-event-id inválido")

// inicioDoStream é o id a partir do qual entregar, e se o cliente precisa recarregar tudo. Um
// `Last-Event-ID` à frente do banco — de outro ambiente, ou de antes de uma restauração — parte do
// último que existe, senão o cliente ficaria sem evento até os ids o alcançarem.
//
// O `Last-Event-ID` mais antigo que a retenção é o outro caso: o que o cliente viu já não está na
// tabela, e o próximo evento que sobrou salta do id dele — há buraco. Aí o honesto é avisar para
// recarregar, e o stream parte do topo (só o que vier), porque o cliente vai rebuscar o estado
// pelas consultas. `visto = 0` não é buraco: é quem ainda não viu nada, e não há id zero a perder.
func (a *authenticator) inicioDoStream(ctx context.Context, cabecalho string) (inicio int64, recarregar bool, err error) {
	maior, err := a.eventos.UltimoEvento(ctx)
	if err != nil {
		return 0, false, err
	}
	if cabecalho == "" {
		return maior, false, nil
	}
	visto, err := strconv.ParseInt(cabecalho, 10, 64)
	if err != nil || visto < 0 {
		return 0, false, errLastEventIDInvalido
	}
	if visto > 0 {
		menor, err := a.eventos.MenorEvento(ctx)
		if err != nil {
			return 0, false, err
		}
		// `menor - 1` é o último id contíguo ao que sobrou: quem viu ele recebe o `menor` sem
		// buraco. Qualquer coisa abaixo disso perdeu evento.
		if menor > 0 && visto < menor-1 {
			return maior, true, nil
		}
	}
	return min(visto, maior), false, nil
}

// entregarEventos escreve tudo o que há depois de `ultimo` e devolve o novo último. O tipo que o
// papel não pode ver é pulado — mas o `ultimo` anda mesmo assim: o evento não entregue não pode
// voltar na reconexão seguinte.
func (a *authenticator) entregarEventos(c echo.Context, ultimo int64, papel role) (int64, error) {
	resp := c.Response()
	for {
		lote, err := a.eventos.EventosDepois(c.Request().Context(), ultimo, loteDeEventos)
		if err != nil {
			return ultimo, err
		}
		for _, e := range lote {
			ultimo = e.ID
			if !eventoDoPapel(e.Tipo, papel) {
				continue
			}
			dado, err := json.Marshal(eventoDoStream{Tipo: e.Tipo, ID: e.ConversaID})
			if err != nil {
				return ultimo, err
			}
			if _, err := fmt.Fprintf(resp, "id: %d\ndata: %s\n\n", e.ID, dado); err != nil {
				return ultimo, err
			}
		}
		if len(lote) > 0 {
			resp.Flush()
		}
		if len(lote) < loteDeEventos {
			return ultimo, nil
		}
	}
}

// papelDoStream confere a sessão sem renová-la — o stream aberto não é atividade — e devolve o
// papel, que decide o que ele recebe. Quem perde o papel, é desativado ou deixa a sessão expirar
// para de receber: o stream é fechado, e a reconexão leva `401` ou `403`.
func (a *authenticator) papelDoStream(c echo.Context) (role, bool) {
	sessao, err := a.sessions.Check(c.Request().Context(), sessionTokenFromCookie(c))
	if err != nil {
		if !errors.Is(err, auth.ErrInvalidSession) && !errors.Is(err, auth.ErrExpiredSession) {
			a.logger.ErrorContext(c.Request().Context(), "falha ao conferir a sessão do tempo real", "error", err)
		}
		return "", false
	}
	papel := role(sessao.Role)
	if sessao.MustChangePassword || !slices.Contains(papeisDoTempoReal, papel) {
		return "", false
	}
	return papel, true
}
