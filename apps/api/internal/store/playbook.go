package store

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"golang.org/x/text/unicode/norm"
)

// ActionPlaybookAlterado é a ação da trilha da edição do playbook (ADR-024, regra 3): salvar vale na
// hora, e cada edição é um **ato** de alguém — quem mudou, quando e o antes → depois. Mora junto do
// seu uso, como a ação da política de atendimento (ADR-018).
const ActionPlaybookAlterado = "playbook_changed"

// Playbook é o roteiro da escola como dado (ADR-024): a **única** linha — não há histórico de versões
// nem rascunho — que reúne a configuração do atendimento, as perguntas de qualificação, os textos com
// categoria de template, as palavras-chave de entrada, os números de teste e os **textos da escola** que os
// marcadores desses textos resolvem. A edição é o que a escola vê, e é o que a conversa usa no momento
// seguinte: salvar vale na hora, e a leitura não toma id.
//
// O horário de atendimento e o SLA **moram no playbook** desde a #100 (ADR-023) — as faixas na
// `horario_do_playbook` e o SLA na coluna `sla_minutos` —, mas **não** nesta struct: quem os edita é a
// política de atendimento (`/api/v1/politica-de-atendimento`), e não a edição do roteiro. Os dois
// escritores são donos de partes diferentes do playbook e não se apagam (veja `apagarConteudo` e
// `SubstituirPoliticaDeAtendimento`), por isso esta leitura — e a edição — os deixam de fora.
type Playbook struct {
	ID string
	// Faixa etária da avaliação de adaptação: abaixo do mínimo é o aniversário; acima do máximo, a
	// matrícula segue sem avaliação.
	AvaliacaoIdadeMin int
	AvaliacaoIdadeMax int
	// Prazo de retorno da criança não apta, em meses.
	RetornoMeses int
	// Pin de localização e link do botão "Ver no mapa". Nulos enquanto a escola não os define.
	Latitude      *float64
	Longitude     *float64
	LinkMapa      string
	Perguntas     []Pergunta
	Mensagens     []MensagemPlaybook
	PalavrasChave []string
	NumerosTeste  []string
	// TextosDaEscola é o outro lado dos marcadores: o dado que `[ENDEREÇO]`, `[DURAÇÃO]` e os demais
	// resolvem no envio. É o que a escola escreve sobre si mesma.
	TextosDaEscola []TextoDaEscola
}

// TextoDaEscola é o dado da escola endereçado por um **marcador** — o par que os textos do playbook leem no
// envio (`[ENDEREÇO]` → o endereço que a escola escreveu). O par é `(playbook_id, marcador)`, e os dois
// lados têm donos diferentes:
//
//   - `Marcador` é **vocabulário do produto**, conjunto fechado (`marcadoresDaEscola`, espelhado no `CHECK`
//     da `texto_da_escola`): a escola **não** o edita, e um marcador fora da lista é recusado;
//   - `Valor` é o que a escola **escreve**, e é o que ela edita. **Vazio é estado válido** — "ainda não
//     escreveu" — e **não envia**: a mensagem que usa o marcador fica parada em vez de sair com lacuna
//     (ADR-024, regra 8). Por isso a validação não recusa o vazio: recusá-lo impediria a escola de salvar
//     um roteiro pela metade, e o seed não passaria pela própria porta de escrita.
type TextoDaEscola struct {
	Marcador string
	Valor    string
}

// Pergunta é uma pergunta de qualificação na sua posição do fluxo linear (ADR-024, regra 4): `Ordem`
// é a sequência, e `Nome` é a chave do roteiro (`q_nome`, `q_horario`).
//
// Cada pergunta **declara o que espera** (regra 5). `TipoResposta` é `aberta` (texto livre) ou
// `fechada`; e uma fechada diz **de onde vêm as alternativas** em `FonteAlternativas`:
//
//   - `lista_fixa` — a escola edita, e as linhas vivem em `Alternativas`;
//   - `turmas`, `modalidades`, `objecoes` — derivado do próprio sistema, que **não se copia**: quem
//     manda na vaga é a turma. Nesse caso `Alternativas` é vazio.
//
// A pergunta aberta não tem fonte (`FonteAlternativas` vazio, que vira nulo no banco).
type Pergunta struct {
	ID                string
	Ordem             int
	Nome              string
	Texto             string
	TipoResposta      string
	FonteAlternativas string
	Alternativas      []OpcaoPergunta
}

// OpcaoPergunta é a alternativa de uma pergunta fechada de **lista fixa** (ADR-024, regra 5). A linha
// tem dois identificadores, e a distinção importa:
//
//   - `ID` (uuid) é a chave da **linha** — substituído a cada gravação, e ninguém de fora o vê;
//   - `EscolhaID` é a chave do **fluxo** — o id que mandamos no menu e que volta em
//     `mensagem.escolha_id` (`0001`). **Vem do payload**, como `Rotulo`, e sobrevive à edição: é por
//     ele que o motor casa a escolha, não pelo `ID`.
//
// Assim, uma edição que não toca na alternativa **não** regera o `escolha_id` nem quebra quem está no
// meio de uma qualificação. O derivado não gera linha aqui: a alternativa derivada é consulta, não
// dado copiado.
type OpcaoPergunta struct {
	ID        string
	EscolhaID string
	Ordem     int
	Rotulo    string
}

// MensagemPlaybook é um texto do playbook com a categoria de template (ADR-008, regra 7): `service`
// sai só na janela de 24h; `utility` e `marketing` exigem template aprovado na Meta.
//
// Junto do texto, a mensagem carrega **o papel dela no roteiro** (#257) — o que o roteiro usa e o
// texto não diz:
//
//   - `Dono` é **quem envia**: o `bot` ou a `equipe`. É o que o motor de envio consulta antes de
//     mandar — o roteiro marca os textos de **uso humano** com *"o bot nunca os envia"*, e sem este
//     campo não havia como recusá-los;
//   - `Assunto` é o **título** da mensagem, o que a escola reconhece na lista e o atendente lê na
//     biblioteca de uso humano (F2.4). Ele não entra no texto que a pessoa recebe;
//   - `Gatilho` é a **âncora** de que a mensagem pende (o fato que o motor observa), e
//     `EsperaMinutos` é a espera pura entre a âncora e o envio (`0` no próprio fato, nulo quando o
//     instante é uma regra da agenda). É o dado que a cadência agenda (ADR-003).
//
// Os quatro são **do produto**, não da escola: ela edita o `Texto`, e o papel da mensagem no fluxo é
// decisão do roteiro. Por isso o `PUT` os **preserva** — quem os lê é o motor, a cadência e a
// biblioteca, e a edição do texto não apaga o que ela não edita (veja `comMetadadosPreservados`).
type MensagemPlaybook struct {
	ID        string
	Nome      string
	Texto     string
	Categoria string
	// Dono é `bot` ou `equipe` (conjunto fechado, espelhado no `CHECK` da `mensagem_playbook`).
	Dono string
	// Assunto é o título da mensagem; vazio é estado válido ("ainda não tem título") e **não** cancela
	// o envio — quem cancela é o marcador vazio (ADR-024, regra 8).
	Assunto string
	// Gatilho é a âncora (conjunto fechado); vazio é "sem lugar no fluxo do bot" — a mensagem que a
	// escola cria pela tela não entra em nenhum momento do roteiro por si.
	Gatilho string
	// EsperaMinutos é a espera entre a âncora e o envio; nula quando o instante vem de uma regra da
	// agenda (a véspera às 18h, o dia da aula com piso das 8h), e zero quando sai no próprio fato.
	EsperaMinutos *int
}

// querier é o que uma leitura precisa: o pool ou a transação. É o que deixa a **mesma** leitura
// servir ao `LerPlaybook` (pool) e à edição, que lê o playbook atual dentro da transação para o
// antes → depois da trilha.
type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// ViolacaoDoPlaybook é uma regra do roteiro que o playbook enviado fere. Carrega o que a tela
// precisa para corrigir: **onde** (a parte do playbook, o índice do item e o campo) e **o quê** (o
// texto). A forma espelha a `ViolacaoDaPolitica` — código estável e mensagem colada no campo —,
// com a `Parte` a mais porque o playbook é um formulário só com quatro listas, e a tela precisa
// saber em qual delas destacar.
type ViolacaoDoPlaybook struct {
	// Parte nomeia a parte do playbook a que a violação pertence: "configuracao", "perguntas",
	// "mensagens", "palavras_chave" ou "textos_da_escola".
	Parte string
	// Indice é a posição do item ofendido na lista da parte; -1 quando a violação é da configuração,
	// que não é lista.
	Indice int
	// Campo é o campo do contrato dentro da parte: "texto", "categoria", "ordem", "palavra", etc.
	// Na alternativa, carrega o caminho aninhado (`alternativas[1].escolha_id`), porque a opção não
	// tem índice próprio no topo.
	Campo string
	// Codigo é o motivo do campo — o `errors[].code` do Problem (`PALAVRA_CHAVE_AMBIGUA`,
	// `MARCADOR_DESCONHECIDO`, ...). O `code` de **topo** é `PLAYBOOK_INVALIDO`: a falha é do roteiro
	// inteiro, e o motivo específico mora no campo.
	Codigo string
	// Mensagem é o texto para a tela, colado no campo.
	Mensagem string
}

// PlaybookInvalido é a recusa de um roteiro que não pode ser gravado. Leva **todas** as violações:
// a tela mostra todas de uma vez, e não uma por reenvio.
type PlaybookInvalido struct {
	Violacoes []ViolacaoDoPlaybook
}

func (e *PlaybookInvalido) Error() string {
	return "o playbook enviado é inválido"
}

// As partes do playbook — o eixo "onde" da violação. São o que a tela edita separadamente, e o que
// o campo do contrato compõe (`perguntas[2].texto`).
const (
	parteConfiguracao   = "configuracao"
	partePerguntas      = "perguntas"
	parteMensagens      = "mensagens"
	partePalavrasChave  = "palavras_chave"
	parteTextosDaEscola = "textos_da_escola"
)

// NormalizarPalavraChave é a forma **canônica** da palavra-chave para o teste de ambiguidade: sem
// espaços nas pontas, em caixa baixa e **sem acento**. É a normalização que o motor aplica na borda
// ao casar a entrada com a palavra cadastrada: `BALLET`, `Ballet` e `ballet` são a **mesma** palavra
// para quem escreve, e `ação`/`acao` também. O banco guarda o que a escola escreveu e recusa só a
// repetição exata — sensível a caixa e acento (`uniq_palavra_chave_playbook_palavra`); a ambiguidade
// de verdade, a que o motor não desfaz, é recusada aqui, sobre esta forma.
func NormalizarPalavraChave(palavra string) string {
	// NFD separa a letra do acento; tirar as marcas combinantes deixa a letra base (á → a, ç → c).
	decomposta := norm.NFD.String(strings.ToLower(strings.TrimSpace(palavra)))
	var b strings.Builder
	for _, r := range decomposta {
		if unicode.Is(unicode.Mn, r) {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// PalavraChaveCasaEntrada diz se a palavra-chave **casa a entrada** — a primeira mensagem de uma
// conversa nova —, e o casamento é por **igualdade**: a entrada inteira, na forma canônica de
// `NormalizarPalavraChave`, tem de ser a palavra. Não basta a palavra aparecer na frase, e é de
// propósito: a palavra-chave é o **assunto** que a pessoa escreve na entrada ("a entrada que o bot
// reconhece", glossário), e o miolo de uma pergunta não é assunto nenhum. `AULA` cadastrada como
// palavra-chave **não** casa "quanto custa a aula?" — o casamento por presença poria o bot a oferecer
// Ballet a quem só perguntou o preço e **calaria** a pergunta de modalidade que a regra preserva
// ("Modalidade não se pergunta quando veio da entrada", `regras.md`).
//
// A **janela** é a entrada, e é o parâmetro: só a primeira mensagem decide, porque é ela que traz o
// assunto. A mesma palavra numa mensagem seguinte **não** casa — o que fazer com o texto fora da
// janela é o desvio do roteiro (ADR-011), não esta função. A palavra vazia não casa nada, nem uma
// entrada vazia. O casamento é do motor da entrada (F1.4), que ainda não existe; aqui mora só a régua
// que ele vai usar, ao lado da normalização da ambiguidade (ADR-024).
func PalavraChaveCasaEntrada(palavra, entrada string) bool {
	palavra = NormalizarPalavraChave(palavra)
	if palavra == "" {
		return false
	}
	return palavra == NormalizarPalavraChave(entrada)
}

// marcadoresConhecidos é o conjunto **canônico** de marcadores aceitos nos textos do playbook,
// espelho de `negocio/roteiros.md`. Um `[MARCADOR]` fora deste conjunto não resolve para dado
// nenhum, e a mensagem sairia com a lacuna que a ADR-024 (regra 8) proíbe.
//
// O cabeçalho de `roteiros.md` lista um **subconjunto** (ESCOLA, NOME, IDADE, MODALIDADE,
// DIAS E HORÁRIOS, ENDEREÇO, DATA E HORA, FAIXA DE PREÇO, PROFESSORA, DIFERENCIAL,
// COMO CHEGAR / PORTARIA, NOME DO ALUNO); os textos usam outros a mais — DURAÇÃO, DIA, HORÁRIO,
// TURMA, MÊS, ATENDENTE, FORMAS DE PAGAMENTO, ... A divergência entre o cabeçalho e os textos é
// decisão de **produto** em aberto (#97): o conjunto abaixo é a **união** dos dois, o que o
// servidor aceita hoje. O marcador base aceita o índice da repetição (`[DIA E HORÁRIO 2]`,
// `[HORÁRIO 1]`), porque o número é da ocorrência, não do marcador.
var marcadoresConhecidos = map[string]bool{
	"ESCOLA":                 true,
	"NOME":                   true,
	"NOME DO ALUNO":          true,
	"IDADE":                  true,
	"MODALIDADE":             true,
	"DIA":                    true,
	"DIA E HORÁRIO":          true,
	"DIAS E HORÁRIOS":        true,
	"HORÁRIO":                true,
	"HORÁRIO DE ATENDIMENTO": true,
	"ENDEREÇO":               true,
	"COMO CHEGAR / PORTARIA": true,
	"DATA E HORA":            true,
	"DURAÇÃO":                true,
	"FAIXA DE PREÇO":         true,
	"FORMAS DE PAGAMENTO":    true,
	"PROFESSORA":             true,
	"TURMA":                  true,
	"DIFERENCIAL":            true,
	"MÊS":                    true,
	"ATENDENTE":              true,
	"ORIENTAÇÃO DE VESTIMENTA PARA A PRIMEIRA AULA": true,
	"INFORMAÇÃO DE ESTACIONAMENTO":                  true,
}

// marcadorRe reconhece um marcador: `[` + inicial maiúscula + o resto, sem colchete. A inicial
// maiúscula separa o **marcador** (o dado) da **diretiva** de botão `[botão: Ver no mapa]`, que é
// anotação de quem lê o roteiro e não faz parte do texto que a pessoa recebe.
var marcadorRe = regexp.MustCompile(`\[([A-ZÁÂÃÀÉÊÍÓÔÕÚÇ][^\[\]]*)\]`)

// marcadoresDaEscola é o conjunto **fechado** dos marcadores que a **escola escreve** — os que têm valor na
// tabela `texto_da_escola`, um por marcador. É **subconjunto** de `marcadoresConhecidos`: aquele é
// tudo o que o servidor aceita num texto, e este é o que a escola dita sobre si mesma. Ficam de fora, e por
// quê:
//
//   - `NOME`, `NOME DO ALUNO` e `IDADE` — do contato e do lead, em tempo de execução;
//   - `MODALIDADE`, `TURMA`, `DIA`, `DIA E HORÁRIO`, `DIAS E HORÁRIOS`, `HORÁRIO`, `DATA E HORA` — da turma
//     e do agendamento (`TURMA` e `PROFESSORA` dependem da #102);
//   - `HORÁRIO DE ATENDIMENTO` — o horário do playbook (`horario_do_playbook`, #100), que é derivado e
//     não texto que a escola escreve;
//   - `ATENDENTE` — quem atende é o usuário da sessão, e não dado da escola;
//   - `MÊS` — a data combinada do retorno, e não um texto que a escola escreve sobre si.
//
// A lista é a **mesma** do `CHECK` da `texto_da_escola`, e é um teste que prova que as duas não divergem
// (padrão de dados e migrações): esta é a origem, e a migração a espelha. A ordem é a da leitura de quem
// preenche — identidade, endereço e acesso, operação da aula, o que a escola tem de diferente, e o
// comercial —, e é a ordem em que o seed grava os nove.
var marcadoresDaEscola = []string{
	"ESCOLA",
	"ENDEREÇO",
	"COMO CHEGAR / PORTARIA",
	"INFORMAÇÃO DE ESTACIONAMENTO",
	"DURAÇÃO",
	"ORIENTAÇÃO DE VESTIMENTA PARA A PRIMEIRA AULA",
	"DIFERENCIAL",
	"FORMAS DE PAGAMENTO",
	"FAIXA DE PREÇO",
}

// marcadorDaEscola diz se o marcador é um dos que a escola escreve. É a régua da validação do texto da
// escola: o `CHECK` do banco recusa o mesmo conjunto, e aqui ele ganha **texto e campo** para a tela.
func marcadorDaEscola(marcador string) bool {
	for _, conhecido := range marcadoresDaEscola {
		if conhecido == marcador {
			return true
		}
	}
	return false
}

// Os **conjuntos fechados** do papel da mensagem no roteiro (#257). Os dois são vocabulário do
// **produto**, e não da escola: ela edita o texto, e quem decide quem envia e quando a mensagem sai é o
// roteiro. A lista é a **mesma** do `CHECK` da `mensagem_playbook`, e um teste de integração insere
// cada valor dela no banco para provar que as duas não divergem (padrão de dados e migrações).

// donoPadrao é o dono de quem o roteiro não numerou — a mensagem que a escola cria pela tela: quem
// envia é o bot, porque um texto novo não é de uso humano até a escola dizer que é.
const donoPadrao = "bot"

// donosDaMensagem é `bot` (o motor) e `equipe` (o uso humano). É por ele que o motor recusa o envio
// humano que o roteiro proíbe: as duas mensagens marcadas com `equipe` (`nao_aprovada`,
// `retorno_6_meses`) o bot **nunca** envia.
var donosDaMensagem = []string{"bot", "equipe"}

// gatilhosDaMensagem é o conjunto **fechado** das âncoras: o fato que o motor observa para decidir que
// a mensagem sai, e de que a cadência (ADR-003) agenda o envio. A ordem é a do atendimento — a
// entrada, o agendamento, o depois da aula, o fora do roteiro, as dúvidas, a objeção e a cadência, os
// casos sem turma, o opt-out e o uso humano. `espera_minutos` diz quanto depois da âncora ela sai.
var gatilhosDaMensagem = []string{
	"entrada",                  // a primeira mensagem da pessoa (palavra-chave ou anúncio)
	"entrada_fora_do_horario",  // a primeira resposta, fora do expediente
	"aluno_fora_do_horario",    // um aluno ou ex-aluno escreve fora do expediente
	"aluno_ja_fez_aula",        // o contato já fez aula experimental antes
	"horario_escolhido",        // a escolha do horário, com a vaga reservada
	"confirmacao_enviada",      // logo depois da confirmação, no mesmo minuto
	"agendamento",              // a aula agendada (a véspera e o dia da aula)
	"aula_encerrada",           // o fim da aula experimental
	"falta_registrada",         // a equipe marca que o aluno faltou
	"conversa_encerrada",       // a pessoa sinaliza que a conversa acabou
	"pergunta_do_lead",         // a pessoa pergunta o que o roteiro já responde
	"fora_do_roteiro",          // a primeira mensagem que as respostas canônicas não cobrem
	"fora_do_roteiro_repetido", // a segunda, ou o pedido de humano: a vez da equipe
	"ultima_mensagem_do_lead",  // o lead parou de responder
	"sem_turma",                // não existe turma para a idade ou a modalidade
	"sem_vaga",                 // nenhuma turma compatível tem vaga
	"idade_abaixo_do_minimo",   // a idade informada é menor que a mínima do playbook
	"aniversario",              // o aniversário de quem está abaixo da idade mínima
	"nao_vai_fechar",           // a pessoa sinaliza que não vai fechar, inclusive "vou pensar"
	"objecao_declarada",        // a pessoa diz o que pesou (valor, horário, distância, timidez)
	"fechamento_sem_matricula", // o atendente encerra o fechamento sem matrícula (o t0)
	"opt_out_total",            // SAIR, PARAR ou CANCELAR
	"opt_out_marketing",        // SEM OFERTAS ou NÃO QUERO OFERTAS
	"avaliacao_nao_aprovada",   // a equipe registra que a criança não está pronta para a turma
	"retorno_vencido",          // venceu a data combinada de tentar de novo
}

// donoDaMensagem e gatilhoDaMensagem são a régua da validação: o `CHECK` do banco recusa o mesmo
// conjunto, e aqui ele ganha **texto e campo** para a tela.
func donoDaMensagem(dono string) bool {
	for _, conhecido := range donosDaMensagem {
		if conhecido == dono {
			return true
		}
	}
	return false
}

func gatilhoDaMensagem(gatilho string) bool {
	for _, conhecido := range gatilhosDaMensagem {
		if conhecido == gatilho {
			return true
		}
	}
	return false
}

// marcadoresDesconhecidos devolve, sem repetir e em ordem de aparição, os marcadores do texto fora
// do conjunto canônico. O número no fim é o índice da repetição e não faz parte do nome:
// `[DIA E HORÁRIO 2]` casa com `DIA E HORÁRIO`.
func marcadoresDesconhecidos(texto string) []string {
	var fora []string
	vistos := map[string]bool{}
	for _, m := range marcadorRe.FindAllStringSubmatch(texto, -1) {
		nome := marcadorBase(m[1])
		if marcadoresConhecidos[nome] || vistos[nome] {
			continue
		}
		vistos[nome] = true
		fora = append(fora, m[1])
	}
	return fora
}

// marcadorBase tira o índice da repetição do fim do marcador (`DIA E HORÁRIO 2` → `DIA E HORÁRIO`).
func marcadorBase(nome string) string {
	nome = strings.TrimSpace(nome)
	i := strings.LastIndexByte(nome, ' ')
	if i < 0 {
		return nome
	}
	if _, err := strconv.Atoi(nome[i+1:]); err == nil {
		return nome[:i]
	}
	return nome
}

// ValidarPlaybook recusa, sobre o **conjunto inteiro**, o que o banco não recusa sozinho com texto.
// Espelha `ValidarPoliticaDeAtendimento`: as invariantes estruturais — categoria, tipo/fonte de
// resposta, ordem e chave repetidas, alternativa, marcador do texto da escola, faixa, prazo, mapa —
// também são `CHECK`, `UNIQUE` ou a FK composta do banco; aqui elas ganham **texto e campo**, em vez do
// 500 de um erro de SQL. O que o banco **não** vê é a **ambiguidade da palavra-chave** (o `UNIQUE` é
// sensível a caixa e acento) e o **marcador desconhecido**, e é aqui, no único lugar que vê o roteiro
// inteiro, que as duas são recusadas. O critério é o da política: só o que a **tela** precisa endereçar
// vira violação com campo; o que não tem onde ser corrigido fica só no banco.
func ValidarPlaybook(pb Playbook) []ViolacaoDoPlaybook {
	var violacoes []ViolacaoDoPlaybook

	// Configuração — os campos do próprio playbook, que não são lista.
	if pb.AvaliacaoIdadeMin < 0 || pb.AvaliacaoIdadeMax < pb.AvaliacaoIdadeMin {
		violacoes = append(violacoes, ViolacaoDoPlaybook{
			Parte: parteConfiguracao, Indice: -1, Campo: "avaliacao_idade_min", Codigo: "FAIXA_INVALIDA",
			Mensagem: "A idade mínima precisa ser zero ou mais, e a máxima não pode ser menor que a mínima.",
		})
	}
	if pb.RetornoMeses <= 0 {
		violacoes = append(violacoes, ViolacaoDoPlaybook{
			Parte: parteConfiguracao, Indice: -1, Campo: "retorno_meses", Codigo: "PRAZO_INVALIDO",
			Mensagem: "O prazo de retorno precisa ser de pelo menos 1 mês.",
		})
	}
	// As duas coordenadas andam juntas (o pin é um ponto), e cada uma tem a sua faixa.
	switch {
	case (pb.Latitude == nil) != (pb.Longitude == nil):
		violacoes = append(violacoes, ViolacaoDoPlaybook{
			Parte: parteConfiguracao, Indice: -1, Campo: "latitude", Codigo: "MAPA_INVALIDO",
			Mensagem: "Latitude e longitude andam juntas: informe as duas ou nenhuma.",
		})
	default:
		if pb.Latitude != nil && (*pb.Latitude < -90 || *pb.Latitude > 90) {
			violacoes = append(violacoes, ViolacaoDoPlaybook{
				Parte: parteConfiguracao, Indice: -1, Campo: "latitude", Codigo: "MAPA_INVALIDO",
				Mensagem: "A latitude precisa estar entre -90 e 90.",
			})
		}
		if pb.Longitude != nil && (*pb.Longitude < -180 || *pb.Longitude > 180) {
			violacoes = append(violacoes, ViolacaoDoPlaybook{
				Parte: parteConfiguracao, Indice: -1, Campo: "longitude", Codigo: "MAPA_INVALIDO",
				Mensagem: "A longitude precisa estar entre -180 e 180.",
			})
		}
	}

	// Palavras-chave: a ambiguidade é do **conjunto**. Dois verbetes que normalizam para a mesma
	// palavra casam a mesma entrada, e o motor não teria como escolher. A primeira fica; a seguinte
	// vira violação, apontando a palavra que ela repete.
	vista := map[string]int{}
	for i, palavra := range pb.PalavrasChave {
		chave := NormalizarPalavraChave(palavra)
		if j, repetida := vista[chave]; repetida {
			violacoes = append(violacoes, ViolacaoDoPlaybook{
				Parte: partePalavrasChave, Indice: i, Campo: "palavra", Codigo: "PALAVRA_CHAVE_AMBIGUA",
				Mensagem: fmt.Sprintf("Esta palavra é a mesma que %q depois de ignorar caixa e acento.", pb.PalavrasChave[j]),
			})
			continue
		}
		vista[chave] = i
	}

	// Perguntas: o nome e a ordem são únicos no roteiro, e a pergunta declara o que espera — o tipo e
	// a fonte têm de ser coerentes (ADR-024, regra 5). A alternativa só existe para a lista fixa: o
	// derivado não se copia, e a aberta não tem alternativa.
	nomesPergunta := map[string]int{}
	ordensPergunta := map[int]int{}
	for i, q := range pb.Perguntas {
		if q.Ordem <= 0 {
			violacoes = append(violacoes, ViolacaoDoPlaybook{
				Parte: partePerguntas, Indice: i, Campo: "ordem", Codigo: "ORDEM_INVALIDA",
				Mensagem: "A posição da pergunta precisa ser maior que zero.",
			})
		} else if _, repetida := ordensPergunta[q.Ordem]; repetida {
			violacoes = append(violacoes, ViolacaoDoPlaybook{
				Parte: partePerguntas, Indice: i, Campo: "ordem", Codigo: "ORDEM_REPETIDA",
				Mensagem: fmt.Sprintf("Já existe uma pergunta na posição %d.", q.Ordem),
			})
		} else {
			ordensPergunta[q.Ordem] = i
		}
		if j, repetido := nomesPergunta[q.Nome]; repetido {
			violacoes = append(violacoes, ViolacaoDoPlaybook{
				Parte: partePerguntas, Indice: i, Campo: "nome", Codigo: "NOME_REPETIDO",
				Mensagem: fmt.Sprintf("Já existe uma pergunta chamada %q (posição %d).", q.Nome, j+1),
			})
		} else {
			nomesPergunta[q.Nome] = i
		}

		switch q.TipoResposta {
		case "aberta":
			if q.FonteAlternativas != "" {
				violacoes = append(violacoes, ViolacaoDoPlaybook{
					Parte: partePerguntas, Indice: i, Campo: "fonte_alternativas", Codigo: "FONTE_INCOERENTE",
					Mensagem: "Uma pergunta aberta não tem fonte de alternativas.",
				})
			}
		case "fechada":
			switch q.FonteAlternativas {
			case "":
				violacoes = append(violacoes, ViolacaoDoPlaybook{
					Parte: partePerguntas, Indice: i, Campo: "fonte_alternativas", Codigo: "FONTE_INCOERENTE",
					Mensagem: "Uma pergunta fechada precisa dizer de onde vêm as alternativas.",
				})
			case "lista_fixa", "turmas", "modalidades", "objecoes":
			default:
				violacoes = append(violacoes, ViolacaoDoPlaybook{
					Parte: partePerguntas, Indice: i, Campo: "fonte_alternativas", Codigo: "FONTE_INVALIDA",
					Mensagem: "A fonte precisa ser lista_fixa, turmas, modalidades ou objecoes.",
				})
			}
		default:
			violacoes = append(violacoes, ViolacaoDoPlaybook{
				Parte: partePerguntas, Indice: i, Campo: "tipo_resposta", Codigo: "TIPO_RESPOSTA_INVALIDO",
				Mensagem: "O tipo de resposta precisa ser aberta ou fechada.",
			})
		}

		// Alternativa só na lista fixa. A FK composta do banco recusa as outras; aqui ela ganha texto,
		// e a tela sabe que o caminho é remover as alternativas (o derivado) ou trocar a fonte.
		if len(q.Alternativas) > 0 && q.FonteAlternativas != "lista_fixa" {
			violacoes = append(violacoes, ViolacaoDoPlaybook{
				Parte: partePerguntas, Indice: i, Campo: "alternativas", Codigo: "ALTERNATIVA_INDEVIDA",
				Mensagem: "Só a pergunta de lista fixa tem alternativas; o que é derivado não se copia.",
			})
		}

		for _, marcador := range marcadoresDesconhecidos(q.Texto) {
			violacoes = append(violacoes, ViolacaoDoPlaybook{
				Parte: partePerguntas, Indice: i, Campo: "texto", Codigo: "MARCADOR_DESCONHECIDO",
				Mensagem: fmt.Sprintf("O marcador [%s] não é conhecido do playbook.", marcador),
			})
		}

		// As alternativas: ordem, rótulo e `escolha_id` são únicos **dentro** da pergunta (as três
		// `UNIQUE` do banco). A chave do campo carrega o índice aninhado, porque a opção não tem
		// índice próprio no topo do formulário.
		ordensOpcao := map[int]bool{}
		escolhas := map[string]bool{}
		rotulos := map[string]bool{}
		for k, o := range q.Alternativas {
			campo := fmt.Sprintf("alternativas[%d]", k)
			if o.Ordem <= 0 {
				violacoes = append(violacoes, ViolacaoDoPlaybook{
					Parte: partePerguntas, Indice: i, Campo: campo + ".ordem", Codigo: "ORDEM_INVALIDA",
					Mensagem: "A posição da alternativa precisa ser maior que zero.",
				})
			} else if ordensOpcao[o.Ordem] {
				violacoes = append(violacoes, ViolacaoDoPlaybook{
					Parte: partePerguntas, Indice: i, Campo: campo + ".ordem", Codigo: "ORDEM_REPETIDA",
					Mensagem: fmt.Sprintf("Já existe uma alternativa na posição %d.", o.Ordem),
				})
			} else {
				ordensOpcao[o.Ordem] = true
			}
			if escolhas[o.EscolhaID] {
				violacoes = append(violacoes, ViolacaoDoPlaybook{
					Parte: partePerguntas, Indice: i, Campo: campo + ".escolha_id", Codigo: "ESCOLHA_REPETIDA",
					Mensagem: fmt.Sprintf("Já existe uma alternativa com a escolha %q.", o.EscolhaID),
				})
			} else {
				escolhas[o.EscolhaID] = true
			}
			if rotulos[o.Rotulo] {
				violacoes = append(violacoes, ViolacaoDoPlaybook{
					Parte: partePerguntas, Indice: i, Campo: campo + ".rotulo", Codigo: "ROTULO_REPETIDO",
					Mensagem: fmt.Sprintf("Já existe uma alternativa com o rótulo %q.", o.Rotulo),
				})
			} else {
				rotulos[o.Rotulo] = true
			}
		}
	}

	// Mensagens: cada texto tem categoria explícita (ADR-024, regra 7), texto não vazio e nome
	// único, e cada marcador do texto tem de ser conhecido (regra 8).
	nomesMensagem := map[string]int{}
	for i, m := range pb.Mensagens {
		if j, repetido := nomesMensagem[m.Nome]; repetido {
			violacoes = append(violacoes, ViolacaoDoPlaybook{
				Parte: parteMensagens, Indice: i, Campo: "nome", Codigo: "NOME_REPETIDO",
				Mensagem: fmt.Sprintf("Já existe um texto chamado %q (posição %d).", m.Nome, j+1),
			})
		} else {
			nomesMensagem[m.Nome] = i
		}
		switch m.Categoria {
		case "":
			violacoes = append(violacoes, ViolacaoDoPlaybook{
				Parte: parteMensagens, Indice: i, Campo: "categoria", Codigo: "CATEGORIA_AUSENTE",
				Mensagem: "Escolha a categoria do envio: service, utility ou marketing.",
			})
		case "service", "utility", "marketing":
		default:
			violacoes = append(violacoes, ViolacaoDoPlaybook{
				Parte: parteMensagens, Indice: i, Campo: "categoria", Codigo: "CATEGORIA_INVALIDA",
				Mensagem: "A categoria precisa ser service, utility ou marketing.",
			})
		}
		if strings.TrimSpace(m.Texto) == "" {
			violacoes = append(violacoes, ViolacaoDoPlaybook{
				Parte: parteMensagens, Indice: i, Campo: "texto", Codigo: "TEXTO_VAZIO",
				Mensagem: "O texto da mensagem não pode ficar vazio.",
			})
		}
		for _, marcador := range marcadoresDesconhecidos(m.Texto) {
			violacoes = append(violacoes, ViolacaoDoPlaybook{
				Parte: parteMensagens, Indice: i, Campo: "texto", Codigo: "MARCADOR_DESCONHECIDO",
				Mensagem: fmt.Sprintf("O marcador [%s] não é conhecido do playbook.", marcador),
			})
		}

		// O papel da mensagem no roteiro (#257): `dono` e `gatilho` são conjuntos fechados, e a espera
		// não pode ser negativa — as três são invariantes do roteiro, e o banco as recusa pelo `CHECK`.
		// **O vazio passa**: esses campos não são do `PUT` (quem os preserva é a escrita, casando pelo
		// `nome`), então o que não veio não é violação; o que veio **errado** é, e vira recusa com
		// campo e texto em vez do 500 de um erro de SQL.
		if m.Dono != "" && !donoDaMensagem(m.Dono) {
			violacoes = append(violacoes, ViolacaoDoPlaybook{
				Parte: parteMensagens, Indice: i, Campo: "dono", Codigo: "DONO_INVALIDO",
				Mensagem: "Quem envia o texto é o bot ou a equipe.",
			})
		}
		if m.Gatilho != "" && !gatilhoDaMensagem(m.Gatilho) {
			violacoes = append(violacoes, ViolacaoDoPlaybook{
				Parte: parteMensagens, Indice: i, Campo: "gatilho", Codigo: "GATILHO_INVALIDO",
				Mensagem: "O gatilho precisa ser um dos que o roteiro conhece.",
			})
		}
		if m.EsperaMinutos != nil && *m.EsperaMinutos < 0 {
			violacoes = append(violacoes, ViolacaoDoPlaybook{
				Parte: parteMensagens, Indice: i, Campo: "espera_minutos", Codigo: "ESPERA_INVALIDA",
				Mensagem: "A espera até o envio não pode ser negativa.",
			})
		}
	}

	// Textos da escola: o `marcador` é **vocabulário do produto** — conjunto fechado —, e repeti-lo faria
	// dois valores para a mesma pergunta. O conjunto é o `CHECK` da `texto_da_escola` e a repetição é a
	// chave primária; aqui os dois ganham **texto e campo**, para a tela destacar em vez de devolver o 500 de
	// um erro de SQL.
	//
	// O **valor vazio passa**: é estado válido — "a escola ainda não escreveu" —, e quem o pune é o envio,
	// que **cancela** a mensagem que usa o marcador (ADR-024, regra 8). Recusá-lo aqui impediria a escola de
	// salvar um roteiro pela metade e o próprio seed não passaria por esta porta.
	marcadoresVistos := map[string]int{}
	for i, t := range pb.TextosDaEscola {
		if !marcadorDaEscola(t.Marcador) {
			violacoes = append(violacoes, ViolacaoDoPlaybook{
				Parte: parteTextosDaEscola, Indice: i, Campo: "marcador", Codigo: "MARCADOR_INVALIDO",
				Mensagem: "Só existe texto da escola para os marcadores que a escola escreve, e este não é um deles.",
			})
		}
		if j, repetido := marcadoresVistos[t.Marcador]; repetido {
			violacoes = append(violacoes, ViolacaoDoPlaybook{
				Parte: parteTextosDaEscola, Indice: i, Campo: "marcador", Codigo: "MARCADOR_REPETIDO",
				Mensagem: fmt.Sprintf("Já existe um texto para o marcador %q (posição %d).", t.Marcador, j+1),
			})
			continue
		}
		marcadoresVistos[t.Marcador] = i
	}

	return violacoes
}

// SubstituirPlaybook **substitui** o playbook único — a configuração e o conteúdo inteiro — numa
// transação só (ADR-024): o banco nunca fica com o playbook pela metade, e a leitura seguinte já é a
// edição. O verbo é o da política (`SubstituirPoliticaDeAtendimento`), porque a operação é a mesma:
// editar é substituir no lugar, o que não veio deixa de existir, e não há rascunho nem publicar. A
// gravação **cria** a linha quando ela não existe e, quando existe — o caso do banco novo, que já nasce
// com o playbook do seed —, **atualiza** a mesma linha: o roteiro da escola é substituído, nunca
// acumulado.
//
// A edição é um **ato auditado** (ADR-024, regra 3): quem mudou entra na trilha na **mesma
// transação** do ato, com o antes → depois compacto no motivo — ato sem prova não acontece (ADR-018).
//
// A validação das invariantes de negócio e das estruturais acontece **antes** de qualquer escrita
// (`ValidarPlaybook`): violação é recusa com texto, e o banco não fica meio-editado nem a trilha
// ganha um ato que não houve. A palavra-chave sem ambiguidade, que o `UNIQUE` do banco não vê por
// ser sensível a caixa e acento, e o marcador desconhecido moram lá; as demais repetem, com texto, o
// que o banco já recusa — categoria, tipo/fonte, alternativa, ordem, nome, escolha, faixa, prazo e
// mapa — para a tela mostrar no campo, em vez do 500 de um erro de SQL.
//
// A edição **preserva** o horário e o SLA: o playbook tem dois escritores — esta função (o roteiro) e a
// política de atendimento (o horário e o SLA) —, e um não pode apagar o do outro. O que garante isso é o
// mesmo movimento do `apagarConteudo`: cada escritor mexe **só** nas suas tabelas e nas suas colunas —
// aqui, nada de `horario_do_playbook` no laço e nada de `sla_minutos` no `update`.
//
// Pelo mesmo motivo ela **preserva o papel de cada mensagem no roteiro** (#257) — `dono`, `assunto`,
// `gatilho` e `espera_minutos` —, que é do produto e não do formulário: quem os resolve é o
// `comMetadadosPreservados`, casando pelo `nome` da mensagem, e o `PUT` só os muda quando o corpo os
// traz. Sem isso, salvar o texto da escola apagaria o `dono` das duas mensagens de uso humano e as
// tornaria enviáveis pelo bot — o oposto do que o roteiro decide.
func (p *Postgres) SubstituirPlaybook(ctx context.Context, pb Playbook, autor AuditEvent) error {
	if violacoes := ValidarPlaybook(pb); len(violacoes) > 0 {
		return &PlaybookInvalido{Violacoes: violacoes}
	}

	tx, err := p.Pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// O `for update` trava a linha única, se existir: dois editores não se atropelam, e o
	// substituir do conteúdo acontece sobre um estado estável.
	var id string
	err = tx.QueryRow(ctx, `select id from playbook for update`).Scan(&id)

	// O motivo da trilha é o antes → depois **compacto**, e não o roteiro inteiro: é o que responde
	// "o que mudou" sem virar cópia do dado. A criação não tem antes — o motivo fica vazio, e o ato
	// (a ação, o ator, o instante) já conta a história.
	motivo := ""
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		novo, err := uuid.NewV7()
		if err != nil {
			return fmt.Errorf("gerar id do playbook: %w", err)
		}
		id = novo.String()
		if _, err := tx.Exec(ctx, `
			insert into playbook (id, avaliacao_idade_min, avaliacao_idade_max, retorno_meses,
			                      latitude, longitude, link_mapa)
			values ($1, $2, $3, $4, $5, $6, $7)`,
			id, pb.AvaliacaoIdadeMin, pb.AvaliacaoIdadeMax, pb.RetornoMeses,
			pb.Latitude, pb.Longitude, pb.LinkMapa); err != nil {
			return fmt.Errorf("gravar o playbook: %w", err)
		}
		// Não há antes: o papel de cada mensagem no roteiro vem do corpo, e o que ele não trouxer fica
		// com o padrão — do bot, sem título e sem lugar no fluxo.
		pb = comMetadadosPreservados(pb, nil)
	case err != nil:
		return fmt.Errorf("procurar o playbook: %w", err)
	default:
		// Já existe: lê o **antes** e troca o conteúdo inteiro, para o playbook refletir exatamente o
		// que foi enviado — editar é substituir, não acrescentar.
		antes, err := lerPlaybook(ctx, tx)
		if err != nil {
			return err
		}
		// O `PUT` edita o **texto** da mensagem; o papel dela no roteiro (`dono`, `assunto`, `gatilho` e
		// `espera_minutos`, #257) ele **preserva**: o corpo resolve cada um pelo que já estava gravado,
		// casado pelo `nome`, e só o que veio no corpo vence. É o mesmo movimento do horário e do SLA —
		// um escritor não apaga o do outro —, aqui dentro da própria mensagem.
		pb = comMetadadosPreservados(pb, antes.Mensagens)
		// Ato é mudança: uma edição que não muda nada não escreve nem audita, como a política de
		// atendimento (ADR-018). O resumo vazio é "nada mudou".
		if motivo = resumoDaEdicaoDoPlaybook(antes, pb); motivo == "" {
			return tx.Commit(ctx)
		}
		if _, err := tx.Exec(ctx, `
			update playbook
			set avaliacao_idade_min = $2, avaliacao_idade_max = $3, retorno_meses = $4,
			    latitude = $5, longitude = $6, link_mapa = $7, updated_at = now()
			where id = $1`,
			id, pb.AvaliacaoIdadeMin, pb.AvaliacaoIdadeMax, pb.RetornoMeses,
			pb.Latitude, pb.Longitude, pb.LinkMapa); err != nil {
			return fmt.Errorf("atualizar o playbook: %w", err)
		}
		if err := apagarConteudo(ctx, tx, id); err != nil {
			return err
		}
	}

	if err := gravarConteudo(ctx, tx, id, pb); err != nil {
		return err
	}

	if err := registrarAuditoria(ctx, tx, AuditEvent{
		AtorID:    autor.AtorID,
		Acao:      ActionPlaybookAlterado,
		Motivo:    motivo,
		RequestID: autor.RequestID,
	}); err != nil {
		return err
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

// comMetadadosPreservados devolve o playbook com o **papel de cada mensagem no roteiro** (#257)
// resolvido: `dono`, `assunto`, `gatilho` e `espera_minutos`. A régua é "o que veio no corpo vence; o
// que não veio é o que já estava gravado; o que não tem nem um nem outro fica com o padrão" — e o
// casamento é pelo `nome`, a chave estável da mensagem (a mesma que o provedor usa como nome de
// template, ADR-025). É o que faz o `PUT`, que substitui o **texto** do playbook, não apagar o papel
// que a edição do texto não edita: mesmo movimento do horário e do SLA, um escritor não apaga o do
// outro. `anteriores` é `nil` na criação, quando não há o que preservar.
func comMetadadosPreservados(pb Playbook, anteriores []MensagemPlaybook) Playbook {
	porNome := make(map[string]MensagemPlaybook, len(anteriores))
	for _, a := range anteriores {
		porNome[a.Nome] = a
	}

	mensagens := make([]MensagemPlaybook, len(pb.Mensagens))
	copy(mensagens, pb.Mensagens)
	for i := range mensagens {
		m := &mensagens[i]
		antes := porNome[m.Nome]
		if m.Dono == "" {
			m.Dono = antes.Dono
		}
		if m.Dono == "" {
			// A mensagem nova — a que a escola cria pela tela — nasce do bot: um texto que ela escreve
			// não é de uso humano até ela dizer que é, e um `dono` vazio não passaria no `CHECK`.
			m.Dono = donoPadrao
		}
		if m.Assunto == "" {
			m.Assunto = antes.Assunto
		}
		if m.Gatilho == "" {
			m.Gatilho = antes.Gatilho
		}
		if m.EsperaMinutos == nil {
			m.EsperaMinutos = antes.EsperaMinutos
		}
	}
	pb.Mensagens = mensagens
	return pb
}

// gravarConteudo grava o conteúdo do playbook — perguntas com as suas alternativas, textos,
// palavras-chave e números de teste — na transação do chamador. É o que a edição usa depois de
// limpar o conteúdo antigo (o playbook é substituído, não acrescentado).
func gravarConteudo(ctx context.Context, tx pgx.Tx, playbookID string, pb Playbook) error {
	for _, q := range pb.Perguntas {
		qid, err := uuid.NewV7()
		if err != nil {
			return fmt.Errorf("gerar id da pergunta: %w", err)
		}
		// `fonte_alternativas` nulo é a pergunta aberta; `nulo` converte o vazio em nulo.
		if _, err := tx.Exec(ctx, `
			insert into pergunta (id, playbook_id, ordem, nome, texto, tipo_resposta, fonte_alternativas)
			values ($1, $2, $3, $4, $5, $6, $7)`,
			qid.String(), playbookID, q.Ordem, q.Nome, q.Texto, q.TipoResposta,
			nulo(q.FonteAlternativas)); err != nil {
			return fmt.Errorf("gravar a pergunta %q: %w", q.Nome, err)
		}

		// A alternativa da lista fixa. `escolha_id` é a chave do fluxo, vinda do payload: uma
		// alternativa em pergunta aberta ou derivada é recusada pelo banco (a FK composta), e é isso
		// que se quer: o derivado não se copia.
		for _, o := range q.Alternativas {
			oid, err := uuid.NewV7()
			if err != nil {
				return fmt.Errorf("gerar id da alternativa: %w", err)
			}
			if _, err := tx.Exec(ctx, `
				insert into opcao_pergunta (id, pergunta_id, escolha_id, ordem, rotulo)
				values ($1, $2, $3, $4, $5)`,
				oid.String(), qid.String(), o.EscolhaID, o.Ordem, o.Rotulo); err != nil {
				return fmt.Errorf("gravar a alternativa %q da pergunta %q: %w", o.Rotulo, q.Nome, err)
			}
		}
	}

	for _, m := range pb.Mensagens {
		mid, err := uuid.NewV7()
		if err != nil {
			return fmt.Errorf("gerar id da mensagem: %w", err)
		}
		if _, err := tx.Exec(ctx, `
			insert into mensagem_playbook (id, playbook_id, nome, texto, categoria, dono, assunto, gatilho, espera_minutos)
			values ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
			mid.String(), playbookID, m.Nome, m.Texto, m.Categoria, m.Dono, m.Assunto,
			nulo(m.Gatilho), m.EsperaMinutos); err != nil {
			return fmt.Errorf("gravar a mensagem %q: %w", m.Nome, err)
		}
	}

	for _, palavra := range pb.PalavrasChave {
		pid, err := uuid.NewV7()
		if err != nil {
			return fmt.Errorf("gerar id da palavra-chave: %w", err)
		}
		if _, err := tx.Exec(ctx, `
			insert into palavra_chave (id, playbook_id, palavra)
			values ($1, $2, $3)`, pid.String(), playbookID, palavra); err != nil {
			return fmt.Errorf("gravar a palavra-chave %q: %w", palavra, err)
		}
	}

	for _, telefone := range pb.NumerosTeste {
		if _, err := tx.Exec(ctx, `
			insert into numero_teste (playbook_id, telefone)
			values ($1, $2)`, playbookID, telefone); err != nil {
			return fmt.Errorf("gravar o número de teste %q: %w", telefone, err)
		}
	}

	// Os textos da escola. A chave é o par (playbook, marcador), e o valor vazio é gravado como veio: é
	// estado válido, e é o que diz que a escola ainda não escreveu aquele marcador.
	for _, t := range pb.TextosDaEscola {
		if _, err := tx.Exec(ctx, `
			insert into texto_da_escola (playbook_id, marcador, valor)
			values ($1, $2, $3)`, playbookID, t.Marcador, t.Valor); err != nil {
			return fmt.Errorf("gravar o texto da escola %q: %w", t.Marcador, err)
		}
	}
	return nil
}

// apagarConteudo limpa o conteúdo de um playbook. Serve à edição: substituir o conteúdo antigo antes
// de gravar o novo é o que faz o playbook refletir exatamente o que foi enviado, sem sobras do que
// saiu. A alternativa sai junto com a pergunta (a FK composta é `on delete cascade`), então o laço só
// lista as tabelas do playbook.
//
// O horário (`horario_do_playbook`) **não** entra na lista, e é de propósito: ele é do outro escritor do
// playbook — a política de atendimento (`SubstituirPoliticaDeAtendimento`) —, e a edição do roteiro não
// o apaga. Pelo mesmo motivo o `update` da configuração não toca a coluna `sla_minutos`.
func apagarConteudo(ctx context.Context, tx pgx.Tx, playbookID string) error {
	// Os nomes são constantes do código, não entrada de fora: o laço é só para não repetir a query. A
	// alternativa sai junto com a pergunta (a FK composta é `on delete cascade`).
	for _, tabela := range []string{"pergunta", "mensagem_playbook", "palavra_chave", "numero_teste", "texto_da_escola"} {
		if _, err := tx.Exec(ctx, "delete from "+tabela+" where playbook_id = $1", playbookID); err != nil {
			return fmt.Errorf("limpar o conteúdo do playbook: %w", err)
		}
	}
	return nil
}

// LerPlaybook lê o playbook único da escola e o seu conteúdo, na ordem em que o fluxo usa: as
// perguntas por `ordem` (com as alternativas por `ordem`), os textos por `nome`, os textos da escola por
// `marcador`, palavras e números como vieram. A leitura **não toma id**: só existe um playbook (ADR-024).
// Devolve ErrNotFound quando não há linha — o banco novo **nasce** com o playbook do seed, e a
// ausência é o que sobra quando a linha sai (o `down` da migração, ou a escola sem roteiro).
func (p *Postgres) LerPlaybook(ctx context.Context) (Playbook, error) {
	return lerPlaybook(ctx, p.Pool)
}

// lerPlaybook é a leitura sobre um `querier` qualquer, para o mesmo código servir ao pool e à
// transação da edição.
func lerPlaybook(ctx context.Context, q querier) (Playbook, error) {
	var pb Playbook
	err := q.QueryRow(ctx, `
		select id, avaliacao_idade_min, avaliacao_idade_max, retorno_meses,
		       latitude, longitude, link_mapa
		from playbook`).Scan(
		&pb.ID, &pb.AvaliacaoIdadeMin, &pb.AvaliacaoIdadeMax, &pb.RetornoMeses,
		&pb.Latitude, &pb.Longitude, &pb.LinkMapa)
	if errors.Is(err, pgx.ErrNoRows) {
		return Playbook{}, ErrNotFound
	}
	if err != nil {
		return Playbook{}, fmt.Errorf("ler o playbook: %w", err)
	}

	if pb.Perguntas, err = lerPerguntas(ctx, q, pb.ID); err != nil {
		return Playbook{}, err
	}
	if pb.Mensagens, err = lerMensagensDoPlaybook(ctx, q, pb.ID); err != nil {
		return Playbook{}, err
	}
	if pb.PalavrasChave, err = lerPalavrasChave(ctx, q, pb.ID); err != nil {
		return Playbook{}, err
	}
	if pb.NumerosTeste, err = lerNumerosTeste(ctx, q, pb.ID); err != nil {
		return Playbook{}, err
	}
	if pb.TextosDaEscola, err = lerTextosDaEscola(ctx, q, pb.ID); err != nil {
		return Playbook{}, err
	}
	return pb, nil
}

func lerPerguntas(ctx context.Context, q querier, playbookID string) ([]Pergunta, error) {
	rows, err := q.Query(ctx, `
		select id, ordem, nome, texto, tipo_resposta, fonte_alternativas
		from pergunta
		where playbook_id = $1
		order by ordem`, playbookID)
	if err != nil {
		return nil, fmt.Errorf("listar as perguntas: %w", err)
	}
	defer rows.Close()

	var perguntas []Pergunta
	for rows.Next() {
		var qt Pergunta
		var fonte *string
		if err := rows.Scan(&qt.ID, &qt.Ordem, &qt.Nome, &qt.Texto, &qt.TipoResposta, &fonte); err != nil {
			return nil, fmt.Errorf("ler a pergunta: %w", err)
		}
		if fonte != nil {
			qt.FonteAlternativas = *fonte
		}
		perguntas = append(perguntas, qt)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listar as perguntas: %w", err)
	}

	// As alternativas vêm em **um** query para todas as perguntas, e não uma por pergunta: N+1 é
	// bug (padrão de dados). O anexo é por id, em memória.
	if len(perguntas) == 0 {
		return nil, nil
	}
	ops, err := q.Query(ctx, `
		select o.pergunta_id, o.id, o.escolha_id, o.ordem, o.rotulo
		from opcao_pergunta o
		join pergunta p on p.id = o.pergunta_id
		where p.playbook_id = $1
		order by o.pergunta_id, o.ordem`, playbookID)
	if err != nil {
		return nil, fmt.Errorf("listar as alternativas: %w", err)
	}
	defer ops.Close()

	porPergunta := map[string][]OpcaoPergunta{}
	for ops.Next() {
		var perguntaID string
		var o OpcaoPergunta
		if err := ops.Scan(&perguntaID, &o.ID, &o.EscolhaID, &o.Ordem, &o.Rotulo); err != nil {
			return nil, fmt.Errorf("ler a alternativa: %w", err)
		}
		porPergunta[perguntaID] = append(porPergunta[perguntaID], o)
	}
	if err := ops.Err(); err != nil {
		return nil, fmt.Errorf("listar as alternativas: %w", err)
	}
	for i := range perguntas {
		perguntas[i].Alternativas = porPergunta[perguntas[i].ID]
	}
	return perguntas, nil
}

func lerMensagensDoPlaybook(ctx context.Context, q querier, playbookID string) ([]MensagemPlaybook, error) {
	rows, err := q.Query(ctx, `
		select id, nome, texto, categoria, dono, assunto, gatilho, espera_minutos
		from mensagem_playbook
		where playbook_id = $1
		order by nome`, playbookID)
	if err != nil {
		return nil, fmt.Errorf("listar as mensagens do playbook: %w", err)
	}
	defer rows.Close()

	var mensagens []MensagemPlaybook
	for rows.Next() {
		var m MensagemPlaybook
		var gatilho *string
		if err := rows.Scan(&m.ID, &m.Nome, &m.Texto, &m.Categoria, &m.Dono, &m.Assunto,
			&gatilho, &m.EsperaMinutos); err != nil {
			return nil, fmt.Errorf("ler a mensagem do playbook: %w", err)
		}
		if gatilho != nil {
			m.Gatilho = *gatilho
		}
		mensagens = append(mensagens, m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listar as mensagens do playbook: %w", err)
	}
	return mensagens, nil
}

func lerPalavrasChave(ctx context.Context, q querier, playbookID string) ([]string, error) {
	rows, err := q.Query(ctx, `
		select palavra
		from palavra_chave
		where playbook_id = $1
		order by palavra`, playbookID)
	if err != nil {
		return nil, fmt.Errorf("listar as palavras-chave: %w", err)
	}
	defer rows.Close()

	var palavras []string
	for rows.Next() {
		var palavra string
		if err := rows.Scan(&palavra); err != nil {
			return nil, fmt.Errorf("ler a palavra-chave: %w", err)
		}
		palavras = append(palavras, palavra)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listar as palavras-chave: %w", err)
	}
	return palavras, nil
}

func lerNumerosTeste(ctx context.Context, q querier, playbookID string) ([]string, error) {
	rows, err := q.Query(ctx, `
		select telefone
		from numero_teste
		where playbook_id = $1
		order by telefone`, playbookID)
	if err != nil {
		return nil, fmt.Errorf("listar os números de teste: %w", err)
	}
	defer rows.Close()

	var numeros []string
	for rows.Next() {
		var telefone string
		if err := rows.Scan(&telefone); err != nil {
			return nil, fmt.Errorf("ler o número de teste: %w", err)
		}
		numeros = append(numeros, telefone)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listar os números de teste: %w", err)
	}
	return numeros, nil
}

// lerTextosDaEscola lê os textos da escola por **marcador**, e é essa a ordem da leitura: a ordem em que a
// tela os mostra é a do vocabulário do produto, que ela conhece pelo contrato. A leitura traz o valor vazio
// como ele está gravado — quem decide não enviar é o envio, e não a leitura (ADR-024, regra 8).
func lerTextosDaEscola(ctx context.Context, q querier, playbookID string) ([]TextoDaEscola, error) {
	rows, err := q.Query(ctx, `
		select marcador, valor
		from texto_da_escola
		where playbook_id = $1
		order by marcador`, playbookID)
	if err != nil {
		return nil, fmt.Errorf("listar os textos da escola: %w", err)
	}
	defer rows.Close()

	var textos []TextoDaEscola
	for rows.Next() {
		var t TextoDaEscola
		if err := rows.Scan(&t.Marcador, &t.Valor); err != nil {
			return nil, fmt.Errorf("ler o texto da escola: %w", err)
		}
		textos = append(textos, t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listar os textos da escola: %w", err)
	}
	return textos, nil
}

// resumoDaEdicaoDoPlaybook é o antes → depois compacto da trilha (ADR-024, regra 3): o tamanho de
// cada parte do roteiro e a configuração que mudou, sem o conteúdo — a trilha prova o ato, e o texto
// a escola vê na tela. A forma "N → M" e "parte alterada" é a mesma da política de atendimento.
func resumoDaEdicaoDoPlaybook(antes, depois Playbook) string {
	var partes []string
	if !mesmasPerguntas(antes.Perguntas, depois.Perguntas) {
		partes = append(partes, resumoDoConjunto("perguntas", "alteradas", len(antes.Perguntas), len(depois.Perguntas)))
	}
	if !mesmasMensagens(antes.Mensagens, depois.Mensagens) {
		partes = append(partes, resumoDoConjunto("textos", "alterados", len(antes.Mensagens), len(depois.Mensagens)))
	}
	if !mesmosTextos(antes.PalavrasChave, depois.PalavrasChave) {
		partes = append(partes, resumoDoConjunto("palavras-chave", "alteradas", len(antes.PalavrasChave), len(depois.PalavrasChave)))
	}
	if !mesmosTextos(antes.NumerosTeste, depois.NumerosTeste) {
		partes = append(partes, resumoDoConjunto("números de teste", "alterados", len(antes.NumerosTeste), len(depois.NumerosTeste)))
	}
	// Os textos da escola mudam pelo **valor**, e não só pelo tamanho: a escola preenche o endereço que
	// estava vazio sem mexer no número de linhas, e isso é mudança que a trilha precisa registrar.
	if !mesmosTextosDaEscola(antes.TextosDaEscola, depois.TextosDaEscola) {
		partes = append(partes, resumoDoConjunto("textos da escola", "alterados", len(antes.TextosDaEscola), len(depois.TextosDaEscola)))
	}
	if antes.AvaliacaoIdadeMin != depois.AvaliacaoIdadeMin || antes.AvaliacaoIdadeMax != depois.AvaliacaoIdadeMax {
		partes = append(partes, fmt.Sprintf("faixa de avaliação %d..%d → %d..%d",
			antes.AvaliacaoIdadeMin, antes.AvaliacaoIdadeMax, depois.AvaliacaoIdadeMin, depois.AvaliacaoIdadeMax))
	}
	if antes.RetornoMeses != depois.RetornoMeses {
		partes = append(partes, fmt.Sprintf("retorno %d → %d meses", antes.RetornoMeses, depois.RetornoMeses))
	}
	if !mesmoNumero(antes.Latitude, depois.Latitude) || !mesmoNumero(antes.Longitude, depois.Longitude) ||
		antes.LinkMapa != depois.LinkMapa {
		partes = append(partes, "mapa alterado")
	}
	return strings.Join(partes, "; ")
}

// resumoDoConjunto é uma parte do roteiro na trilha: o tamanho quando muda, e "alterada(o)" quando o
// número é o mesmo mas o conteúdo não. O particípio entra de fora porque o português o flexiona — a
// tabela de gênero não é problema deste resumo.
func resumoDoConjunto(nome, participio string, antes, depois int) string {
	if antes != depois {
		return fmt.Sprintf("%s %d → %d", nome, antes, depois)
	}
	return nome + " " + participio
}

// mesmoNumero compara coordenadas nulas: ausência só é igual a ausência.
func mesmoNumero(a, b *float64) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// As comparações abaixo decidem se uma parte mudou — ignoram o **id da linha** (`OpcaoPergunta.ID`,
// `Pergunta.ID`), que a edição regera a cada gravação, e comparam sem depender da ordem em que o
// chamador mandou os itens: a mesma lista em ordem diferente é a mesma lista. O `escolha_id` **não**
// é ignorado: ele é dado do payload, e mudá-lo é mudar a alternativa.

func mesmasPerguntas(a, b []Pergunta) bool {
	if len(a) != len(b) {
		return false
	}
	a, b = ordenarPerguntas(a), ordenarPerguntas(b)
	for i := range a {
		if a[i].Ordem != b[i].Ordem || a[i].Nome != b[i].Nome || a[i].Texto != b[i].Texto ||
			a[i].TipoResposta != b[i].TipoResposta || a[i].FonteAlternativas != b[i].FonteAlternativas ||
			!mesmasAlternativas(a[i].Alternativas, b[i].Alternativas) {
			return false
		}
	}
	return true
}

func ordenarPerguntas(p []Pergunta) []Pergunta {
	cp := append([]Pergunta(nil), p...)
	sort.Slice(cp, func(i, j int) bool { return cp[i].Ordem < cp[j].Ordem })
	return cp
}

// mesmosTextosDaEscola compara pelo **marcador**, e não pela posição: a leitura ordena por marcador e a
// escrita grava o que veio, então a mesma lista em ordem diferente é a mesma lista. O que não se ignora é o
// **valor** — preencher um marcador que estava vazio é mudança, e mudança é ato (ADR-018).
func mesmosTextosDaEscola(a, b []TextoDaEscola) bool {
	if len(a) != len(b) {
		return false
	}
	porMarcador := func(t []TextoDaEscola) map[string]string {
		m := make(map[string]string, len(t))
		for _, x := range t {
			m[x.Marcador] = x.Valor
		}
		return m
	}
	va, vb := porMarcador(a), porMarcador(b)
	for marcador, valor := range va {
		if outro, existe := vb[marcador]; !existe || outro != valor {
			return false
		}
	}
	return true
}

func mesmasAlternativas(a, b []OpcaoPergunta) bool {
	if len(a) != len(b) {
		return false
	}
	a, b = append([]OpcaoPergunta(nil), a...), append([]OpcaoPergunta(nil), b...)
	porOrdem := func(o []OpcaoPergunta) {
		sort.Slice(o, func(i, j int) bool { return o[i].Ordem < o[j].Ordem })
	}
	porOrdem(a)
	porOrdem(b)
	for i := range a {
		if a[i].Ordem != b[i].Ordem || a[i].EscolhaID != b[i].EscolhaID || a[i].Rotulo != b[i].Rotulo {
			return false
		}
	}
	return true
}

// mesmasMensagens compara as mensagens por **nome** e pelo que a edição edita — o texto, a categoria e
// o papel da mensagem no roteiro (`dono`, `assunto`, `gatilho` e `espera_minutos`, #257), que o
// chamador já resolveu. O `ID` fica de fora porque a gravação o regera.
func mesmasMensagens(a, b []MensagemPlaybook) bool {
	if len(a) != len(b) {
		return false
	}
	a, b = append([]MensagemPlaybook(nil), a...), append([]MensagemPlaybook(nil), b...)
	porNome := func(m []MensagemPlaybook) {
		sort.Slice(m, func(i, j int) bool { return m[i].Nome < m[j].Nome })
	}
	porNome(a)
	porNome(b)
	for i := range a {
		if a[i].Nome != b[i].Nome || a[i].Texto != b[i].Texto || a[i].Categoria != b[i].Categoria ||
			a[i].Dono != b[i].Dono || a[i].Assunto != b[i].Assunto || a[i].Gatilho != b[i].Gatilho ||
			!mesmoInteiro(a[i].EsperaMinutos, b[i].EsperaMinutos) {
			return false
		}
	}
	return true
}

// mesmoInteiro compara inteiros anuláveis: ausência só é igual a ausência (a espera da mensagem que não
// tem intervalo, #257).
func mesmoInteiro(a, b *int) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// mesmosTextos compara duas listas de texto como **conjunto**: a ordem não importa, e a repetição
// não existe (o banco a recusa por `unique`).
func mesmosTextos(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	sa, sb := append([]string(nil), a...), append([]string(nil), b...)
	sort.Strings(sa)
	sort.Strings(sb)
	for i := range sa {
		if sa[i] != sb[i] {
			return false
		}
	}
	return true
}
