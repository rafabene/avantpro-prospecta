package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"github.com/rafabene/avantpro-prospecta/apps/api/internal/api"
	"github.com/rafabene/avantpro-prospecta/apps/api/internal/store"
	"github.com/rafabene/avantpro-prospecta/apps/api/internal/whatsapp"
)

// playbookDeTeste é um roteiro válido: uma pergunta aberta, uma fechada de lista fixa com duas
// alternativas, e um texto de cada categoria — o `service`, o `utility` e o `marketing` —, que é o
// que a leitura de template precisa para distinguir.
func playbookDeTeste() store.Playbook {
	return store.Playbook{
		AvaliacaoIdadeMin: 3,
		AvaliacaoIdadeMax: 5,
		RetornoMeses:      6,
		LinkMapa:          "https://mapa.exemplo/escola",
		Perguntas: []store.Pergunta{
			{
				Ordem: 1, Nome: "q_nome", Texto: "Como você se chama?",
				TipoResposta: "aberta",
			},
			{
				Ordem: 2, Nome: "q_horario", Texto: "Qual horário você prefere?",
				TipoResposta: "fechada", FonteAlternativas: "lista_fixa",
				Alternativas: []store.OpcaoPergunta{
					{EscolhaID: "manha", Ordem: 1, Rotulo: "Manhã"},
					{EscolhaID: "tarde", Ordem: 2, Rotulo: "Tarde"},
				},
			},
		},
		Mensagens: []store.MensagemPlaybook{
			// O papel da mensagem no roteiro (#257): quem envia, o título e o que a origina. O
			// `retomar_visita` é de **uso humano**, e é o `dono` que diz isso ao motor de envio.
			{Nome: "boas_vindas", Texto: "Oi, [NOME]!", Categoria: "service",
				Dono: "bot", Assunto: "Boas-vindas", Gatilho: "entrada", EsperaMinutos: ptr(0)},
			{Nome: "retomar_visita", Texto: "Oi [NOME], a visita continua de pé?", Categoria: "utility",
				Dono: "equipe", Assunto: "Retomada da visita", Gatilho: "fora_do_roteiro"},
			{Nome: "matricula_aberta", Texto: "As matrículas abriram!", Categoria: "marketing",
				Dono: "bot", Assunto: "Matrículas abertas", Gatilho: "fechamento_sem_matricula",
				EsperaMinutos: ptr(5760)},
		},
		PalavrasChave: []string{"ballet", "jazz"},
		NumerosTeste:  []string{"+5511988887777"},
		// Um marcador preenchido e um vazio, como o seed deixa a tabela: os dois são estado válido, e o
		// vazio é o que mantém a mensagem parada (ADR-024, regra 8).
		TextosDaEscola: []store.TextoDaEscola{
			{Marcador: "ENDEREÇO", Valor: "Rua Exemplo, 100"},
			{Marcador: "DURAÇÃO", Valor: ""},
		},
	}
}

// catalogoDoPlaybook casa dois dos três textos pelo **nome**: o `retomar_visita` (utility) aprovado,
// o `matricula_aberta` (marketing) ainda pendente, e o `boas_vindas` (service) aprovado mas sem
// exigência — quem decide é a categoria.
func catalogoDoPlaybook() *catalogoDeTeste {
	return &catalogoDeTeste{templates: []whatsapp.Template{
		{ID: "t1", Nome: "retomar_visita", Categoria: "UTILITY", StatusMeta: "APPROVED", Enviavel: true},
		{ID: "t2", Nome: "matricula_aberta", Categoria: "MARKETING", StatusMeta: "PENDING", Enviavel: false},
		{ID: "t3", Nome: "boas_vindas", Categoria: "UTILITY", StatusMeta: "APPROVED", Enviavel: true},
	}}
}

// corpoDoPlaybook serializa o recurso para o `PUT`: o teste edita o objeto e o manda como o front
// faria, exercitando o mesmo contrato da leitura.
func corpoDoPlaybook(t *testing.T, pb api.Playbook) string {
	t.Helper()
	corpo, err := json.Marshal(pb)
	if err != nil {
		t.Fatalf("serializar o playbook: %v", err)
	}
	return string(corpo)
}

func TestGetPlaybookComoAdmin(t *testing.T) {
	bank := bankWithRole(t, "admin")
	bank.playbook = playbookDeTeste()
	h := routerDeTemplate(t, bank, janelaAberta(), &envioDeTeste{}, catalogoDoPlaybook())
	login := loginAs(t, h, "dona@escola.test", testPassword)

	rec := login.enviar(h, http.MethodGet, "/api/v1/playbook", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("esperava 200, veio %d (%s)", rec.Code, rec.Body.String())
	}

	var pb api.Playbook
	if err := json.Unmarshal(rec.Body.Bytes(), &pb); err != nil {
		t.Fatalf("resposta deveria ser Playbook: %v (%s)", err, rec.Body.String())
	}
	if pb.AvaliacaoIdadeMin != 3 || pb.AvaliacaoIdadeMax != 5 || pb.RetornoMeses != 6 {
		t.Errorf("configuração inesperada: %+v", pb)
	}
	if len(pb.Perguntas) != 2 || pb.Perguntas[1].TipoResposta != api.Fechada ||
		pb.Perguntas[1].FonteAlternativas == nil || *pb.Perguntas[1].FonteAlternativas != api.ListaFixa {
		t.Errorf("perguntas inesperadas: %+v", pb.Perguntas)
	}
	if pb.Perguntas[0].FonteAlternativas != nil {
		t.Errorf("pergunta aberta não tem fonte: %+v", pb.Perguntas[0])
	}
	if len(pb.Perguntas[1].Alternativas) != 2 || pb.Perguntas[1].Alternativas[0].EscolhaId != "manha" {
		t.Errorf("alternativas inesperadas: %+v", pb.Perguntas[1].Alternativas)
	}
	if len(pb.PalavrasChave) != 2 || len(pb.NumerosTeste) != 1 {
		t.Errorf("palavras e números inesperados: %+v %+v", pb.PalavrasChave, pb.NumerosTeste)
	}

	// Os textos da escola saem no recurso com o **marcador** e o valor, inclusive o vazio.
	porMarcador := map[api.TextoDaEscolaMarcador]string{}
	for _, t2 := range pb.TextosDaEscola {
		porMarcador[t2.Marcador] = t2.Valor
	}
	if valor := porMarcador[api.TextoDaEscolaMarcadorEndereco]; valor != "Rua Exemplo, 100" {
		t.Errorf("o endereço da escola deveria sair no recurso: veio %q", valor)
	}
	if len(pb.TextosDaEscola) != 2 {
		t.Errorf("os textos da escola deveriam sair os dois: %+v", pb.TextosDaEscola)
	}

	// O casamento com o template é pelo nome do texto; a categoria decide se há o que aprovar.
	porNome := map[string]api.MensagemDoPlaybook{}
	for _, m := range pb.Mensagens {
		porNome[m.Nome] = m
	}
	// O papel da mensagem no roteiro (#257) sai na leitura: é o que o motor de envio (o `dono`), a
	// cadência (o `gatilho` e a espera) e a biblioteca de uso humano (o `assunto`) consomem.
	if dono := porNome["retomar_visita"].Dono; dono == nil || *dono != api.DonoEquipe {
		t.Errorf("o retomar_visita é de uso humano: veio dono %v", dono)
	}
	if assunto := porNome["boas_vindas"].Assunto; assunto == nil || *assunto != "Boas-vindas" {
		t.Errorf("o assunto de boas_vindas: veio %v", assunto)
	}
	if gatilho := porNome["boas_vindas"].Gatilho; gatilho == nil || *gatilho != api.GatilhoEntrada {
		t.Errorf("o gatilho de boas_vindas: veio %v", gatilho)
	}
	if espera := porNome["matricula_aberta"].EsperaMinutos; espera == nil || *espera != 5760 {
		t.Errorf("a espera da matricula_aberta: veio %v", espera)
	}
	servico := porNome["boas_vindas"]
	if servico.ExigeTemplate == nil || *servico.ExigeTemplate {
		t.Errorf("service não exige template: %+v", servico)
	}
	utilidade := porNome["retomar_visita"]
	if utilidade.ExigeTemplate == nil || !*utilidade.ExigeTemplate ||
		utilidade.TemplateAprovado == nil || !*utilidade.TemplateAprovado {
		t.Errorf("utility aprovado: %+v", utilidade)
	}
	marketing := porNome["matricula_aberta"]
	if marketing.ExigeTemplate == nil || !*marketing.ExigeTemplate ||
		marketing.TemplateAprovado == nil || *marketing.TemplateAprovado {
		t.Errorf("marketing pendente: %+v", marketing)
	}
}

// Sem playbook ainda, a leitura é `404`: a escola não editou nada, e o front trata como "configurar".
func TestGetPlaybookAindaNaoExiste(t *testing.T) {
	bank := bankWithRole(t, "admin")
	bank.playbookErr = store.ErrNotFound
	h := routerDeTemplate(t, bank, janelaAberta(), &envioDeTeste{}, catalogoDoPlaybook())
	login := loginAs(t, h, "dona@escola.test", testPassword)

	rec := login.enviar(h, http.MethodGet, "/api/v1/playbook", "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("esperava 404, veio %d (%s)", rec.Code, rec.Body.String())
	}
	assertProblemCode(t, rec, "NOT_FOUND")
}

// O canal fora **não** derruba a leitura: o status de template enriquece a resposta, e os textos
// saem como não aprovados, com o aviso no log.
func TestGetPlaybookComOCanalFora(t *testing.T) {
	bank := bankWithRole(t, "admin")
	bank.playbook = playbookDeTeste()
	h := routerDeTemplate(t, bank, janelaAberta(), &envioDeTeste{}, &catalogoDeTeste{err: errors.New("timeout")})
	login := loginAs(t, h, "dona@escola.test", testPassword)

	rec := login.enviar(h, http.MethodGet, "/api/v1/playbook", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("esperava 200, veio %d (%s)", rec.Code, rec.Body.String())
	}
	var pb api.Playbook
	if err := json.Unmarshal(rec.Body.Bytes(), &pb); err != nil {
		t.Fatalf("resposta deveria ser Playbook: %v", err)
	}
	for _, m := range pb.Mensagens {
		if m.TemplateAprovado == nil || *m.TemplateAprovado {
			t.Errorf("com o canal fora, o template sai como não aprovado: %+v", m)
		}
		if m.ExigeTemplate == nil {
			t.Errorf("o `exige_template` continua derivado da categoria: %+v", m)
		}
	}
}

// Sem canal ligado, a leitura também sai: `service` continua não exigindo, e `utility`/`marketing`
// saem como não aprovados.
func TestGetPlaybookSemCanalLigado(t *testing.T) {
	bank := bankWithRole(t, "admin")
	bank.playbook = playbookDeTeste()
	h := routerForTest(t, nil, sessionConfig(), bank)
	login := loginAs(t, h, "dona@escola.test", testPassword)

	rec := login.enviar(h, http.MethodGet, "/api/v1/playbook", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("esperava 200, veio %d (%s)", rec.Code, rec.Body.String())
	}
	var pb api.Playbook
	if err := json.Unmarshal(rec.Body.Bytes(), &pb); err != nil {
		t.Fatalf("resposta deveria ser Playbook: %v", err)
	}
	porNome := map[string]api.MensagemDoPlaybook{}
	for _, m := range pb.Mensagens {
		porNome[m.Nome] = m
	}
	if m := porNome["retomar_visita"]; m.TemplateAprovado == nil || *m.TemplateAprovado {
		t.Errorf("sem canal, o utility não sai aprovado: %+v", m)
	}
	if m := porNome["boas_vindas"]; m.ExigeTemplate == nil || *m.ExigeTemplate {
		t.Errorf("o service não exige template: %+v", m)
	}
}

// A escrita leva o **ator** da sessão à trilha: o handler não inventa o autor, ele o lê do contexto.
func TestSubstituirPlaybookComoAdmin(t *testing.T) {
	bank := bankWithRole(t, "admin")
	bank.playbook = playbookDeTeste()
	h := routerDeTemplate(t, bank, janelaAberta(), &envioDeTeste{}, catalogoDoPlaybook())
	login := loginAs(t, h, "dona@escola.test", testPassword)

	novo := recursoDoPlaybook(playbookDeTeste(), nil)
	novo.AvaliacaoIdadeMax = 6
	novo.PalavrasChave = []string{"ballet", "jazz", "sapateado"}

	rec := login.enviar(h, http.MethodPut, "/api/v1/playbook", corpoDoPlaybook(t, novo))
	if rec.Code != http.StatusOK {
		t.Fatalf("esperava 200, veio %d (%s)", rec.Code, rec.Body.String())
	}
	var pb api.Playbook
	if err := json.Unmarshal(rec.Body.Bytes(), &pb); err != nil {
		t.Fatalf("resposta deveria ser Playbook: %v", err)
	}
	if pb.AvaliacaoIdadeMax != 6 || len(pb.PalavrasChave) != 3 {
		t.Errorf("a resposta deveria refletir o gravado: %+v", pb)
	}
	if bank.autorDoPlaybook.AtorID != bank.user.ID {
		t.Errorf("o ator da trilha deveria ser o da sessão (%s), veio %q", bank.user.ID, bank.autorDoPlaybook.AtorID)
	}
}

// A invariante ferida volta como `422` com o **campo do contrato** e o texto, e a recusa não toca o
// store: nada gravado, nada auditado.
func TestSubstituirPlaybookRecusaComTexto(t *testing.T) {
	casos := []struct {
		nome     string
		perturba func(pb *api.Playbook)
		campo    string
	}{
		{
			nome: "palavra-chave ambígua",
			perturba: func(pb *api.Playbook) {
				pb.PalavrasChave = []string{"ação", "acao"}
			},
			campo: "palavras_chave[1].palavra",
		},
		{
			nome: "categoria ausente",
			perturba: func(pb *api.Playbook) {
				pb.Mensagens[0].Categoria = ""
			},
			campo: "mensagens[0].categoria",
		},
		{
			nome: "fonte incoerente na aberta",
			perturba: func(pb *api.Playbook) {
				fonte := api.ListaFixa
				pb.Perguntas[0].FonteAlternativas = &fonte
			},
			campo: "perguntas[0].fonte_alternativas",
		},
		{
			// `TURMA` é marcador conhecido do roteiro, mas **não** é um que a escola escreve: o texto da
			// escola é só o que a escola dita sobre si.
			nome: "marcador do texto da escola fora do conjunto",
			perturba: func(pb *api.Playbook) {
				pb.TextosDaEscola[0].Marcador = api.TextoDaEscolaMarcador("TURMA")
			},
			campo: "textos_da_escola[0].marcador",
		},
		{
			// O papel da mensagem no roteiro (#257): os dois conjuntos são fechados e a espera não pode
			// ser negativa, e a recusa chega no campo, como a categoria e o marcador. O **vazio** não é
			// violação — é o corpo do `PUT`, que preserva o que está gravado.
			nome: "dono fora do conjunto",
			perturba: func(pb *api.Playbook) {
				dono := api.MensagemDoPlaybookDono("diretor")
				pb.Mensagens[0].Dono = &dono
			},
			campo: "mensagens[0].dono",
		},
		{
			nome: "gatilho fora do conjunto",
			perturba: func(pb *api.Playbook) {
				gatilho := api.MensagemDoPlaybookGatilho("quando_der")
				pb.Mensagens[0].Gatilho = &gatilho
			},
			campo: "mensagens[0].gatilho",
		},
		{
			nome:     "espera negativa até o envio",
			perturba: func(pb *api.Playbook) { pb.Mensagens[0].EsperaMinutos = ptr(-1) },
			campo:    "mensagens[0].espera_minutos",
		},
	}

	for _, caso := range casos {
		t.Run(caso.nome, func(t *testing.T) {
			bank := bankWithRole(t, "admin")
			bank.playbook = playbookDeTeste()
			h := routerDeTemplate(t, bank, janelaAberta(), &envioDeTeste{}, catalogoDoPlaybook())
			login := loginAs(t, h, "dona@escola.test", testPassword)

			corpo := recursoDoPlaybook(playbookDeTeste(), nil)
			caso.perturba(&corpo)

			rec := login.enviar(h, http.MethodPut, "/api/v1/playbook", corpoDoPlaybook(t, corpo))
			if rec.Code != http.StatusUnprocessableEntity {
				t.Fatalf("esperava 422, veio %d (%s)", rec.Code, rec.Body.String())
			}
			assertProblemCode(t, rec, "PLAYBOOK_INVALIDO")

			var problema struct {
				Errors []struct {
					Field   string `json:"field"`
					Code    string `json:"code"`
					Message string `json:"message"`
				} `json:"errors"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &problema); err != nil || len(problema.Errors) == 0 {
				t.Fatalf("esperava erros de campo: %s", rec.Body.String())
			}
			achou := false
			for _, e := range problema.Errors {
				if e.Field == caso.campo {
					achou = true
					if e.Message == "" {
						t.Errorf("o erro do campo %s precisa de texto para a tela", e.Field)
					}
				}
			}
			if !achou {
				t.Errorf("esperava o campo %s em errors[]: %s", caso.campo, rec.Body.String())
			}
			if bank.autorDoPlaybook.AtorID != "" {
				t.Error("a recusa não pode ter chamado a escrita do store")
			}
		})
	}
}

func TestSubstituirPlaybookRecusaCorpoInvalido(t *testing.T) {
	bank := bankWithRole(t, "admin")
	bank.playbook = playbookDeTeste()
	h := routerDeTemplate(t, bank, janelaAberta(), &envioDeTeste{}, catalogoDoPlaybook())
	login := loginAs(t, h, "dona@escola.test", testPassword)

	rec := login.enviar(h, http.MethodPut, "/api/v1/playbook", `{"perguntas": `)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("esperava 400, veio %d (%s)", rec.Code, rec.Body.String())
	}
	assertProblemCode(t, rec, "VALIDATION_FAILED")
}

// O playbook é configuração da escola: o atendente não o alcança (ADR-018), e a negativa é auditada.
func TestPlaybookNaoEhDoAtendente(t *testing.T) {
	bank := bankWithRole(t, "atendente")
	bank.playbook = playbookDeTeste()
	h := routerDeTemplate(t, bank, janelaAberta(), &envioDeTeste{}, catalogoDoPlaybook())
	login := loginAs(t, h, "dona@escola.test", testPassword)

	if rec := login.enviar(h, http.MethodGet, "/api/v1/playbook", ""); rec.Code != http.StatusForbidden {
		t.Errorf("GET: o atendente deveria receber 403, veio %d", rec.Code)
	}
	corpo := corpoDoPlaybook(t, recursoDoPlaybook(playbookDeTeste(), nil))
	if rec := login.enviar(h, http.MethodPut, "/api/v1/playbook", corpo); rec.Code != http.StatusForbidden {
		t.Errorf("PUT: o atendente deveria receber 403, veio %d", rec.Code)
	}

	auditado := false
	for _, e := range bank.auditoria {
		if e.Acao == store.ActionForbidden && e.Alvo == "/api/v1/playbook" {
			auditado = true
		}
	}
	if !auditado {
		t.Error("o 403 do playbook precisa ser auditado")
	}
}
