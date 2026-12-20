package httpapi

import (
	"errors"
	"io"
	"net/http"

	"github.com/labstack/echo/v4"

	"github.com/rafabene/avantpro-prospecta/apps/api/internal/store"
	"github.com/rafabene/avantpro-prospecta/apps/api/internal/whatsapp"
)

// Canal é o lado de entrada do canal de mensagens: quem valida a entrega e quem a processa. Os
// dois vêm da composição, e a rota só é registrada com os dois — aceitar entrega que ninguém
// processa seria `200` mentiroso, e o provedor não repete o que ele acha que foi aceito.
type Canal struct {
	Recebedor   whatsapp.Recebedor
	Processador whatsapp.Processador
}

// limiteDaEntrega é o teto do corpo desta rota. Ela é pública, então o teto é defesa: corpo
// maior que isso é anomalia de quem manda, e a resposta diz isso em vez de estourar memória.
const limiteDaEntrega = 1 << 20

// receberWebhook serve a entrega do provedor: confere a assinatura, processa **na requisição**
// e responde.
//
// O `200` significa "guardado", e não "prometi processar" — por isso o processamento é aqui.
// Guardar o corpo cru para processar depois seria guardar conteúdo de mensagem em repouso, que
// é dado pessoal sem base (ADR-019). O que **não** mora nesta rota é a reação: bot, IA e envio
// amarram o aceite a terceiros.
func (a *authenticator) receberWebhook(canal *Canal) echo.HandlerFunc {
	return func(c echo.Context) error {
		ctx := c.Request().Context()

		// O corpo **cru** é o que foi assinado: ler antes de qualquer parse, e nunca
		// reserializar — o adaptador tem teste que falha se a assinatura vier do JSON reescrito.
		corpo, err := io.ReadAll(http.MaxBytesReader(c.Response(), c.Request().Body, limiteDaEntrega))
		if err != nil {
			a.logger.WarnContext(ctx, "entrega do canal acima do limite ou ilegível", "error", err)
			return problem(c, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "Entrega acima do limite", "")
		}

		entrega, err := canal.Recebedor.Receber(ctx, c.Request().Header, corpo)
		if errors.Is(err, whatsapp.ErrAssinaturaInvalida) {
			// Falha de assinatura é evento auditado (padrão de integração): é alguém tentando
			// entrar pela porta do canal. Sem ator — quem entrega não é usuário nosso.
			a.auditar(ctx, c, store.AuditEvent{
				Acao: store.ActionWebhookSignatureInvalid,
				Alvo: c.RealIP(),
			})
			return problem(c, http.StatusUnauthorized, "INVALID_SIGNATURE", "Assinatura inválida", "")
		}
		if err != nil {
			a.logger.ErrorContext(ctx, "falha ao validar a entrega do canal", "error", err)
			return problem(c, http.StatusInternalServerError, "INTERNAL", "Não foi possível validar a entrega", "")
		}

		if err := canal.Processador.Processar(ctx, entrega); err != nil {
			// Evento que o produto ainda não trata responde `200` com log, como manda o
			// contrato: recusar evento novo faria o provedor repetir oito vezes o que não muda.
			if errors.Is(err, whatsapp.ErrEventoDesconhecido) {
				a.logger.InfoContext(ctx, "entrega de evento não tratado", "chave", entrega.Chave)
				return c.NoContent(http.StatusOK)
			}
			// Payload malformado é recusa definitiva: `200` com `warn`, porque repetir não
			// conserta e as tentativas do provedor são para o que pode mudar.
			if errors.Is(err, whatsapp.ErrPayloadInvalido) {
				a.logger.WarnContext(ctx, "entrega com payload inválido", "chave", entrega.Chave)
				return c.NoContent(http.StatusOK)
			}
			a.logger.ErrorContext(ctx, "falha ao processar a entrega do canal", "error", err)
			// `5xx` de propósito: o provedor repete (8 tentativas em cerca de 67 minutos), e é
			// isso que impede perder evento. O que já foi gravado é deduplicado pela chave da
			// entrega, então repetir não duplica efeito.
			return problem(c, http.StatusInternalServerError, "INTERNAL", "Não foi possível processar a entrega", "")
		}
		return c.NoContent(http.StatusOK)
	}
}
