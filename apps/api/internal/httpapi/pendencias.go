package httpapi

import (
	"net/http"
	"time"

	"github.com/labstack/echo/v4"

	"github.com/rafabene/avantpro-prospecta/apps/api/internal/api"
	"github.com/rafabene/avantpro-prospecta/apps/api/internal/store"
)

// oQueFazerDaPendencia diz, por tipo, a ação que resolve e o texto que a tela mostra (F0.7). O
// store devolve a condição; é a camada de HTTP que fala o vocabulário da tela. Tipo novo
// acrescenta uma linha; a rota não muda.
var oQueFazerDaPendencia = map[string]struct {
	acao  string
	texto string
}{
	store.TipoSLAEstourando: {acao: "assumir", texto: "Assumir a conversa"},
}

// listPendencias atende GET /api/v1/pendencias: o que o sistema espera de alguém, derivado e da
// maior espera útil primeiro (F0.7).
func (a *authenticator) listPendencias(c echo.Context) error {
	tamanho, ok := tamanhoDaPagina(c)
	if !ok {
		return problem(c, http.StatusBadRequest, "VALIDATION_FAILED", "O tamanho da página precisa ser um número.")
	}

	filtro := store.PendenciaFiltro{Limit: tamanho, Agora: time.Now()}
	// O cursor é o `meta.proximo` da página lida: o par (aguardando_desde, id) do último item. A
	// chave é a própria ordem, e é o que faz conversa nova no meio não pular nem repetir.
	if bruto := c.QueryParam("apos"); bruto != "" {
		quando, id, ok := decodificarCursor(bruto)
		if !ok {
			return problem(c, http.StatusBadRequest, "VALIDATION_FAILED", "Cursor inválido: use o `meta.proximo` da página lida.")
		}
		filtro.Apos = &store.PosicaoNaFila{AguardandoDesde: quando, ID: id}
	}

	pendencias, total, proximo, err := a.conversas.ListarPendencias(c.Request().Context(), filtro, a.fuso)
	if err != nil {
		a.logger.ErrorContext(c.Request().Context(), "falha ao listar pendências", "error", err)
		return problem(c, http.StatusInternalServerError, "INTERNAL", "Não foi possível listar as pendências.")
	}

	data := make([]api.Pendencia, 0, len(pendencias))
	for _, p := range pendencias {
		data = append(data, recursoDaPendencia(p))
	}
	resposta := paginaDaLista[api.Pendencia]{
		Data: data,
		Meta: api.PaginacaoPorChave{PerPage: tamanho, Total: total},
	}
	if proximo != nil {
		cursor := codificarCursor(proximo.AguardandoDesde, proximo.ID)
		resposta.Meta.Proximo = &cursor
	}
	return c.JSON(http.StatusOK, resposta)
}

// recursoDaPendencia traduz o item derivado para o contrato. O identificador é derivado
// (`<tipo>:<conversa>`), e a ação e o texto vêm do mapa por tipo.
func recursoDaPendencia(p store.Pendencia) api.Pendencia {
	instrucao := oQueFazerDaPendencia[p.Tipo]
	return api.Pendencia{
		Id:                 p.Tipo + ":" + p.Conversa.ID,
		Tipo:               p.Tipo,
		Acao:               instrucao.acao,
		OQueFazer:          instrucao.texto,
		EsperaUtilSegundos: int(p.EsperaUtil / time.Second),
		Conversa:           recursoDaConversa(p.Conversa),
	}
}
