package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/labstack/echo/v4"

	"github.com/rafabene/avantpro-prospecta/apps/api/internal/api"
	"github.com/rafabene/avantpro-prospecta/apps/api/internal/store"
)

// Playbook é o que a API precisa do roteiro da escola (ADR-024): ler (a leitura **única**, sem id)
// e substituir (o `PUT` do conjunto, numa transação com a auditoria). O contrato é o mesmo da
// política de atendimento — ler e substituir —, porque a operação é a mesma: editar no lugar.
type Playbook interface {
	LerPlaybook(ctx context.Context) (store.Playbook, error)
	SubstituirPlaybook(ctx context.Context, pb store.Playbook, autor store.AuditEvent) error
}

// As categorias cujo envio **exige** template aprovado no provedor (ADR-024, regra 7): `service` sai
// dentro da janela de 24h, e só `utility` e `marketing` saem por template. São a régua do
// `exige_template` que a leitura devolve por texto.
const (
	categoriaUtility   = "utility"
	categoriaMarketing = "marketing"
)

// getPlaybook atende GET /api/v1/playbook. Só admin (checado no middleware). Enquanto a escola não
// editou nada, a resposta é `404`: a migração não semeia, "não existe" é a verdade, e o front trata
// o `404` como "configurar o playbook", não como falha. Devolver um recurso vazio fingiria um
// playbook que não existe — e o vazio ainda falharia a validação no primeiro salvar.
func (a *authenticator) getPlaybook(c echo.Context) error {
	ctx := c.Request().Context()
	pb, err := a.playbook.LerPlaybook(ctx)
	if errors.Is(err, store.ErrNotFound) {
		return problem(c, http.StatusNotFound, "NOT_FOUND", "O playbook ainda não foi configurado.")
	}
	if err != nil {
		a.logger.ErrorContext(ctx, "falha ao ler o playbook", "error", err)
		return problem(c, http.StatusInternalServerError, "INTERNAL", "Não foi possível ler o playbook.")
	}
	return c.JSON(http.StatusOK, recursoDoPlaybook(pb, a.templatesAprovados(ctx)))
}

// substituirPlaybook atende PUT /api/v1/playbook. Só admin. É a substituição **completa** do
// roteiro — o que não veio deixa de existir —, como o `PUT` da política: a tela edita o playbook
// todo, a validação é de uma vez, e o banco não fica meio-editado. As invariantes são do store
// (`ValidarPlaybook`, chamado **antes** de qualquer escrita): a violação vira `422` com o campo e o
// texto, e nada é gravado nem auditado. Sucesso grava e entra na trilha (`playbook_changed`, ADR-024
// regra 3), na transação do store, com o ator e o request_id da requisição.
func (a *authenticator) substituirPlaybook(c echo.Context) error {
	var body api.Playbook
	if err := c.Bind(&body); err != nil {
		return problem(c, http.StatusBadRequest, "VALIDATION_FAILED", "Não foi possível ler o playbook enviado.")
	}

	autor := store.AuditEvent{AtorID: atorDaSessao(c), RequestID: c.Response().Header().Get(echo.HeaderXRequestID)}
	if err := a.playbook.SubstituirPlaybook(c.Request().Context(), playbookDoRecurso(body), autor); err != nil {
		var invalido *store.PlaybookInvalido
		if errors.As(err, &invalido) {
			return problemaDoPlaybook(c, invalido.Violacoes)
		}
		a.logger.ErrorContext(c.Request().Context(), "falha ao salvar o playbook", "error", err)
		return problem(c, http.StatusInternalServerError, "INTERNAL", "Não foi possível salvar o playbook.")
	}

	// Devolve o playbook **gravado**, relido: é a forma do recurso, e é o que a tela mostra.
	ctx := c.Request().Context()
	pb, err := a.playbook.LerPlaybook(ctx)
	if err != nil {
		a.logger.ErrorContext(ctx, "falha ao reler o playbook", "error", err)
		return problem(c, http.StatusInternalServerError, "INTERNAL", "O playbook foi salvo, mas não foi possível lê-lo de volta.")
	}
	return c.JSON(http.StatusOK, recursoDoPlaybook(pb, a.templatesAprovados(ctx)))
}

// playbookDoRecurso traduz o corpo do contrato para o que o store grava. O `id` da linha **não** vem
// do corpo — a gravação o gera —, e a alternativa carrega só o `escolha_id`, que é a chave do fluxo.
// A pergunta aberta não tem fonte: o nulo do contrato vira vazio, que é o que o banco guarda (a
// coluna é nula). A validação de tudo isso é do store.
func playbookDoRecurso(body api.Playbook) store.Playbook {
	perguntas := make([]store.Pergunta, 0, len(body.Perguntas))
	for _, q := range body.Perguntas {
		alternativas := make([]store.OpcaoPergunta, 0, len(q.Alternativas))
		for _, o := range q.Alternativas {
			alternativas = append(alternativas, store.OpcaoPergunta{
				EscolhaID: o.EscolhaId, Ordem: o.Ordem, Rotulo: o.Rotulo,
			})
		}
		fonte := ""
		if q.FonteAlternativas != nil {
			fonte = string(*q.FonteAlternativas)
		}
		perguntas = append(perguntas, store.Pergunta{
			Ordem: q.Ordem, Nome: q.Nome, Texto: q.Texto,
			TipoResposta: string(q.TipoResposta), FonteAlternativas: fonte,
			Alternativas: alternativas,
		})
	}

	mensagens := make([]store.MensagemPlaybook, 0, len(body.Mensagens))
	for _, m := range body.Mensagens {
		mensagem := store.MensagemPlaybook{
			Nome: m.Nome, Texto: m.Texto, Categoria: string(m.Categoria),
			EsperaMinutos: m.EsperaMinutos,
		}
		// O papel da mensagem no roteiro (#257) é opcional no corpo: quem o manda vale, e quem o omite
		// manda vazio — é o store que **preserva** o que está gravado, casando pelo `nome`.
		if m.Dono != nil {
			mensagem.Dono = string(*m.Dono)
		}
		if m.Assunto != nil {
			mensagem.Assunto = *m.Assunto
		}
		if m.Gatilho != nil {
			mensagem.Gatilho = string(*m.Gatilho)
		}
		mensagens = append(mensagens, mensagem)
	}

	textos := make([]store.TextoDaEscola, 0, len(body.TextosDaEscola))
	for _, t := range body.TextosDaEscola {
		textos = append(textos, store.TextoDaEscola{Marcador: string(t.Marcador), Valor: t.Valor})
	}

	return store.Playbook{
		AvaliacaoIdadeMin: body.AvaliacaoIdadeMin,
		AvaliacaoIdadeMax: body.AvaliacaoIdadeMax,
		RetornoMeses:      body.RetornoMeses,
		Latitude:          body.Latitude,
		Longitude:         body.Longitude,
		LinkMapa:          body.LinkMapa,
		Perguntas:         perguntas,
		Mensagens:         mensagens,
		PalavrasChave:     body.PalavrasChave,
		NumerosTeste:      body.NumerosTeste,
		TextosDaEscola:    textos,
	}
}

// recursoDoPlaybook traduz o playbook do store para o contrato e **casa** cada texto com o template
// do canal (`aprovados`): o texto de `utility` ou `marketing` exige template aprovado, e a leitura
// diz se ele está lá. O casamento é pelo **nome** do texto — a chave do playbook (`retomar_visita`)
// é o nome do template no catálogo (a leitura em `templatesAprovados` detalha a decisão). O `id` da
// linha não sai daqui: ele é regerado a cada gravação, e quem continua o fluxo é o `escolha_id`.
func recursoDoPlaybook(pb store.Playbook, aprovados map[string]bool) api.Playbook {
	perguntas := make([]api.Pergunta, 0, len(pb.Perguntas))
	for _, q := range pb.Perguntas {
		alternativas := make([]api.OpcaoPergunta, 0, len(q.Alternativas))
		for _, o := range q.Alternativas {
			alternativas = append(alternativas, api.OpcaoPergunta{
				EscolhaId: o.EscolhaID, Ordem: o.Ordem, Rotulo: o.Rotulo,
			})
		}
		var fonte *api.PerguntaFonteAlternativas
		if q.FonteAlternativas != "" {
			f := api.PerguntaFonteAlternativas(q.FonteAlternativas)
			fonte = &f
		}
		perguntas = append(perguntas, api.Pergunta{
			Ordem: q.Ordem, Nome: q.Nome, Texto: q.Texto,
			TipoResposta:      api.PerguntaTipoResposta(q.TipoResposta),
			FonteAlternativas: fonte,
			Alternativas:      alternativas,
		})
	}

	mensagens := make([]api.MensagemDoPlaybook, 0, len(pb.Mensagens))
	for _, m := range pb.Mensagens {
		exige := m.Categoria == categoriaUtility || m.Categoria == categoriaMarketing
		// O derivado só olha o catálogo quando a categoria exige template: em `service` não há o que
		// aprovar, e `false` diria o contrário do que a tela deve mostrar (`exige_template` decide).
		aprovado := exige && aprovados[m.Nome]
		mensagem := api.MensagemDoPlaybook{
			Nome: m.Nome, Texto: m.Texto, Categoria: api.CategoriaDoEnvio(m.Categoria),
			ExigeTemplate: &exige, TemplateAprovado: &aprovado,
			EsperaMinutos: m.EsperaMinutos,
		}
		// O papel da mensagem no roteiro (#257) sai na leitura, e é o que o motor, a cadência e a
		// biblioteca consomem. O valor vazio não sai: `dono` e `gatilho` são enums do contrato, e a
		// mensagem sem lugar no fluxo (a que a escola cria) sai com `gatilho` nulo.
		if m.Dono != "" {
			dono := api.MensagemDoPlaybookDono(m.Dono)
			mensagem.Dono = &dono
		}
		if m.Assunto != "" {
			assunto := m.Assunto
			mensagem.Assunto = &assunto
		}
		if m.Gatilho != "" {
			gatilho := api.MensagemDoPlaybookGatilho(m.Gatilho)
			mensagem.Gatilho = &gatilho
		}
		mensagens = append(mensagens, mensagem)
	}

	textos := make([]api.TextoDaEscola, 0, len(pb.TextosDaEscola))
	for _, t := range pb.TextosDaEscola {
		textos = append(textos, api.TextoDaEscola{
			Marcador: api.TextoDaEscolaMarcador(t.Marcador), Valor: t.Valor,
		})
	}

	return api.Playbook{
		AvaliacaoIdadeMin: pb.AvaliacaoIdadeMin,
		AvaliacaoIdadeMax: pb.AvaliacaoIdadeMax,
		RetornoMeses:      pb.RetornoMeses,
		Latitude:          pb.Latitude,
		Longitude:         pb.Longitude,
		LinkMapa:          pb.LinkMapa,
		Perguntas:         perguntas,
		Mensagens:         mensagens,
		PalavrasChave:     listaOuVazia(pb.PalavrasChave),
		NumerosTeste:      listaOuVazia(pb.NumerosTeste),
		TextosDaEscola:    textos,
	}
}

// listaOuVazia garante lista — e não nulo — na resposta: o contrato exige array, e `null` não é
// array vazio. O playbook sem palavra-chave é edição válida, e a tela espera `[]`.
func listaOuVazia(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// problemaDoPlaybook traduz as violações para o `422` do contrato. O `code` de topo é
// `PLAYBOOK_INVALIDO` — a falha é do roteiro inteiro, e a tela resolve o formulário como um todo —,
// e cada violação vira um `errors[]` com o **campo do contrato** e o texto para a tela. O campo
// compõe o caminho: a configuração não é lista (sem índice), e a alternativa já traz o caminho
// aninhado no próprio campo (`alternativas[1].escolha_id`).
func problemaDoPlaybook(c echo.Context, violacoes []store.ViolacaoDoPlaybook) error {
	campos := make([]erroDeCampo, 0, len(violacoes))
	for _, v := range violacoes {
		campo := v.Campo
		if v.Indice >= 0 {
			campo = fmt.Sprintf("%s[%d].%s", v.Parte, v.Indice, v.Campo)
		}
		campos = append(campos, erroDeCampo{Campo: campo, Codigo: v.Codigo, Mensagem: v.Mensagem})
	}
	return problemFieldsCom(c, http.StatusUnprocessableEntity, "PLAYBOOK_INVALIDO", campos)
}

// templatesAprovados lê o catálogo do canal e devolve o conjunto dos nomes de template aprovados
// para envio. O status **enriquece** a leitura do playbook, e não a derruba (padrão de erro:
// dependência que só acrescenta não interrompe o fluxo): sem canal ligado, ou com o canal fora, a
// leitura sai com os textos como não aprovados e um aviso no log. Derrubar o playbook porque o
// provedor não responde faria a edição da escola depender de terceiro.
//
// A régua é `Template.Enviavel` — aprovado **e** da origem certa —, e não o `enviavel` da rota de
// templates: ali o opt-in de marketing zera a flag, mas o opt-in é do **contato**, não do template,
// e não tem lugar na pergunta "o template está aprovado?".
func (a *authenticator) templatesAprovados(ctx context.Context) map[string]bool {
	if a.templates == nil {
		return nil
	}
	catalogo, err := a.templates.Templates(ctx)
	if err != nil {
		a.logger.WarnContext(ctx, "o canal não entregou o catálogo para a leitura do playbook", "error", err)
		return nil
	}
	aprovados := make(map[string]bool, len(catalogo))
	for _, t := range catalogo {
		if t.Enviavel {
			aprovados[t.Nome] = true
		}
	}
	return aprovados
}
