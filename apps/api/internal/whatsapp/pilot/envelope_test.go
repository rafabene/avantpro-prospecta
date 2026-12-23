package pilot

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/rafabene/avantpro-prospecta/apps/api/internal/whatsapp"
)

// As fixtures são **amostras da documentação do provedor**, anonimizadas: os telefones são os
// dos exemplos dele (`5511999999999` e `5511888888888`), o nome é "Ana", e os identificadores
// foram fabricados com o formato real (`wamid.…`). Nenhum dado de pessoa real entra aqui, e o
// `TestFixturesNaoTemTelefoneForaDoExemplo` guarda isso.
//
// Quando houver número conectado (F0.3), vale gravar uma entrega de verdade e juntar ao lado —
// amostra de doc pega mudança de formato, mas só uma gravação pega o que o provedor acrescenta.

func TestInterpretarEnvelope(t *testing.T) {
	casos := []struct {
		arquivo   string
		queroErro error
		conferir  func(t *testing.T, evento whatsapp.Evento)
	}{
		{
			arquivo: "mensagem_texto.json",
			conferir: func(t *testing.T, evento whatsapp.Evento) {
				conferirUmaMensagem(t, evento, "text")
				mensagem := evento.Mensagens[0]
				if mensagem.Texto != "Boa tarde! Ainda tem vaga na turma de terça?" {
					t.Fatalf("texto: %q", mensagem.Texto)
				}
				// A Meta manda só os dígitos; o identificador do projeto é E.164 com `+` (ADR-002).
				if mensagem.De.Telefone != "+5511999999999" || mensagem.De.Nome != "Ana" {
					t.Fatalf("de quem: %+v", mensagem.De)
				}
				if !mensagem.RecebidaEm.Equal(time.Unix(1792756800, 0).UTC()) {
					t.Fatalf("recebida em: %v", mensagem.RecebidaEm)
				}
			},
		},
		{
			arquivo: "mensagem_midia.json",
			conferir: func(t *testing.T, evento whatsapp.Evento) {
				conferirUmaMensagem(t, evento, "image")
				midia := evento.Mensagens[0].Midia
				if midia == nil {
					t.Fatal("a mídia tem de vir no evento")
				}
				if midia.ID != "media_do_provedor" || midia.Tipo != whatsapp.MidiaImagem {
					t.Fatalf("mídia: %+v", midia)
				}
				if midia.Legenda != "É a foto da certidão" || midia.Sha256 == "" {
					t.Fatalf("legenda e conferência: %+v", midia)
				}
			},
		},
		{
			arquivo: "mensagem_botao.json",
			conferir: func(t *testing.T, evento whatsapp.Evento) {
				conferirUmaMensagem(t, evento, "interactive")
				mensagem := evento.Mensagens[0]
				if mensagem.Escolha == nil {
					t.Fatal("o clique tem de vir no evento")
				}
				// O `id` é a chave que **nós** mandamos no menu: é por ele que o fluxo continua.
				if mensagem.Escolha.ID != "horario:terca-18h" || mensagem.Escolha.Rotulo != "Terça, 18h" {
					t.Fatalf("escolha: %+v", mensagem.Escolha)
				}
				if mensagem.Responde != "wamid.MENU" {
					t.Fatalf("responde a: %q", mensagem.Responde)
				}
			},
		},
		{
			arquivo: "mensagem_lista.json",
			conferir: func(t *testing.T, evento whatsapp.Evento) {
				conferirUmaMensagem(t, evento, "interactive")
				escolha := evento.Mensagens[0].Escolha
				if escolha == nil || escolha.ID != "plano:mensal" || escolha.Rotulo != "Plano mensal" {
					t.Fatalf("escolha: %+v", escolha)
				}
			},
		},
		{
			arquivo: "status_entregue.json",
			conferir: func(t *testing.T, evento whatsapp.Evento) {
				if len(evento.Mensagens) != 0 || len(evento.Statuses) != 1 {
					t.Fatalf("status não é mensagem: %+v", evento)
				}
				status := evento.Statuses[0]
				if status.ID != "wamid.NOSSA_MENSAGEM" || status.Status != whatsapp.StatusEntregue {
					t.Fatalf("status: %+v", status)
				}
				if status.Destino != "+5511999999999" {
					t.Fatalf("destino: %q", status.Destino)
				}
				// O id do aceite do envio volta em cada status: é o que casa antes do wamid.
				if status.InternalID != "msg_abc" {
					t.Fatalf("id do aceite: %q", status.InternalID)
				}
			},
		},
		{
			arquivo: "status_falhou.json",
			conferir: func(t *testing.T, evento whatsapp.Evento) {
				if len(evento.Statuses) != 1 {
					t.Fatalf("esperava um status: %+v", evento)
				}
				status := evento.Statuses[0]
				if status.Status != whatsapp.StatusFalhou || status.ErroCodigo != "131026" {
					t.Fatalf("status: %+v", status)
				}
				if status.ErroMensagem != "Message undeliverable" {
					t.Fatalf("mensagem do erro: %q", status.ErroMensagem)
				}
				// Sem o campo — envio de antes do provedor mandá-lo —, casa só pelo wamid.
				if status.InternalID != "" {
					t.Fatalf("sem o campo, sem id do aceite: %q", status.InternalID)
				}
			},
		},
		{
			// A armadilha: a chave do eco não é estável. Aqui ele vem em `message_echoes`.
			arquivo: "eco_message_echoes.json",
			conferir: func(t *testing.T, evento whatsapp.Evento) {
				conferirUmEco(t, evento, "+5511999999999", "Oi, Ana! Sexta temos vaga.")
			},
		},
		{
			// E aqui o **mesmo** eco vem em `messages`. Ler `messages` sem olhar o `to` faria o
			// contato aparecer dizendo o que nós dissemos.
			arquivo: "eco_em_messages.json",
			conferir: func(t *testing.T, evento whatsapp.Evento) {
				conferirUmEco(t, evento, "+5511999999999", "Oi, Ana! Sexta temos vaga.")
			},
		},
		{
			// E o campo do eco tem nome **próprio** na assinatura do webhook (`smb_message_echoes`,
			// runbook A3): aqui ele não vem dentro de `messages`. No campo do eco tudo é eco — a
			// entrega de verdade, com número conectado (#50), confirma qual dos dois o provedor usa.
			arquivo: "eco_no_campo_smb_message_echoes.json",
			conferir: func(t *testing.T, evento whatsapp.Evento) {
				conferirUmEco(t, evento, "+5511999999999", "Oi, Ana! Sexta temos vaga.")
			},
		},
		{
			// Edição: a mensagem que já existe passa a ter o conteúdo **novo** — e ela não vira
			// mensagem, que é o estrago de tratar `messages` sem olhar o `type`.
			arquivo: "mensagem_editada.json",
			conferir: func(t *testing.T, evento whatsapp.Evento) {
				if len(evento.Mensagens) != 0 || len(evento.Ecos) != 0 {
					t.Fatalf("edição não é mensagem nova: %+v", evento)
				}
				if len(evento.Alteracoes) != 1 {
					t.Fatalf("esperava uma alteração: %+v", evento.Alteracoes)
				}
				alteracao := evento.Alteracoes[0]
				if alteracao.Tipo != whatsapp.MensagemEditada || alteracao.Alvo != "wamid.ORIGINAL" {
					t.Fatalf("alteração: %+v", alteracao)
				}
				// O `type` da operação e o do conteúdo novo são coisas diferentes.
				if alteracao.TipoDoConteudo != "image" || alteracao.Midia == nil {
					t.Fatalf("conteúdo novo: %+v", alteracao)
				}
				if alteracao.Midia.Legenda != "Legenda corrigida" {
					t.Fatalf("legenda corrigida: %+v", alteracao.Midia)
				}
			},
		},
		{
			// Exclusão: sem conteúdo novo — não há o que substituir.
			arquivo: "mensagem_excluida.json",
			conferir: func(t *testing.T, evento whatsapp.Evento) {
				alteracao := evento.Alteracoes[0]
				if alteracao.Tipo != whatsapp.MensagemExcluida || alteracao.Alvo != "wamid.ORIGINAL" {
					t.Fatalf("alteração: %+v", alteracao)
				}
				if alteracao.Texto != "" || alteracao.Midia != nil {
					t.Fatalf("exclusão não traz conteúdo: %+v", alteracao)
				}
			},
		},
		{
			// Reação: sinal sobre a mensagem, e não mensagem.
			arquivo: "mensagem_reacao.json",
			conferir: func(t *testing.T, evento whatsapp.Evento) {
				alteracao := evento.Alteracoes[0]
				if alteracao.Tipo != whatsapp.MensagemReagida || alteracao.Alvo != "wamid.NOSSA_MENSAGEM" {
					t.Fatalf("alteração: %+v", alteracao)
				}
				if alteracao.Emoji == "" {
					t.Fatalf("emoji: %q", alteracao.Emoji)
				}
			},
		},
		{
			// O que a Meta não conseguiu nos mandar **entra** como mensagem, sem conteúdo: descartar
			// em silêncio esconde lead real (ADR-016).
			arquivo: "mensagem_nao_suportada.json",
			conferir: func(t *testing.T, evento whatsapp.Evento) {
				conferirUmaMensagem(t, evento, whatsapp.TipoNaoSuportado)
				if len(evento.Alteracoes) != 0 {
					t.Fatalf("`unsupported` não é alteração: %+v", evento.Alteracoes)
				}
				if evento.Mensagens[0].Texto != "" {
					t.Fatalf("sem conteúdo, por definição: %q", evento.Mensagens[0].Texto)
				}
			},
		},
		{
			// O ciclo de vida da conta: a conexão caiu, e o motivo vem só na desconexão.
			arquivo: "account_update_desconectado.json",
			conferir: func(t *testing.T, evento whatsapp.Evento) {
				if len(evento.AccountUpdates) != 1 {
					t.Fatalf("esperava um aviso de conta: %+v", evento)
				}
				aviso := evento.AccountUpdates[0]
				if aviso.Event != "PARTNER_REMOVED" || aviso.Reason != "PRIMARY_INACTIVITY" || aviso.InitiatedBy != "SYSTEM" {
					t.Fatalf("aviso: %+v", aviso)
				}
				if aviso.WABA != "980198427658004" {
					t.Fatalf("o waba é o alvo do registro, não o telefone: %q", aviso.WABA)
				}
				if aviso.When.IsZero() {
					t.Fatal("o aviso tem de trazer o instante da entrada")
				}
				// Aviso de conta não é mensagem.
				if len(evento.Mensagens) != 0 || len(evento.Ecos) != 0 {
					t.Fatalf("conta não é conversa: %+v", evento)
				}
			},
		},
		{
			// A volta: sem `disconnection_info`, porque o motivo é da desconexão.
			arquivo: "account_update_reconectado.json",
			conferir: func(t *testing.T, evento whatsapp.Evento) {
				aviso := evento.AccountUpdates[0]
				if aviso.Event != "ACCOUNT_RECONNECTED" || aviso.Reason != "" || aviso.InitiatedBy != "" {
					t.Fatalf("aviso: %+v", aviso)
				}
			},
		},
		{
			// Entrega agrupada: um campo que não tratamos não pode derrubar o que veio de útil.
			arquivo: "entrega_mista.json",
			conferir: func(t *testing.T, evento whatsapp.Evento) {
				conferirUmaMensagem(t, evento, "text")
				if evento.Mensagens[0].Texto != "Oi!" {
					t.Fatalf("texto: %q", evento.Mensagens[0].Texto)
				}
			},
		},
		{
			arquivo:   "campo_nao_tratado.json",
			queroErro: whatsapp.ErrEventoDesconhecido,
		},
		{
			// Tipo que não modelamos continua sendo mensagem: some em silêncio não pode.
			arquivo: "mensagem_tipo_desconhecido.json",
			conferir: func(t *testing.T, evento whatsapp.Evento) {
				conferirUmaMensagem(t, evento, "location")
				mensagem := evento.Mensagens[0]
				if mensagem.Midia != nil || mensagem.Escolha != nil || mensagem.Texto != "" {
					t.Fatalf("não modelamos o conteúdo de `location`: %+v", mensagem)
				}
				if mensagem.ID != "wamid.LOCAL" {
					t.Fatalf("o id continua sendo do evento: %q", mensagem.ID)
				}
			},
		},
	}

	usados := map[string]bool{}
	for _, caso := range casos {
		usados[caso.arquivo] = true
		t.Run(caso.arquivo, func(t *testing.T) {
			corpo := lerFixture(t, caso.arquivo)
			adaptador := novoPilot(t, "https://exemplo.test")

			evento, err := adaptador.interpretar(corpo, momentoFixo)
			if caso.queroErro != nil {
				if !errors.Is(err, caso.queroErro) {
					t.Fatalf("esperava %v, veio %v", caso.queroErro, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("interpretar: %v", err)
			}
			caso.conferir(t, evento)
		})
	}

	// Fixture que ninguém usa é fixture que ninguém confere: ela fica decorando o diretório.
	if diferenca := fixturesNaoUsadas(t, usados); len(diferenca) > 0 {
		t.Fatalf("fixtures sem caso de teste:\n  %s", strings.Join(diferenca, "\n  "))
	}
}

// O mesmo corpo interpretado duas vezes dá o mesmo evento: é o que permite a ingestão deduplicar
// pelo id sem medo do resultado mudar entre a primeira e a segunda entrega.
func TestInterpretarEhDeterministico(t *testing.T) {
	corpo := lerFixture(t, "mensagem_texto.json")
	adaptador := novoPilot(t, "https://exemplo.test")

	primeiro, err := adaptador.interpretar(corpo, momentoFixo)
	if err != nil {
		t.Fatalf("primeira: %v", err)
	}
	segundo, err := adaptador.interpretar(corpo, momentoFixo)
	if err != nil {
		t.Fatalf("segunda: %v", err)
	}
	if primeiro.Mensagens[0].ID != segundo.Mensagens[0].ID || primeiro.Mensagens[0].Texto != segundo.Mensagens[0].Texto {
		t.Fatalf("duas leituras divergiram: %+v / %+v", primeiro, segundo)
	}
}

func TestCorpoQueNaoEhEnvelope(t *testing.T) {
	adaptador := novoPilot(t, "https://exemplo.test")

	// JSON quebrado é recusa definitiva: repetir não conserta.
	if _, err := adaptador.interpretar([]byte(`{"object":`), momentoFixo); !errors.Is(err, whatsapp.ErrPayloadInvalido) {
		t.Fatalf("esperava payload inválido, veio %v", err)
	}
	// Envelope de outro formato não é inválido: pode ser evento novo, ou número não oficial.
	if _, err := adaptador.interpretar([]byte(`{"event":"message.received","data":{}}`), momentoFixo); !errors.Is(err, whatsapp.ErrEventoDesconhecido) {
		t.Fatalf("esperava evento desconhecido, veio %v", err)
	}
}

// Nenhuma fixture pode ter telefone fora dos exemplos do provedor: é o que impede "amostra real"
// de virar dado de pessoa de verdade no repositório.
//
// O guarda olha **os campos de telefone**, não qualquer número do arquivo: id de conta, id de
// número e carimbo de tempo também são dígitos, e varrer tudo daria falso positivo.
func TestFixturesNaoTemTelefoneForaDoExemplo(t *testing.T) {
	permitidos := map[string]bool{"": true, "5511999999999": true, "5511888888888": true}
	campos := map[string]bool{
		"from": true, "to": true, "wa_id": true, "recipient_id": true, "display_phone_number": true,
	}

	arquivos, err := filepath.Glob(filepath.Join("testdata", "webhook", "*.json"))
	if err != nil {
		t.Fatalf("listar fixtures: %v", err)
	}
	if len(arquivos) == 0 {
		t.Fatal("nenhuma fixture encontrada")
	}
	for _, arquivo := range arquivos {
		dados, err := os.ReadFile(arquivo)
		if err != nil {
			t.Fatalf("ler %s: %v", arquivo, err)
		}
		var conteudo any
		if err := json.Unmarshal(dados, &conteudo); err != nil {
			t.Fatalf("%s não é JSON: %v", filepath.Base(arquivo), err)
		}
		conferirTelefones(t, filepath.Base(arquivo), conteudo, campos, permitidos)
	}
}

func conferirTelefones(t *testing.T, arquivo string, no any, campos, permitidos map[string]bool) {
	t.Helper()
	switch valor := no.(type) {
	case map[string]any:
		for chave, filho := range valor {
			if campos[chave] {
				telefone, _ := filho.(string)
				if !permitidos[telefone] {
					t.Fatalf("%s: %s tem número fora dos exemplos do provedor: %q", arquivo, chave, telefone)
				}
				continue
			}
			conferirTelefones(t, arquivo, filho, campos, permitidos)
		}
	case []any:
		for _, filho := range valor {
			conferirTelefones(t, arquivo, filho, campos, permitidos)
		}
	}
}

func conferirUmaMensagem(t *testing.T, evento whatsapp.Evento, tipo string) {
	t.Helper()
	if len(evento.Mensagens) != 1 {
		t.Fatalf("esperava uma mensagem, veio %d: %+v", len(evento.Mensagens), evento)
	}
	if evento.Mensagens[0].Tipo != tipo {
		t.Fatalf("tipo: %q", evento.Mensagens[0].Tipo)
	}
}

// conferirUmEco cobra o que o eco tem de ser: **uma** saída, com o contato do outro lado pelo
// `to` — e nenhuma mensagem de entrada. Um eco lido como entrada faz o contato aparecer dizendo o
// que nós dissemos.
func conferirUmEco(t *testing.T, evento whatsapp.Evento, telefone, texto string) {
	t.Helper()
	if len(evento.Mensagens) != 0 {
		t.Fatalf("eco não é mensagem do contato: %+v", evento.Mensagens)
	}
	if len(evento.Ecos) != 1 {
		t.Fatalf("esperava um eco, veio %d: %+v", len(evento.Ecos), evento.Ecos)
	}
	eco := evento.Ecos[0]
	if eco.Para.Telefone != telefone {
		t.Fatalf("para quem: %+v", eco.Para)
	}
	if eco.Texto != texto {
		t.Fatalf("texto: %q", eco.Texto)
	}
}

// O identificador do envelope é telefone ou BSUID, e os dois chegam sem aviso: só dígitos é
// número (ADR-002); o BSUID é o que a Meta manda quando esconde o número — e ele **não** pode
// virar um telefone com `+` na frente.
func TestIdentidadeDoIdentificador(t *testing.T) {
	casos := []struct {
		nome  string
		veio  string
		quero whatsapp.Contato
	}{
		{"telefone com ddi", "5511999999999", whatsapp.Contato{Telefone: "+5511999999999"}},
		{"telefone que já veio com o +", "+5511999999999", whatsapp.Contato{Telefone: "+5511999999999"}},
		{"BSUID durável", "BR.13491208655302741918", whatsapp.Contato{BSUID: "BR.13491208655302741918"}},
		{"BSUID no formato @lid", "123456789012345@lid", whatsapp.Contato{BSUID: "123456789012345@lid"}},
		{"vazio", "", whatsapp.Contato{}},
	}
	for _, caso := range casos {
		t.Run(caso.nome, func(t *testing.T) {
			if veio := identidade(caso.veio); veio != caso.quero {
				t.Fatalf("identidade(%q): veio %+v, esperava %+v", caso.veio, veio, caso.quero)
			}
		})
	}
}

func lerFixture(t *testing.T, nome string) []byte {
	t.Helper()
	corpo, err := os.ReadFile(filepath.Join("testdata", "webhook", nome))
	if err != nil {
		t.Fatalf("ler a fixture %s: %v", nome, err)
	}
	return corpo
}

func fixturesNaoUsadas(t *testing.T, usados map[string]bool) []string {
	t.Helper()
	arquivos, err := filepath.Glob(filepath.Join("testdata", "webhook", "*.json"))
	if err != nil {
		t.Fatalf("listar fixtures: %v", err)
	}
	var sobrando []string
	for _, arquivo := range arquivos {
		if !usados[filepath.Base(arquivo)] {
			sobrando = append(sobrando, filepath.Base(arquivo))
		}
	}
	sort.Strings(sobrando)
	return sobrando
}
