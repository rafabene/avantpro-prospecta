package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/rafabene/avantpro-prospecta/apps/api/internal/api"
	"github.com/rafabene/avantpro-prospecta/apps/api/internal/store"
)

// TTLDaPosse é quanto a posse vale sem heartbeat (ADR-005). A tela manda o heartbeat a cada 30
// segundos: três perdidos pela rede não derrubam a posse, e a conversa abandonada volta à fila
// em até 2 minutos, folgado dentro do SLA de 20.
const TTLDaPosse = 2 * time.Minute

// Conversas é o que a inbox precisa da posse da conversa.
type Conversas interface {
	AssumirConversa(ctx context.Context, id string, ttl time.Duration, autor store.AuditEvent) (store.Conversa, error)
	RenovarPosse(ctx context.Context, id, atorID string, ttl time.Duration) (store.Conversa, error)
	LiberarConversa(ctx context.Context, id string, autor store.AuditEvent) (store.Conversa, error)
}

// claimConversation atende POST /api/v1/conversas/{id}/assumir.
func (a *authenticator) claimConversation(c echo.Context) error {
	id, ok := idDaConversa(c)
	if !ok {
		return conversaNaoEncontrada(c)
	}
	conversa, err := a.conversas.AssumirConversa(c.Request().Context(), id, TTLDaPosse, a.autor(c))
	return a.respostaDaPosse(c, conversa, err, "assumir")
}

// renewConversationClaim atende POST /api/v1/conversas/{id}/heartbeat.
func (a *authenticator) renewConversationClaim(c echo.Context) error {
	id, ok := idDaConversa(c)
	if !ok {
		return conversaNaoEncontrada(c)
	}
	conversa, err := a.conversas.RenovarPosse(c.Request().Context(), id, atorDaSessao(c), TTLDaPosse)
	return a.respostaDaPosse(c, conversa, err, "renovar a posse")
}

// releaseConversation atende POST /api/v1/conversas/{id}/liberar.
func (a *authenticator) releaseConversation(c echo.Context) error {
	id, ok := idDaConversa(c)
	if !ok {
		return conversaNaoEncontrada(c)
	}
	conversa, err := a.conversas.LiberarConversa(c.Request().Context(), id, a.autor(c))
	return a.respostaDaPosse(c, conversa, err, "liberar")
}

// autor é o ator e o request_id da requisição; a ação e o alvo são de quem aplica o ato.
func (a *authenticator) autor(c echo.Context) store.AuditEvent {
	return store.AuditEvent{AtorID: atorDaSessao(c), RequestID: c.Response().Header().Get(echo.HeaderXRequestID)}
}

// idDaConversa recusa o id que não é uuid antes do banco, onde viraria erro de sintaxe e `500`.
// Para o cliente, id malformado e conversa inexistente são a mesma coisa.
func idDaConversa(c echo.Context) (string, bool) {
	id := c.Param("id")
	_, err := uuid.Parse(id)
	return id, err == nil
}

func conversaNaoEncontrada(c echo.Context) error {
	return problem(c, http.StatusNotFound, "NOT_FOUND", "Conversa não encontrada.")
}

// respostaDaPosse traduz o resultado das três ações de posse, que recusam pelos mesmos motivos.
func (a *authenticator) respostaDaPosse(c echo.Context, conversa store.Conversa, err error, acao string) error {
	var deOutro *store.PosseDeOutro
	switch {
	case err == nil:
		return c.JSON(http.StatusOK, recursoDaConversa(conversa))
	case errors.Is(err, store.ErrNotFound):
		return conversaNaoEncontrada(c)
	case errors.As(err, &deOutro):
		return problemPosseDeOutro(c, deOutro)
	case errors.Is(err, store.ErrSemPosse):
		return problem(c, http.StatusConflict, "SEM_POSSE", "Você não está mais com esta conversa: ela voltou para a fila.")
	case errors.Is(err, store.ErrConversaEncerrada):
		return problem(c, http.StatusConflict, "CONVERSA_ENCERRADA", "Esta conversa já foi encerrada.")
	default:
		a.logger.ErrorContext(c.Request().Context(), "falha na posse da conversa", "error", err, "acao", acao)
		return problem(c, http.StatusInternalServerError, "INTERNAL", "Não foi possível "+acao+" a conversa.")
	}
}

// problemPosseDeOutro é o `409` que diz quem tem a conversa: o detail para a tela mostrar, e o
// `dono` para ela não precisar ler o texto.
func problemPosseDeOutro(c echo.Context, e *store.PosseDeOutro) error {
	p := newProblem(c, http.StatusConflict, "POSSE_DE_OUTRO", tituloDe("POSSE_DE_OUTRO"))
	detail := "A conversa está com o bot."
	if !e.Bot {
		detail = e.DonoEmail + " já está com esta conversa."
	}
	p.Detail = &detail

	resposta := api.PosseDeOutro{
		Type: p.Type, Title: p.Title, Status: p.Status, Code: p.Code, Detail: p.Detail, Instance: p.Instance,
	}
	if !e.Bot {
		resposta.Dono = &struct {
			Email openapi_types.Email `json:"email"`
			Id    openapi_types.UUID  `json:"id"`
		}{Email: openapi_types.Email(e.DonoEmail), Id: uuid.MustParse(e.DonoID)}
	}
	body, err := json.Marshal(resposta)
	if err != nil {
		return c.NoContent(http.StatusInternalServerError)
	}
	return c.Blob(http.StatusConflict, "application/problem+json", body)
}

func recursoDaConversa(c store.Conversa) api.Conversa {
	contato := openapi_types.UUID(uuid.MustParse(c.ContatoID))
	recurso := api.Conversa{
		Id:              openapi_types.UUID(uuid.MustParse(c.ID)),
		ContatoId:       &contato,
		Estado:          api.ConversaEstado(c.Estado),
		PosseExpiraEm:   c.PosseExpiraEm,
		AguardandoDesde: c.AguardandoDesde,
	}
	if c.DonoID != nil {
		dono := openapi_types.UUID(uuid.MustParse(*c.DonoID))
		recurso.DonoId = &dono
	}
	return recurso
}
