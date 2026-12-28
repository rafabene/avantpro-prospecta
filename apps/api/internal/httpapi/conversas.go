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
	"github.com/rafabene/avantpro-prospecta/apps/api/internal/whatsapp"
)

// Conversas é o que a inbox lê e a posse da conversa.
type Conversas interface {
	Conversa(ctx context.Context, id string) (store.Conversa, error)
	ListarConversas(ctx context.Context, filtro store.ConversaFiltro) ([]store.Conversa, int, error)
	// ListarPendencias deriva o que o sistema espera de alguém (F0.7); a conta da espera útil é
	// do store, e o fuso da escola vem de fora, como configuração.
	ListarPendencias(ctx context.Context, filtro store.PendenciaFiltro, loc *time.Location) ([]store.Pendencia, int, *store.PosicaoNaFila, error)
	ListarMensagens(ctx context.Context, conversaID string, filtro store.MensagemFiltro) ([]store.Mensagem, *store.PosicaoNaThread, error)
	AssumirConversa(ctx context.Context, id string, ttl time.Duration, autor store.AuditEvent) (store.Conversa, error)
	RenovarPosse(ctx context.Context, id, atorID string, ttl time.Duration) (store.Conversa, error)
	LiberarConversa(ctx context.Context, id string, autor store.AuditEvent) (store.Conversa, error)
	EncerrarConversa(ctx context.Context, id string, autor store.AuditEvent) (store.Conversa, error)
	EnviarPelaInbox(ctx context.Context, envio store.EnvioDaInbox, despachar store.Despacho) (store.Mensagem, bool, error)
}

// ConsultaDeJanela é o que a inbox pergunta ao canal sobre a janela de mensagem livre. O
// adaptador é montado na raiz de composição; aqui só se conhece a porta (ADR-017).
type ConsultaDeJanela interface {
	JanelaAberta(ctx context.Context, destino whatsapp.Destino, ultimaEntrada time.Time) (whatsapp.Janela, error)
	Capabilities(ctx context.Context) (whatsapp.Capabilities, error)
}

var estadosDaConversa = map[string]bool{"bot": true, "aguardando_humano": true, "humano": true, "encerrada": true}

// listConversations atende GET /api/v1/conversas: a fila primeiro, por tempo de espera.
func (a *authenticator) listConversations(c echo.Context) error {
	p, ok := paginacaoDaConsulta(c)
	if !ok {
		return problem(c, http.StatusBadRequest, "VALIDATION_FAILED", "Os parâmetros de paginação precisam ser números.")
	}
	filtro := store.ConversaFiltro{Limit: p.porPagina, Offset: p.deslocamento}
	if estado := c.QueryParam("estado"); estado != "" {
		if !estadosDaConversa[estado] {
			return problem(c, http.StatusBadRequest, "VALIDATION_FAILED", "Estado inválido: use bot, aguardando_humano, humano ou encerrada.")
		}
		filtro.Estado = estado
	}
	// O fuso e o agora pedem o SLA derivado: é a lista quem carrega o destaque, e o relógio útil
	// não se refaz no navegador.
	filtro.Fuso = a.fuso
	filtro.Agora = time.Now()

	conversas, total, err := a.conversas.ListarConversas(c.Request().Context(), filtro)
	if err != nil {
		a.logger.ErrorContext(c.Request().Context(), "falha ao listar conversas", "error", err)
		return problem(c, http.StatusInternalServerError, "INTERNAL", "Não foi possível listar as conversas.")
	}
	data := make([]api.Conversa, 0, len(conversas))
	for _, conversa := range conversas {
		// O veredito do SLA já veio calculado do store; a tela só o recebe.
		estourando := conversa.SLAEstourando
		recurso := recursoDaConversa(conversa)
		recurso.SlaEstourando = &estourando
		data = append(data, recurso)
	}
	return c.JSON(http.StatusOK, lista[api.Conversa]{Data: data, Meta: p.meta(total)})
}

// getConversation atende GET /api/v1/conversas/{id}: a conversa com a janela, que é o que diz
// ao compositor se o atendente escreve texto livre ou escolhe template.
func (a *authenticator) getConversation(c echo.Context) error {
	id, ok := idDaConversa(c)
	if !ok {
		return conversaNaoEncontrada(c)
	}
	conversa, err := a.conversas.Conversa(c.Request().Context(), id)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return conversaNaoEncontrada(c)
	case err != nil:
		a.logger.ErrorContext(c.Request().Context(), "falha ao ler a conversa", "error", err)
		return problem(c, http.StatusInternalServerError, "INTERNAL", "Não foi possível abrir a conversa.")
	}

	janela := a.janelaDa(c.Request().Context(), conversa)
	r := recursoDaConversa(conversa)
	detalhe := api.ConversaDetalhe{
		Id: r.Id, ContatoId: r.ContatoId, Contato: r.Contato, Estado: api.ConversaDetalheEstado(r.Estado),
		DonoId: r.DonoId, Dono: r.Dono, PosseExpiraEm: r.PosseExpiraEm,
		UltimaMensagemEm: r.UltimaMensagemEm, AguardandoDesde: r.AguardandoDesde,
		JanelaAberta: janela.Aberta,
	}
	if !janela.Expira.IsZero() {
		expira := janela.Expira
		detalhe.JanelaExpiraEm = &expira
	}
	return c.JSON(http.StatusOK, detalhe)
}

// janelaDa pergunta ao canal se a janela está aberta. Sem canal ligado, ou quando ele falha,
// vale a regra local sobre a última mensagem recebida: o detalhe não deixa de abrir por um
// campo, e o envio volta a perguntar antes de mandar. Canal que não aplica janela a declara
// aberta — o domínio pergunta em vez de presumir (ADR-017, regra 9).
func (a *authenticator) janelaDa(ctx context.Context, conversa store.Conversa) whatsapp.Janela {
	var ultimaEntrada time.Time
	if conversa.UltimaMensagemRecebidaEm != nil {
		ultimaEntrada = *conversa.UltimaMensagemRecebidaEm
	}
	if a.janela == nil {
		return whatsapp.JanelaLocal(ultimaEntrada, time.Now())
	}

	capacidades, err := a.janela.Capabilities(ctx)
	if err == nil && !capacidades.Janela {
		return whatsapp.Janela{Aberta: true}
	}
	janela, err := a.janela.JanelaAberta(ctx, destinoDa(conversa), ultimaEntrada)
	if err != nil {
		// A queda do provedor o adaptador já resolve com a regra local; o que chega aqui é recusa
		// nossa (credencial, destino), que não pode passar em silêncio.
		a.logger.ErrorContext(ctx, "canal recusou a consulta da janela; aplicando a regra local", "error", err, "conversa", conversa.ID)
		return whatsapp.JanelaLocal(ultimaEntrada, time.Now())
	}
	return janela
}

// claimConversation atende POST /api/v1/conversas/{id}/assumir.
func (a *authenticator) claimConversation(c echo.Context) error {
	id, ok := idDaConversa(c)
	if !ok {
		return conversaNaoEncontrada(c)
	}
	conversa, err := a.conversas.AssumirConversa(c.Request().Context(), id, a.ttlDaPosse, a.autor(c))
	return a.respostaDaPosse(c, conversa, err, "assumir")
}

// renewConversationClaim atende POST /api/v1/conversas/{id}/heartbeat.
func (a *authenticator) renewConversationClaim(c echo.Context) error {
	id, ok := idDaConversa(c)
	if !ok {
		return conversaNaoEncontrada(c)
	}
	conversa, err := a.conversas.RenovarPosse(c.Request().Context(), id, atorDaSessao(c), a.ttlDaPosse)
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

// closeConversation atende POST /api/v1/conversas/{id}/encerrar: o dono fecha a conversa que
// resolveu.
func (a *authenticator) closeConversation(c echo.Context) error {
	id, ok := idDaConversa(c)
	if !ok {
		return conversaNaoEncontrada(c)
	}
	conversa, err := a.conversas.EncerrarConversa(c.Request().Context(), id, a.autor(c))
	return a.respostaDaPosse(c, conversa, err, "encerrar")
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

// respostaDaPosse traduz o resultado das ações de posse, que recusam pelos mesmos motivos.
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
		Id:        openapi_types.UUID(uuid.MustParse(c.ID)),
		ContatoId: &contato,
		Contato: api.ContatoDaConversa{
			Id: contato, Nome: c.Contato.Nome, Telefone: c.Contato.Telefone,
		},
		Estado:           api.ConversaEstado(c.Estado),
		PosseExpiraEm:    c.PosseExpiraEm,
		UltimaMensagemEm: c.UltimaMensagemRecebidaEm,
		AguardandoDesde:  c.AguardandoDesde,
	}
	if c.DonoID != nil {
		dono := openapi_types.UUID(uuid.MustParse(*c.DonoID))
		recurso.DonoId = &dono
		// A FK garante o usuário; sem e-mail, o objeto ficaria inválido, e o id já está acima.
		if c.DonoEmail != nil {
			recurso.Dono = &struct {
				Email openapi_types.Email `json:"email"`
				Id    openapi_types.UUID  `json:"id"`
			}{Email: openapi_types.Email(*c.DonoEmail), Id: dono}
		}
	}
	return recurso
}
