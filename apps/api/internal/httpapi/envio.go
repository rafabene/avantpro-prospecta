package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/labstack/echo/v4"

	"github.com/rafabene/avantpro-prospecta/apps/api/internal/api"
	"github.com/rafabene/avantpro-prospecta/apps/api/internal/store"
	"github.com/rafabene/avantpro-prospecta/apps/api/internal/whatsapp"
)

// EnvioDoCanal é a porta de envio de mensagem livre e de template; o adaptador é montado na raiz
// de composição (ADR-017).
type EnvioDoCanal interface {
	Enviar(ctx context.Context, envio whatsapp.Envio) (whatsapp.Comprovante, error)
	EnviarTemplate(ctx context.Context, envio whatsapp.EnvioTemplate) (whatsapp.Comprovante, error)
}

// Os limites do texto e da chave. O texto é o teto da mensagem de texto do WhatsApp.
const (
	maxTextoDoEnvio = 4096
	maxChaveDoEnvio = 255
)

// falhaDoCanal marca o erro que veio da chamada ao canal, para não se confundir com o do banco.
type falhaDoCanal struct{ err error }

func (f *falhaDoCanal) Error() string { return f.err.Error() }
func (f *falhaDoCanal) Unwrap() error { return f.err }

// errJanelaFechada é a recusa antes do canal: fora da janela, texto livre não sai.
var errJanelaFechada = errors.New("janela de mensagem livre fechada")

// Os códigos de recusa do provedor que têm tradução no catálogo; o resto é queda do canal para
// o atendente, que não tem o que corrigir.
var (
	recusasDeJanela = map[string]bool{
		"META_OUTSIDE_24H_WINDOW": true, "FLOW_WINDOW_CLOSED": true, "SERVICE_WINDOW_CLOSED": true,
	}
	recusasDeNumero = map[string]bool{
		"WHATSAPP_INSTANCE_NOT_CONNECTED": true, "NUMBER_NOT_FOUND_REMOVED": true,
	}
	// O catálogo é lido antes do envio, mas o template pode perder a aprovação no meio.
	recusasDeTemplate = map[string]bool{"META_TEMPLATE_NOT_APPROVED": true, "TEMPLATE_NOT_FOUND": true}
)

// sendConversationMessage atende POST /api/v1/conversas/{id}/mensagens: o dono envia texto livre
// ou template.
func (a *authenticator) sendConversationMessage(c echo.Context) error {
	id, ok := idDaConversa(c)
	if !ok {
		return conversaNaoEncontrada(c)
	}
	chave := strings.TrimSpace(c.Request().Header.Get("Idempotency-Key"))
	if chave == "" || len(chave) > maxChaveDoEnvio {
		return problem(c, http.StatusBadRequest, "VALIDATION_FAILED", "Envie o cabeçalho Idempotency-Key, com até 255 caracteres.")
	}
	var body api.EnvioDeMensagem
	if err := c.Bind(&body); err != nil {
		return problem(c, http.StatusBadRequest, "VALIDATION_FAILED", "Não foi possível ler os dados enviados.")
	}
	if body.Texto != nil && body.Template != nil {
		return problem(c, http.StatusBadRequest, "VALIDATION_FAILED", "Envie texto ou template, não os dois.")
	}
	if body.Template != nil {
		return a.enviarTemplate(c, id, chave, *body.Template)
	}

	texto := ""
	if body.Texto != nil {
		texto = *body.Texto
	}
	if utf8.RuneCountInString(texto) > maxTextoDoEnvio {
		return problemFields(c, "VALIDATION_FAILED", []erroDeCampo{
			{Campo: "texto", Codigo: "TOO_LONG", Mensagem: "A mensagem passa de 4096 caracteres"},
		})
	}
	if strings.TrimSpace(texto) == "" {
		return problem(c, http.StatusUnprocessableEntity, "REQUIRED_FIELD", "Escreva a mensagem antes de enviar.")
	}

	ctx := c.Request().Context()
	if a.envio == nil {
		return problem(c, http.StatusServiceUnavailable, "CHANNEL_UNAVAILABLE", "O canal de mensagens não está ligado.")
	}
	envio := store.EnvioDaInbox{ConversaID: id, AutorID: atorDaSessao(c), Texto: texto, Chave: chave}
	mensagem, _, err := a.conversas.EnviarPelaInbox(ctx, envio, func(ctx context.Context, conversa store.Conversa) (whatsapp.Comprovante, error) {
		if !a.janelaDa(ctx, conversa).Aberta {
			return whatsapp.Comprovante{}, errJanelaFechada
		}
		comprovante, err := a.envio.Enviar(ctx, whatsapp.Envio{
			Destino: destinoDa(conversa), ChaveDeIdempotencia: envio.ChaveNoCanal(), Texto: texto,
		})
		if err != nil {
			return whatsapp.Comprovante{}, &falhaDoCanal{err: err}
		}
		return comprovante, nil
	})
	if err != nil {
		return a.recusaDoEnvio(c, id, err)
	}
	return c.JSON(http.StatusCreated, recursoDaMensagem(mensagem))
}

// enviarTemplate manda o template do catálogo. Não olha a janela: é o template que fala com o
// contato depois das 24h (ADR-001). O texto que fica na thread é o aprovado, preenchido.
func (a *authenticator) enviarTemplate(c echo.Context, id, chave string, pedido api.EnvioDeTemplate) error {
	ctx := c.Request().Context()
	if a.envio == nil || a.templates == nil {
		return problem(c, http.StatusServiceUnavailable, "CHANNEL_UNAVAILABLE", "O canal de mensagens não está ligado.")
	}
	catalogo, err := a.templates.Templates(ctx)
	if err != nil {
		a.logger.WarnContext(ctx, "o canal não entregou o catálogo de templates", "error", err, "conversa", id)
		return problemCanalIndisponivel(c)
	}
	template, variaveis, recusa := templateDoEnvio(catalogo, pedido)
	if recusa != nil {
		return recusa.responder(c)
	}

	envio := store.EnvioDaInbox{
		ConversaID: id, AutorID: atorDaSessao(c), Texto: template.Preencher(variaveis), Chave: chave,
		Template: &store.TemplateDoEnvio{Nome: template.Nome, Categoria: template.Categoria, Variaveis: variaveis},
	}
	mensagem, _, err := a.conversas.EnviarPelaInbox(ctx, envio, func(ctx context.Context, conversa store.Conversa) (whatsapp.Comprovante, error) {
		comprovante, err := a.envio.EnviarTemplate(ctx, whatsapp.EnvioTemplate{
			Destino: destinoDa(conversa), ChaveDeIdempotencia: envio.ChaveNoCanal(),
			Template: template.ID, Variaveis: variaveis,
		})
		if err != nil {
			return whatsapp.Comprovante{}, &falhaDoCanal{err: err}
		}
		return comprovante, nil
	})
	if err != nil {
		return a.recusaDoEnvio(c, id, err)
	}
	return c.JSON(http.StatusCreated, recursoDaMensagem(mensagem))
}

// recusaDoEnvio traduz o que impediu o envio. Nada aqui deixou mensagem na thread.
func (a *authenticator) recusaDoEnvio(c echo.Context, conversa string, err error) error {
	ctx := c.Request().Context()
	var deOutro *store.PosseDeOutro
	var doCanal *whatsapp.ProviderError
	var canal *falhaDoCanal
	switch {
	case errors.Is(err, store.ErrNotFound):
		return conversaNaoEncontrada(c)
	case errors.As(err, &deOutro):
		return problemPosseDeOutro(c, deOutro)
	case errors.Is(err, store.ErrSemPosse):
		return problem(c, http.StatusConflict, "SEM_POSSE", "Assuma a conversa para responder.")
	case errors.Is(err, store.ErrConversaEncerrada):
		return problem(c, http.StatusConflict, "CONVERSA_ENCERRADA", "Esta conversa já foi encerrada.")
	case errors.Is(err, store.ErrConflitoDeIdempotencia):
		return problem(c, http.StatusConflict, "IDEMPOTENCY_CONFLICT", "Esta chave de envio já foi usada com outra mensagem.")
	case errors.Is(err, errJanelaFechada):
		return problemJanelaFechada(c)
	case errors.As(err, &doCanal):
		switch {
		case recusasDeJanela[doCanal.Codigo]:
			return problemJanelaFechada(c)
		case recusasDeTemplate[doCanal.Codigo]:
			a.logger.WarnContext(ctx, "o canal recusou o template do catálogo", "error", err, "conversa", conversa)
			return problem(c, http.StatusUnprocessableEntity, "TEMPLATE_NAO_APROVADO", "Este template não está aprovado para envio.")
		case recusasDeNumero[doCanal.Codigo]:
			a.logger.ErrorContext(ctx, "o canal recusou o envio: número desconectado", "error", err, "conversa", conversa)
			return problem(c, http.StatusServiceUnavailable, "CHANNEL_UNAVAILABLE", "O número de WhatsApp está desconectado. Nada foi enviado.")
		case doCanal.Transient:
			a.logger.WarnContext(ctx, "o canal não aceitou o envio agora", "error", err, "conversa", conversa)
		default:
			// Recusa definitiva sem tradução: credencial, payload ou destino. O atendente não tem o
			// que corrigir, e a causa não pode passar em silêncio.
			a.logger.ErrorContext(ctx, "o canal recusou o envio", "error", err, "conversa", conversa)
		}
		return problemCanalIndisponivel(c)
	case errors.Is(err, whatsapp.ErrMissingIdempotencyKey), errors.Is(err, whatsapp.ErrEmptyDestination),
		errors.Is(err, whatsapp.ErrEmptyContent):
		// Pedido nosso malformado para a porta: é bug, e não queda do canal.
		a.logger.ErrorContext(ctx, "pedido de envio inválido para o canal", "error", err, "conversa", conversa)
		return problem(c, http.StatusInternalServerError, "INTERNAL", "Não foi possível enviar a mensagem.")
	case errors.As(err, &canal):
		// Timeout ou rede, depois das tentativas do adaptador.
		a.logger.WarnContext(ctx, "o canal não respondeu ao envio", "error", err, "conversa", conversa)
		return problemCanalIndisponivel(c)
	default:
		a.logger.ErrorContext(ctx, "falha ao enviar a mensagem", "error", err, "conversa", conversa)
		return problem(c, http.StatusInternalServerError, "INTERNAL", "Não foi possível enviar a mensagem.")
	}
}

func problemJanelaFechada(c echo.Context) error {
	return problem(c, http.StatusConflict, "JANELA_FECHADA", "A janela de 24 horas fechou: para falar com o contato, use um template.")
}

func problemCanalIndisponivel(c echo.Context) error {
	return problem(c, http.StatusServiceUnavailable, "PROVIDER_UNAVAILABLE", "O canal de mensagens não respondeu. Nada foi enviado; tente de novo.")
}

func destinoDa(conversa store.Conversa) whatsapp.Destino {
	destino := whatsapp.Destino{}
	if conversa.Contato.Telefone != nil {
		destino.Telefone = *conversa.Contato.Telefone
	}
	if conversa.Contato.BSUID != nil {
		destino.BSUID = *conversa.Contato.BSUID
	}
	return destino
}
