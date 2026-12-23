package httpapi

import (
	"encoding/base64"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/rafabene/avantpro-prospecta/apps/api/internal/api"
	"github.com/rafabene/avantpro-prospecta/apps/api/internal/store"
	"github.com/rafabene/avantpro-prospecta/apps/api/internal/whatsapp"
)

type paginaDeMensagens struct {
	Data []api.Mensagem         `json:"data"`
	Meta api.PaginacaoPorCursor `json:"meta"`
}

// listConversationMessages atende GET /api/v1/conversas/{id}/mensagens: a thread do fim para
// trás, em páginas por cursor.
func (a *authenticator) listConversationMessages(c echo.Context) error {
	id, ok := idDaConversa(c)
	if !ok {
		return conversaNaoEncontrada(c)
	}
	tamanho, ok := inteiroDaConsulta(c, "per_page")
	if !ok {
		return problem(c, http.StatusBadRequest, "VALIDATION_FAILED", "O tamanho da página precisa ser um número.")
	}
	filtro := store.MensagemFiltro{Limit: paginar(nil, tamanho).porPagina}
	if bruto := c.QueryParam("antes"); bruto != "" {
		posicao, ok := lerCursor(bruto)
		if !ok {
			return problem(c, http.StatusBadRequest, "VALIDATION_FAILED", "Cursor inválido: use o `meta.anterior` da página lida.")
		}
		filtro.Antes = &posicao
	}

	mensagens, anterior, err := a.conversas.ListarMensagens(c.Request().Context(), id, filtro)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return conversaNaoEncontrada(c)
	case err != nil:
		a.logger.ErrorContext(c.Request().Context(), "falha ao listar mensagens", "error", err)
		return problem(c, http.StatusInternalServerError, "INTERNAL", "Não foi possível carregar as mensagens.")
	}

	resposta := paginaDeMensagens{Data: make([]api.Mensagem, 0, len(mensagens)), Meta: api.PaginacaoPorCursor{PerPage: filtro.Limit}}
	for _, m := range mensagens {
		resposta.Data = append(resposta.Data, recursoDaMensagem(m))
	}
	if anterior != nil {
		cursor := escreverCursor(*anterior)
		resposta.Meta.Anterior = &cursor
	}
	return c.JSON(http.StatusOK, resposta)
}

// O cursor é opaco para a tela: a posição codificada, que o servidor lê de volta. Não é segredo —
// quem o lê só acha um instante e um id de mensagem que ele já viu.
func escreverCursor(p store.PosicaoNaThread) string {
	return base64.RawURLEncoding.EncodeToString([]byte(p.OcorridaEm.UTC().Format(time.RFC3339Nano) + "|" + p.ID))
}

func lerCursor(bruto string) (store.PosicaoNaThread, bool) {
	decodificado, err := base64.RawURLEncoding.DecodeString(bruto)
	if err != nil {
		return store.PosicaoNaThread{}, false
	}
	instante, id, ok := strings.Cut(string(decodificado), "|")
	if !ok {
		return store.PosicaoNaThread{}, false
	}
	ocorrida, err := time.Parse(time.RFC3339Nano, instante)
	if err != nil {
		return store.PosicaoNaThread{}, false
	}
	if _, err := uuid.Parse(id); err != nil {
		return store.PosicaoNaThread{}, false
	}
	return store.PosicaoNaThread{OcorridaEm: ocorrida, ID: id}, true
}

// O banco guarda o vocabulário do provedor; o contrato fala o nosso. Tipo novo do canal não
// quebra a thread: vira `outro`.
var tiposDaMensagem = map[string]api.MensagemTipo{
	"text":        api.MensagemTipoTexto,
	"image":       api.MensagemTipoImagem,
	"video":       api.MensagemTipoVideo,
	"audio":       api.MensagemTipoAudio,
	"voice":       api.MensagemTipoAudio,
	"document":    api.MensagemTipoDocumento,
	"sticker":     api.MensagemTipoFigurinha,
	"location":    api.MensagemTipoLocalizacao,
	"contacts":    api.MensagemTipoContato,
	"interactive": api.MensagemTipoEscolha,
	"button":      api.MensagemTipoEscolha,
	"unsupported": api.MensagemTipoNaoSuportado,
	"template":    api.MensagemTipoTemplate,
}

var tiposDaMidia = map[string]api.MidiaDaMensagemTipo{
	"image":    api.MidiaDaMensagemTipoImagem,
	"video":    api.MidiaDaMensagemTipoVideo,
	"document": api.MidiaDaMensagemTipoDocumento,
	"audio":    api.MidiaDaMensagemTipoAudio,
	"voice":    api.MidiaDaMensagemTipoVoz,
	"sticker":  api.MidiaDaMensagemTipoFigurinha,
}

var statusDaMensagem = map[string]api.StatusDaMensagem{
	"sent":      api.Enviada,
	"delivered": api.Entregue,
	"read":      api.Lida,
	"failed":    api.Falhou,
	"canceled":  api.Cancelada,
}

func recursoDaMensagem(m store.Mensagem) api.Mensagem {
	tipo, ok := tiposDaMensagem[m.Tipo]
	if !ok {
		tipo = api.MensagemTipoOutro
	}
	recurso := api.Mensagem{
		Id:         openapi_types.UUID(uuid.MustParse(m.ID)),
		Direcao:    api.MensagemDirecao(m.Direcao),
		Tipo:       tipo,
		Corpo:      m.Corpo,
		OcorridaEm: m.OcorridaEm,
		EditadaEm:  m.EditadaEm,
		ApagadaEm:  m.ApagadaEm,
	}
	if m.Origem != nil {
		origem := api.OrigemDaMensagem(*m.Origem)
		recurso.Origem = &origem
	}
	if m.Status != nil {
		if status, ok := statusDaMensagem[*m.Status]; ok {
			recurso.Status = &status
		}
	} else if m.Direcao == "saida" && m.Origem != nil && *m.Origem == whatsapp.OrigemAPI {
		// O envio nosso aceito pelo canal, antes da primeira entrega.
		pendente := api.Pendente
		recurso.Status = &pendente
	}
	if m.AutorID != nil && m.AutorEmail != nil {
		recurso.Autor = &api.UsuarioDaMensagem{
			Id: openapi_types.UUID(uuid.MustParse(*m.AutorID)), Email: openapi_types.Email(*m.AutorEmail),
		}
	}
	if m.RespondeA != nil {
		citada := openapi_types.UUID(uuid.MustParse(*m.RespondeA))
		recurso.RespondeA = &citada
	}
	if m.MidiaTipo != nil {
		tipoDaMidia, ok := tiposDaMidia[*m.MidiaTipo]
		if !ok {
			tipoDaMidia = api.MidiaDaMensagemTipoOutro
		}
		recurso.Midia = &api.MidiaDaMensagem{Tipo: tipoDaMidia, Nome: m.MidiaNome, Legenda: m.MidiaLegenda}
	}
	if m.TemplateNome != nil && m.TemplateCategoria != nil {
		recurso.Template = &api.TemplateDaMensagem{Nome: *m.TemplateNome, Categoria: categoriaDoTemplate(*m.TemplateCategoria)}
	}
	if m.ReacaoEmoji != nil && m.ReacaoEm != nil {
		recurso.Reacao = &api.ReacaoDaMensagem{Emoji: *m.ReacaoEmoji, Em: *m.ReacaoEm}
	}
	// A exclusão já tira o conteúdo no banco; aqui é a segunda trava, para o texto apagado nunca
	// sair — nem de uma linha gravada antes da regra.
	if m.ApagadaEm != nil {
		recurso.Corpo, recurso.Midia = nil, nil
	}
	return recurso
}
