package store

import (
	"io/fs"
	"regexp"
	"strings"
	"testing"
)

// playbookValido é um roteiro completo e válido no formato da ADR-024: uma pergunta de cada tipo,
// duas mensagens com categoria e um texto que usa marcadores conhecidos. É a base das recusas — cada
// teste estraga **uma** coisa e espera a violação daquela regra. Gêmeo do `playbookDeTeste` da
// integração, que vive em arquivo com build tag e não enxerga o unitário.
func playbookValido() Playbook {
	latitude, longitude := -23.5613, -46.6558
	return Playbook{
		AvaliacaoIdadeMin: 3,
		AvaliacaoIdadeMax: 5,
		RetornoMeses:      6,
		Latitude:          &latitude,
		Longitude:         &longitude,
		LinkMapa:          "https://maps.example/escola",
		Perguntas: []Pergunta{
			{Ordem: 1, Nome: "q_nome", Texto: "E o nome de quem vai dançar?", TipoResposta: "aberta"},
			{Ordem: 2, Nome: "q_modalidade", Texto: "O interesse é mais Ballet ou Jazz?",
				TipoResposta: "fechada", FonteAlternativas: "modalidades"},
			{Ordem: 3, Nome: "q_horario", Texto: "Perfeito, [NOME]! Qual horário funciona melhor?",
				TipoResposta: "fechada", FonteAlternativas: "lista_fixa",
				Alternativas: []OpcaoPergunta{
					{EscolhaID: "h1", Ordem: 1, Rotulo: "Segunda 18h"},
					{EscolhaID: "h2", Ordem: 2, Rotulo: "Quarta 17h"},
				}},
		},
		Mensagens: []MensagemPlaybook{
			{Nome: "boas_vindas", Texto: "Olá! Somos [ESCOLA].", Categoria: "service"},
			{Nome: "lembrete_d_0", Texto: "Bom dia, [NOME]! A aula é hoje.", Categoria: "utility"},
		},
		PalavrasChave: []string{"BALLET", "JAZZ"},
		NumerosTeste:  []string{"+5511900000000"},
		// Um texto da escola preenchido e um vazio: os dois são estado válido — o vazio é "ainda não
		// escreveu", e é o envio que cancela a mensagem que o usa (ADR-024, regra 8).
		TextosDaEscola: []TextoDaEscola{
			{Marcador: "ENDEREÇO", Valor: "Rua Exemplo, 100"},
			{Marcador: "DURAÇÃO", Valor: ""},
		},
	}
}

func TestValidarPlaybookAceitaRoteiroValido(t *testing.T) {
	if violacoes := ValidarPlaybook(playbookValido()); len(violacoes) != 0 {
		t.Fatalf("esperava nenhuma violação, veio %+v", violacoes)
	}
}

// Nove marcadores com o **valor vazio** passam na validação: é o estado em que o seed deixa a
// tabela, e é estado **válido** — "a escola ainda não escreveu". Quem pune o vazio é o envio, que cancela a
// mensagem que usa o marcador (ADR-024, regra 8), e não a porta de escrita: recusá-lo aqui impediria a
// escola de salvar um roteiro pela metade, e o próprio seed não passaria pela validação do que grava.
func TestValidarPlaybookAceitaTextoDaEscolaVazio(t *testing.T) {
	pb := playbookValido()
	pb.TextosDaEscola = make([]TextoDaEscola, 0, len(marcadoresDaEscola))
	for _, marcador := range marcadoresDaEscola {
		pb.TextosDaEscola = append(pb.TextosDaEscola, TextoDaEscola{Marcador: marcador})
	}

	if violacoes := ValidarPlaybook(pb); len(violacoes) != 0 {
		t.Fatalf("os marcadores da escola, vazios, precisam passar: %+v", violacoes)
	}
}

// A constante do Go é a **origem** do conjunto fechado, e o `CHECK` da `texto_da_escola` a espelha: este
// teste guarda o lado do código (sem repetição e sem marcador a mais), e o de integração insere cada
// marcador dela na tabela para provar que as duas listas não divergem (padrão de dados e migrações).
func TestMarcadorDaEscolaReconheceSoOConjuntoFechado(t *testing.T) {
	if len(marcadoresDaEscola) != 9 {
		t.Fatalf("o conjunto fechado tem nove marcadores, veio %d", len(marcadoresDaEscola))
	}
	vistos := map[string]bool{}
	for _, marcador := range marcadoresDaEscola {
		if vistos[marcador] {
			t.Errorf("a constante repete o marcador %q", marcador)
		}
		vistos[marcador] = true
		if !marcadorDaEscola(marcador) {
			t.Errorf("%q deveria ser um marcador da escola", marcador)
		}
	}

	// Os que o roteiro usa e a escola **não** escreve ficam fora: vêm do contato, do lead, da turma, do
	// agendamento ou de outra issue. E o marcador sem acento não vale — a régua é a string exata.
	fora := []string{
		"", "ENDERECO", "TURMA", "PROFESSORA", "ATENDENTE", "MÊS", "HORÁRIO DE ATENDIMENTO",
		"NOME", "IDADE",
	}
	for _, marcador := range fora {
		if marcadorDaEscola(marcador) {
			t.Errorf("%q não é um marcador que a escola escreve", marcador)
		}
	}
}

// ponteiroInteiro é o ponteiro que o `espera_minutos` anulável usa nos testes — o mesmo que o contrato
// gera para um campo opcional.
func ponteiroInteiro(n int) *int { return &n }

// A constante do Go é a **origem** dos conjuntos fechados do papel da mensagem no roteiro (#257), e o
// `CHECK` da `mensagem_playbook` a espelha: este teste guarda o lado do código (o tamanho, a ausência de
// repetição e o que fica de fora), e o de integração insere cada valor dela no banco para provar que as
// duas listas não divergem (padrão de dados e migrações).
func TestDonoEGatilhoDaMensagemReconhecemSoOConjuntoFechado(t *testing.T) {
	if len(donosDaMensagem) != 2 {
		t.Fatalf("quem envia é o bot ou a equipe, veio %v", donosDaMensagem)
	}
	if donoPadrao != "bot" {
		t.Errorf("a mensagem nova nasce do bot, veio %q", donoPadrao)
	}
	for _, dono := range donosDaMensagem {
		if !donoDaMensagem(dono) {
			t.Errorf("%q deveria ser um dono do roteiro", dono)
		}
	}
	// A régua é a string exata: o caso do valor cru não vale, e o vazio é o "não veio no corpo", que a
	// validação deixa passar e a escrita preserva.
	for _, fora := range []string{"", "BOT", "Equipe", "diretor", "sistema"} {
		if donoDaMensagem(fora) {
			t.Errorf("%q não é um dono do roteiro", fora)
		}
	}

	if len(gatilhosDaMensagem) < 10 {
		t.Fatalf("as âncoras do roteiro são muitas, veio %d", len(gatilhosDaMensagem))
	}
	vistos := map[string]bool{}
	for _, gatilho := range gatilhosDaMensagem {
		if vistos[gatilho] {
			t.Errorf("a constante repete o gatilho %q", gatilho)
		}
		vistos[gatilho] = true
		if !gatilhoDaMensagem(gatilho) {
			t.Errorf("%q deveria ser um gatilho do roteiro", gatilho)
		}
	}
	for _, fora := range []string{"", "ENTRADA", "quando_der", "bot", "utm_source"} {
		if gatilhoDaMensagem(fora) {
			t.Errorf("%q não é um gatilho do roteiro", fora)
		}
	}
}

// O conjunto canônico aceita os marcadores que os roteiros usam — inclusive os que **não** estão no
// cabeçalho de `roteiros.md` e as formas com índice (`[DIA E HORÁRIO 2]`, `[HORÁRIO 1]`) —, e ignora
// a diretiva de botão, que é anotação e não dado.
func TestValidarPlaybookAceitaOsMarcadoresDosRoteiros(t *testing.T) {
	pb := playbookValido()
	pb.Mensagens = []MensagemPlaybook{{
		Nome: "todos", Categoria: "utility",
		Texto: "[ESCOLA] [NOME] [NOME DO ALUNO] [IDADE] [MODALIDADE] [DIAS E HORÁRIOS] [ENDEREÇO] " +
			"[DATA E HORA] [FAIXA DE PREÇO] [PROFESSORA] " +
			"[DIFERENCIAL] [COMO CHEGAR / PORTARIA] [DURAÇÃO] [DIA] [HORÁRIO] " +
			"[HORÁRIO 1] [HORÁRIO 2] [DIA E HORÁRIO 1] [DIA E HORÁRIO 2] [HORÁRIO DE ATENDIMENTO] " +
			"[TURMA] [MÊS] [ATENDENTE] [FORMAS DE PAGAMENTO] " +
			"[ORIENTAÇÃO DE VESTIMENTA PARA A PRIMEIRA AULA] [INFORMAÇÃO DE ESTACIONAMENTO]\n[botão: Ver no mapa]",
	}}
	if violacoes := ValidarPlaybook(pb); len(violacoes) != 0 {
		t.Fatalf("esperava nenhuma violação, veio %+v", violacoes)
	}
}

// Cada invariante tem a sua recusa: o teste estraga uma coisa no roteiro válido e espera **uma**
// violação com o código, a parte e o campo que a tela lê.
func TestValidarPlaybookRecusaCadaInvariante(t *testing.T) {
	casos := []struct {
		nome   string
		mexer  func(*Playbook)
		codigo string
		parte  string
		indice int
		campo  string
	}{
		{
			"palavra-chave ambígua por caixa",
			func(pb *Playbook) { pb.PalavrasChave = []string{"BALLET", "ballet"} },
			"PALAVRA_CHAVE_AMBIGUA", partePalavrasChave, 1, "palavra",
		},
		{
			"palavra-chave ambígua por acento",
			func(pb *Playbook) { pb.PalavrasChave = []string{"AÇÃO", "acao"} },
			"PALAVRA_CHAVE_AMBIGUA", partePalavrasChave, 1, "palavra",
		},
		{
			"categoria ausente",
			func(pb *Playbook) { pb.Mensagens[0].Categoria = "" },
			"CATEGORIA_AUSENTE", parteMensagens, 0, "categoria",
		},
		{
			"categoria fora da lista",
			func(pb *Playbook) { pb.Mensagens[0].Categoria = "promocao" },
			"CATEGORIA_INVALIDA", parteMensagens, 0, "categoria",
		},
		{
			"texto de mensagem vazio",
			func(pb *Playbook) { pb.Mensagens[0].Texto = "   " },
			"TEXTO_VAZIO", parteMensagens, 0, "texto",
		},
		{
			"nome de mensagem repetido",
			func(pb *Playbook) { pb.Mensagens[1].Nome = "boas_vindas" },
			"NOME_REPETIDO", parteMensagens, 1, "nome",
		},
		{
			"marcador desconhecido na mensagem",
			func(pb *Playbook) { pb.Mensagens[0].Texto = "Oi, [NOME COMPLETO]!" },
			"MARCADOR_DESCONHECIDO", parteMensagens, 0, "texto",
		},
		{
			"marcador desconhecido na pergunta",
			func(pb *Playbook) { pb.Perguntas[0].Texto = "Oi, [QUALQUER COISA]?" },
			"MARCADOR_DESCONHECIDO", partePerguntas, 0, "texto",
		},
		{
			"ordem de pergunta não positiva",
			func(pb *Playbook) { pb.Perguntas[0].Ordem = 0 },
			"ORDEM_INVALIDA", partePerguntas, 0, "ordem",
		},
		{
			"ordem de pergunta repetida",
			func(pb *Playbook) { pb.Perguntas[1].Ordem = 1 },
			"ORDEM_REPETIDA", partePerguntas, 1, "ordem",
		},
		{
			"nome de pergunta repetido",
			func(pb *Playbook) { pb.Perguntas[1].Nome = "q_nome" },
			"NOME_REPETIDO", partePerguntas, 1, "nome",
		},
		{
			"tipo de resposta fora da lista",
			func(pb *Playbook) { pb.Perguntas[0].TipoResposta = "mista" },
			"TIPO_RESPOSTA_INVALIDO", partePerguntas, 0, "tipo_resposta",
		},
		{
			"pergunta aberta com fonte",
			func(pb *Playbook) { pb.Perguntas[0].FonteAlternativas = "lista_fixa" },
			"FONTE_INCOERENTE", partePerguntas, 0, "fonte_alternativas",
		},
		{
			"pergunta fechada sem fonte",
			func(pb *Playbook) { pb.Perguntas[1].FonteAlternativas = "" },
			"FONTE_INCOERENTE", partePerguntas, 1, "fonte_alternativas",
		},
		{
			"fonte fora da lista",
			func(pb *Playbook) { pb.Perguntas[1].FonteAlternativas = "whatsapp" },
			"FONTE_INVALIDA", partePerguntas, 1, "fonte_alternativas",
		},
		{
			"alternativa em pergunta aberta",
			func(pb *Playbook) {
				pb.Perguntas[0].Alternativas = []OpcaoPergunta{{EscolhaID: "x", Ordem: 1, Rotulo: "Ballet"}}
			},
			"ALTERNATIVA_INDEVIDA", partePerguntas, 0, "alternativas",
		},
		{
			"alternativa em pergunta de derivado",
			func(pb *Playbook) {
				pb.Perguntas[1].Alternativas = []OpcaoPergunta{{EscolhaID: "x", Ordem: 1, Rotulo: "Ballet"}}
			},
			"ALTERNATIVA_INDEVIDA", partePerguntas, 1, "alternativas",
		},
		{
			"ordem de alternativa não positiva",
			func(pb *Playbook) { pb.Perguntas[2].Alternativas[0].Ordem = 0 },
			"ORDEM_INVALIDA", partePerguntas, 2, "alternativas[0].ordem",
		},
		{
			"ordem de alternativa repetida",
			func(pb *Playbook) { pb.Perguntas[2].Alternativas[1].Ordem = 1 },
			"ORDEM_REPETIDA", partePerguntas, 2, "alternativas[1].ordem",
		},
		{
			"escolha_id de alternativa repetido",
			func(pb *Playbook) { pb.Perguntas[2].Alternativas[1].EscolhaID = "h1" },
			"ESCOLHA_REPETIDA", partePerguntas, 2, "alternativas[1].escolha_id",
		},
		{
			"rótulo de alternativa repetido",
			func(pb *Playbook) { pb.Perguntas[2].Alternativas[1].Rotulo = "Segunda 18h" },
			"ROTULO_REPETIDO", partePerguntas, 2, "alternativas[1].rotulo",
		},
		{
			"faixa de avaliação invertida",
			func(pb *Playbook) { pb.AvaliacaoIdadeMin, pb.AvaliacaoIdadeMax = 6, 3 },
			"FAIXA_INVALIDA", parteConfiguracao, -1, "avaliacao_idade_min",
		},
		{
			"faixa de avaliação negativa",
			func(pb *Playbook) { pb.AvaliacaoIdadeMin = -1 },
			"FAIXA_INVALIDA", parteConfiguracao, -1, "avaliacao_idade_min",
		},
		{
			"prazo de retorno não positivo",
			func(pb *Playbook) { pb.RetornoMeses = 0 },
			"PRAZO_INVALIDO", parteConfiguracao, -1, "retorno_meses",
		},
		{
			"coordenada solta",
			func(pb *Playbook) { pb.Longitude = nil },
			"MAPA_INVALIDO", parteConfiguracao, -1, "latitude",
		},
		{
			"latitude fora da faixa",
			func(pb *Playbook) { fora := 91.0; pb.Latitude = &fora },
			"MAPA_INVALIDO", parteConfiguracao, -1, "latitude",
		},
		{
			"longitude fora da faixa",
			func(pb *Playbook) { fora := 181.0; pb.Longitude = &fora },
			"MAPA_INVALIDO", parteConfiguracao, -1, "longitude",
		},
		{
			// `TURMA` é marcador conhecido do roteiro, mas **não** é um que a escola escreve: o texto da
			// escola é só o que a escola dita sobre si. O `CHECK` da `texto_da_escola` recusa o mesmo conjunto.
			"marcador do texto da escola fora do conjunto",
			func(pb *Playbook) { pb.TextosDaEscola = []TextoDaEscola{{Marcador: "TURMA", Valor: "Ballet 18h"}} },
			"MARCADOR_INVALIDO", parteTextosDaEscola, 0, "marcador",
		},
		{
			"marcador do texto da escola vazio",
			func(pb *Playbook) { pb.TextosDaEscola = []TextoDaEscola{{Marcador: "", Valor: "x"}} },
			"MARCADOR_INVALIDO", parteTextosDaEscola, 0, "marcador",
		},
		{
			"marcador do texto da escola repetido",
			func(pb *Playbook) { pb.TextosDaEscola[1].Marcador = "ENDEREÇO" },
			"MARCADOR_REPETIDO", parteTextosDaEscola, 1, "marcador",
		},
		{
			// O papel da mensagem no roteiro (#257): `dono` e `gatilho` são conjuntos **fechados**, e a
			// espera não pode ser negativa. O **vazio** passa — é o corpo do `PUT`, que os preserva —, e
			// quem recusa o valor de fora é a mesma régua do `CHECK` do banco.
			"dono fora do conjunto",
			func(pb *Playbook) { pb.Mensagens[0].Dono = "diretor" },
			"DONO_INVALIDO", parteMensagens, 0, "dono",
		},
		{
			"gatilho desconhecido do roteiro",
			func(pb *Playbook) { pb.Mensagens[0].Gatilho = "quando_der" },
			"GATILHO_INVALIDO", parteMensagens, 0, "gatilho",
		},
		{
			"espera negativa até o envio",
			func(pb *Playbook) { pb.Mensagens[0].EsperaMinutos = ponteiroInteiro(-1) },
			"ESPERA_INVALIDA", parteMensagens, 0, "espera_minutos",
		},
	}

	for _, c := range casos {
		t.Run(c.nome, func(t *testing.T) {
			pb := playbookValido()
			c.mexer(&pb)

			violacoes := ValidarPlaybook(pb)
			if len(violacoes) != 1 {
				t.Fatalf("esperava uma violação, veio %+v", violacoes)
			}
			v := violacoes[0]
			if v.Codigo != c.codigo || v.Parte != c.parte || v.Indice != c.indice || v.Campo != c.campo {
				t.Errorf("violação = {%s %s[%d].%s}; queria {%s %s[%d].%s}",
					v.Codigo, v.Parte, v.Indice, v.Campo, c.codigo, c.parte, c.indice, c.campo)
			}
			if v.Mensagem == "" {
				t.Error("a violação precisa de texto para a tela")
			}
		})
	}
}

// A recusa é do **conjunto**: um roteiro com mais de um defeito devolve todas as violações, e a tela
// mostra todas de uma vez — não uma por reenvio.
func TestValidarPlaybookDevolveTodasAsViolacoes(t *testing.T) {
	pb := playbookValido()
	pb.Mensagens[0].Categoria = ""
	pb.PalavrasChave = []string{"JAZZ", "jazz"}
	pb.Perguntas[0].Texto = "Oi, [DESCONHECIDO]?"

	if violacoes := ValidarPlaybook(pb); len(violacoes) != 3 {
		t.Fatalf("esperava três violações, veio %d: %+v", len(violacoes), violacoes)
	}
}

func TestNormalizarPalavraChaveIgnoraCaixaEAcento(t *testing.T) {
	casos := map[string]string{
		"  BALLET ": "ballet",
		"Ballet":    "ballet",
		"ballet":    "ballet",
		"JAZZ":      "jazz",
		"AÇÃO":      "acao",
		"Ação":      "acao",
		"João":      "joao",
		"":          "",
	}
	for entrada, quero := range casos {
		t.Run(entrada, func(t *testing.T) {
			if veio := NormalizarPalavraChave(entrada); veio != quero {
				t.Errorf("NormalizarPalavraChave(%q) = %q; queria %q", entrada, veio, quero)
			}
		})
	}
}

// A palavra-chave casa a **entrada** — a primeira mensagem de uma conversa nova — por **igualdade**:
// a mensagem inteira, na forma canônica de `NormalizarPalavraChave`. É esta a régua do motor da
// entrada (F1.4), e o teste fixa a decisão de semântica (#260): a palavra sozinha casa ("ballet"),
// a palavra composta casa inteira ("ballet infantil"), e a palavra **no meio de uma frase não casa**
// — nem o AULA de "quanto custa a aula?", nem o ballet de "quero fazer ballet" —, porque o assunto
// da conversa é a mensagem, e casar o miolo de uma pergunta calaria a pergunta de modalidade que a
// entrada não respondeu.
func TestPalavraChaveCasaEntrada(t *testing.T) {
	casos := []struct {
		nome    string
		palavra string
		entrada string
		casa    bool
	}{
		// Igualdade normalizada: caixa, acento e espaço nas pontas não contam.
		{"caixa diferente", "BALLET", "ballet", true},
		{"espaços nas pontas", "BALLET", "  Ballet  ", true},
		{"acento", "AÇÃO", "acao", true},
		{"idênticas", "JAZZ", "JAZZ", true},

		// Palavra composta: a mensagem inteira é a palavra composta.
		{"composta", "Ballet Infantil", "ballet infantil", true},
		{"composta em caixa alta", "Ballet Infantil", "BALLET INFANTIL", true},

		// A palavra no meio da frase — o caso que decide a decisão (não casa).
		{"AULA na pergunta de preço", "AULA", "quanto custa a aula?", false},
		{"ballet numa frase", "BALLET", "quero fazer ballet", false},
		{"ballet depois de saudação", "BALLET", "oi, quero fazer ballet", false},
		{"jazz no meio da frase", "JAZZ", "meu filho quer jazz", false},

		// A entrada é a mensagem inteira: nem prefixo, nem pedaço, nem mais de uma palavra.
		{"mais do que a palavra", "BALLET", "ballet infantil", false},
		{"começo igual não é a palavra", "BALLET", "balletinho", false},
		{"duas palavras na mensagem", "BALLET", "quero ballet e jazz", false},

		// A palavra vazia não casa nada, nem uma entrada vazia.
		{"palavra vazia", "", "ballet", false},
		{"entrada vazia", "AULA", "", false},
		{"os dois vazios", "", "", false},
	}
	for _, c := range casos {
		t.Run(c.nome, func(t *testing.T) {
			if veio := PalavraChaveCasaEntrada(c.palavra, c.entrada); veio != c.casa {
				t.Errorf("PalavraChaveCasaEntrada(%q, %q) = %v; queria %v",
					c.palavra, c.entrada, veio, c.casa)
			}
		})
	}
}

func TestMarcadorBaseTiraOIndiceDaRepeticao(t *testing.T) {
	casos := map[string]string{
		"DIA E HORÁRIO 2":        "DIA E HORÁRIO",
		"DIA 3":                  "DIA",
		"HORÁRIO 2":              "HORÁRIO",
		"NOME":                   "NOME",
		"NOME DO ALUNO":          "NOME DO ALUNO",
		"HORÁRIO DE ATENDIMENTO": "HORÁRIO DE ATENDIMENTO",
	}
	for entrada, quero := range casos {
		t.Run(entrada, func(t *testing.T) {
			if veio := marcadorBase(entrada); veio != quero {
				t.Errorf("marcadorBase(%q) = %q; queria %q", entrada, veio, quero)
			}
		})
	}
}

// A diretiva de botão `[botão: Ver no mapa]` não é marcador: é anotação de quem lê o roteiro, e fica
// fora do texto que a pessoa recebe.
func TestMarcadoresDesconhecidosIgnoraADiretivaDeBotao(t *testing.T) {
	if fora := marcadoresDesconhecidos("texto\n[botão: Ver no mapa]"); len(fora) != 0 {
		t.Fatalf("a diretiva de botão não é marcador, veio %v", fora)
	}
}

// Os marcadores do catálogo comercial **saíram** do produto: o `[PLANO]`, o `[VALOR E CONDIÇÃO]` e o
// `[MOTIVO DA RECOMENDAÇÃO]` não estão mais no conjunto canônico, e um texto que os cite é recusado
// como `MARCADOR_DESCONHECIDO` — a mensagem sairia com a lacuna que a ADR-024 (regra 8) proíbe.
func TestMarcadoresDePlanoSairamDoConjuntoCanonico(t *testing.T) {
	for _, marcador := range []string{"PLANO", "VALOR E CONDIÇÃO", "MOTIVO DA RECOMENDAÇÃO"} {
		if marcadoresConhecidos[marcador] {
			t.Errorf("%q não podia ser conhecido: os planos saíram do produto", marcador)
		}
	}

	pb := playbookValido()
	pb.Mensagens[0].Texto = "Recomendo o [PLANO 2], porque [MOTIVO DA RECOMENDAÇÃO]."
	violacoes := ValidarPlaybook(pb)
	if len(violacoes) != 2 {
		t.Fatalf("esperava duas violações, veio %+v", violacoes)
	}
	for i, quero := range []string{"PLANO 2", "MOTIVO DA RECOMENDAÇÃO"} {
		v := violacoes[i]
		if v.Codigo != "MARCADOR_DESCONHECIDO" || v.Parte != parteMensagens || v.Campo != "texto" {
			t.Errorf("violação %d = {%s %s.%s}; queria {MARCADOR_DESCONHECIDO %s.texto}", i, v.Codigo, v.Parte, v.Campo, parteMensagens)
		}
		if !strings.Contains(v.Mensagem, quero) {
			t.Errorf("a violação %d devia nomear %q: %q", i, quero, v.Mensagem)
		}
	}
}

// O bot não negocia preço (#259): pode dar a **faixa** — é o que a `preco` faz —, mas **desconto, plano
// e condição** são do humano, e para **todo mundo**, não só para o menor. Este teste varre os **textos**
// que a migração unificada semeia e falha se algum voltar a convidar ao orçamento ou a oferecer
// desconto/condição especial — a regressão da `objecao_preco`, que pedia o orçamento da família.
//
// O que ele vigia, e o que deixa passar de propósito: `orçamento` (o convite que saiu), `desconto` e
// `condição especial` são o que a regra derruba. **Mencionar o plano não é negociá-lo**, e dizer que *as
// condições* saem **na aula** é deferir, não negociar — por isso a varredura não pega `plano` nem
// `condição` soltos. Varre só a `0001` (é lá que o texto vive; a `0002` e a `0004` só tocam o papel) e só
// o corpo `$txt$…$txt$`, para os comentários da migração poderem nomear a regra que o texto respeita.
func TestSeedNaoNegociaPreco(t *testing.T) {
	migracao, err := fs.ReadFile(Migracoes(), "0001_esquema_inicial.sql")
	if err != nil {
		t.Fatalf("ler a migração unificada: %v", err)
	}
	casamento := regexp.MustCompile(`(?s)v_playbook, '([a-z0-9_]+)', \$txt\$(.*?)\$txt\$`)
	mensagens := casamento.FindAllStringSubmatch(string(migracao), -1)
	if len(mensagens) == 0 {
		t.Fatal("o extrator não casou com a 0001: nenhuma mensagem semeada")
	}
	proibidas := []string{"orçamento", "desconto", "condição especial", "condições especiais"}
	achouObjecao := false
	for _, m := range mensagens {
		nome, texto := m[1], strings.ToLower(m[2])
		if nome == "objecao_preco" {
			achouObjecao = true
		}
		for _, proibida := range proibidas {
			if strings.Contains(texto, proibida) {
				t.Errorf("a mensagem %q convida ao orçamento ou oferece desconto/condição (%q): o bot não negocia preço (#259)", nome, proibida)
			}
		}
	}
	if !achouObjecao {
		t.Fatal("a varredura não achou a objecao_preco: o extrator não está lendo a 0001")
	}
}
