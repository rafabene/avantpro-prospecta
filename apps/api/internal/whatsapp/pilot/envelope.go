package pilot

import (
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/rafabene/avantpro-prospecta/apps/api/internal/whatsapp"
)

// Em número oficial o provedor entrega o **envelope nativo da Meta**, byte a byte: campos em
// snake_case, `entry[].changes[]`, e o `field` dizendo o que mudou. Este arquivo é o único lugar
// que conhece esse formato — o domínio nunca vê `entry[].changes[]` (ADR-017).
//
// Duas armadilhas que a doc do provedor documenta e que custam caro:
//
//  1. **O eco do que nós enviamos não tem chave estável**: chega ora em `message_echoes`, ora em
//     `messages`. Um parser que lê só uma das duas perde metade dos ecos — e, pior, um eco lido
//     como `messages` vira "mensagem do contato", com o nosso próprio texto.
//  2. **A Meta agrupa entrega**: uma entrega pode trazer várias mensagens, vários status e até
//     campos diferentes. Ler só o primeiro item de cada lista perde o resto.
const campoMensagens = "messages"

// O eco da coexistência tem campo **próprio** na assinatura do webhook (runbook, A3), e a amostra
// da doc do provedor o mostra dentro de `messages`. Os dois nomes valem — e no campo do eco
// **tudo** é eco, mesmo sem o `to`, que é a única pista no outro caso.
const campoEcos = "smb_message_echoes"

// `account_update` fala do ciclo de vida da conta do número, e não de mensagem: a conexão caiu
// ou voltou (ADR-016).
const campoConta = "account_update"

type envelope struct {
	Object string        `json:"object"`
	Entry  []entradaMeta `json:"entry"`
}

type entradaMeta struct {
	ID      string          `json:"id"`
	Time    int64           `json:"time"`
	Changes []mudancaDaMeta `json:"changes"`
}

type mudancaDaMeta struct {
	Field string      `json:"field"`
	Value valorDaMeta `json:"value"`
}

type valorDaMeta struct {
	MessagingProduct string           `json:"messaging_product"`
	Metadata         metadadosDaMeta  `json:"metadata"`
	Contacts         []contatoDaMeta  `json:"contacts"`
	Messages         []mensagemDaMeta `json:"messages"`
	MessageEchoes    []mensagemDaMeta `json:"message_echoes"`
	Statuses         []statusDaMeta   `json:"statuses"`
	// `account_update`: o `event` sempre vem; o `disconnection_info` só vem na desconexão.
	Event             string `json:"event"`
	DisconnectionInfo struct {
		Reason      string `json:"reason"`
		InitiatedBy string `json:"initiated_by"`
	} `json:"disconnection_info"`
	WabaInfo struct {
		WabaID string `json:"waba_id"`
	} `json:"waba_info"`
}

type metadadosDaMeta struct {
	DisplayPhoneNumber string `json:"display_phone_number"`
	PhoneNumberID      string `json:"phone_number_id"`
}

type contatoDaMeta struct {
	Profile struct {
		Name string `json:"name"`
	} `json:"profile"`
	WaID   string `json:"wa_id"`
	UserID string `json:"user_id"`
	BSUID  string `json:"bsuid"`
}

// conteudoDaMeta é o miolo de uma mensagem — o `type` e o objeto do tipo. Ele aparece duas vezes:
// na mensagem, e dentro de `edit.message`, que é o conteúdo **novo** de uma edição.
type conteudoDaMeta struct {
	Type string `json:"type"`
	Text struct {
		Body string `json:"body"`
	} `json:"text"`
	Image    midiaDaMeta `json:"image"`
	Video    midiaDaMeta `json:"video"`
	Audio    midiaDaMeta `json:"audio"`
	Document midiaDaMeta `json:"document"`
	Sticker  midiaDaMeta `json:"sticker"`
	Button   struct {
		Text    string `json:"text"`
		Payload string `json:"payload"`
	} `json:"button"`
	Interactive struct {
		Type        string `json:"type"`
		ButtonReply struct {
			ID    string `json:"id"`
			Title string `json:"title"`
		} `json:"button_reply"`
		ListReply struct {
			ID    string `json:"id"`
			Title string `json:"title"`
		} `json:"list_reply"`
	} `json:"interactive"`
	Context struct {
		ID string `json:"id"`
	} `json:"context"`
	// `errors[]` vem na entrega que a Meta não conseguiu nos mandar (`unsupported`).
	Errors []struct {
		Code  int    `json:"code"`
		Title string `json:"title"`
	} `json:"errors"`
}

type mensagemDaMeta struct {
	conteudoDaMeta
	From      string `json:"from"`
	To        string `json:"to"`
	ID        string `json:"id"`
	Timestamp string `json:"timestamp"`

	// A operação sobre mensagem que já existe: a Meta diz qual, e a edição traz o conteúdo novo.
	Edit struct {
		OriginalMessageID string         `json:"original_message_id"`
		Message           conteudoDaMeta `json:"message"`
	} `json:"edit"`
	Revoke struct {
		OriginalMessageID string `json:"original_message_id"`
	} `json:"revoke"`
	Reaction struct {
		MessageID string `json:"message_id"`
		Emoji     string `json:"emoji"`
	} `json:"reaction"`
	Unsupported struct {
		Type string `json:"type"`
	} `json:"unsupported"`
}

type midiaDaMeta struct {
	ID       string `json:"id"`
	MimeType string `json:"mime_type"`
	Caption  string `json:"caption"`
	Filename string `json:"filename"`
	Sha256   string `json:"sha256"`
}

type statusDaMeta struct {
	ID          string `json:"id"`
	Status      string `json:"status"`
	Timestamp   string `json:"timestamp"`
	RecipientID string `json:"recipient_id"`
	// BizOpaqueCallbackData é o `id` do aceite do envio, que o provedor manda à Meta e ela
	// devolve em cada status.
	BizOpaqueCallbackData string `json:"biz_opaque_callback_data"`
	Errors                []struct {
		Code  int    `json:"code"`
		Title string `json:"title"`
	} `json:"errors"`
}

// interpretar transforma o envelope no evento do domínio.
func (p *Pilot) interpretar(corpo []byte, recebidoEm time.Time) (whatsapp.Evento, error) {
	var env envelope
	if err := json.Unmarshal(corpo, &env); err != nil {
		// Corpo que não é JSON não é entrega nossa: recusa definitiva, e não `5xx` — repetir não
		// conserta payload malformado.
		return whatsapp.Evento{}, whatsapp.ErrPayloadInvalido
	}
	if env.Object != "whatsapp_business_account" {
		// Envelope de outro formato: número não oficial manda evento próprio, e evento novo da
		// Meta pode chegar sem aviso. Não tratado, e **não** inválido.
		return whatsapp.Evento{}, whatsapp.ErrEventoDesconhecido
	}

	evento := whatsapp.Evento{RecebidoEm: recebidoEm}
	for _, entrada := range env.Entry {
		for _, mudanca := range entrada.Changes {
			if mudanca.Field == campoConta {
				if aviso, ok := atualizacaoDaConta(mudanca.Value, instanteDaEntrada(entrada.Time, recebidoEm)); ok {
					evento.AccountUpdates = append(evento.AccountUpdates, aviso)
				}
				continue
			}
			if mudanca.Field != campoMensagens && mudanca.Field != campoEcos {
				// Campo que não tratamos (status de template, conta): o que interessa é o que
				// **esta** entrega trouxe de útil, e o resto fica registrado.
				p.cfg.Logger.Info("entrega do canal com campo não tratado", "field", mudanca.Field)
				continue
			}
			p.interpretarMensagens(mudanca.Value, recebidoEm, mudanca.Field == campoEcos, &evento)
		}
	}
	if evento.Vazio() {
		return whatsapp.Evento{}, whatsapp.ErrEventoDesconhecido
	}
	return evento, nil
}

func (p *Pilot) interpretarMensagens(valor valorDaMeta, recebidoEm time.Time, campoDoEco bool, evento *whatsapp.Evento) {
	// O eco é mensagem que **saiu** do número, então ele tem destino (`to`) — a de entrada não
	// tem. A chave não é estável, e por isso olhamos as duas listas: um eco lido como entrada faz
	// o contato aparecer dizendo o que nós dissemos. Do outro lado é o atendente, no app.
	for _, eco := range valor.MessageEchoes {
		evento.Ecos = append(evento.Ecos, ecoDoNumero(eco, valor.Contacts, recebidoEm))
	}
	for _, bruta := range valor.Messages {
		// Edição, exclusão e reação não são mensagem nova — e chegam pelos dois caminhos, do
		// contato e do app no eco.
		if alteracao, eh := alteracaoDaMensagem(bruta, instanteDaMeta(bruta.Timestamp, recebidoEm)); eh {
			evento.Alteracoes = append(evento.Alteracoes, alteracao)
			continue
		}
		if bruta.Type == whatsapp.TipoNaoSuportado {
			// A Meta não entregou o conteúdo, e o `unsupported.type` diz o que era. Descartar em
			// silêncio esconde lead real (ADR-016): a mensagem entra sem conteúdo, e o log diz o
			// que não soubemos ler.
			p.cfg.Logger.Warn("mensagem não suportada pelo canal",
				"unsupported_type", bruta.Unsupported.Type, "error_code", codigoDoErro(bruta.conteudoDaMeta))
		}
		if campoDoEco || ehEco(bruta, valor.Metadata.DisplayPhoneNumber) {
			evento.Ecos = append(evento.Ecos, ecoDoNumero(bruta, valor.Contacts, recebidoEm))
			continue
		}
		evento.Mensagens = append(evento.Mensagens, mensagemRecebida(bruta, valor.Contacts, recebidoEm))
	}
	for _, bruto := range valor.Statuses {
		evento.Statuses = append(evento.Statuses, statusDeEnvio(bruto, recebidoEm))
	}
}

// atualizacaoDaConta lê o `account_update`. O `event` sempre vem; o motivo e quem iniciou vêm no
// `disconnection_info`, que só a desconexão carrega.
func atualizacaoDaConta(valor valorDaMeta, quando time.Time) (whatsapp.AccountUpdate, bool) {
	if valor.Event == "" {
		return whatsapp.AccountUpdate{}, false
	}
	return whatsapp.AccountUpdate{
		Event:       valor.Event,
		Reason:      valor.DisconnectionInfo.Reason,
		InitiatedBy: valor.DisconnectionInfo.InitiatedBy,
		WABA:        valor.WabaInfo.WabaID,
		When:        quando,
	}, true
}

// instanteDaEntrada lê o `time` da entrada, em segundos desde a época.
func instanteDaEntrada(segundos int64, padrao time.Time) time.Time {
	if segundos <= 0 {
		return padrao
	}
	return time.Unix(segundos, 0).UTC()
}

// ehEco diz se a mensagem é nossa: a de entrada não tem `to`, e a nossa tem — ou vem do próprio
// número que o envelope declara.
func ehEco(mensagem mensagemDaMeta, nossoNumero string) bool {
	if mensagem.To != "" {
		return true
	}
	return nossoNumero != "" && mensagem.From == nossoNumero
}

// ecoDoNumero monta o eco: quem enviou fomos nós, e o contato do outro lado é o `to`. O miolo é
// o mesmo da mensagem recebida, porque o envelope é o mesmo.
func ecoDoNumero(bruta mensagemDaMeta, contatos []contatoDaMeta, recebidoEm time.Time) whatsapp.Eco {
	eco := whatsapp.Eco{
		ID:        bruta.ID,
		Para:      contatoDe(bruta.To, contatos),
		EnviadaEm: instanteDaMeta(bruta.Timestamp, recebidoEm),
		Tipo:      bruta.Type,
		Texto:     bruta.Text.Body,
		Responde:  bruta.Context.ID,
	}
	if midia := midiaRecebida(bruta.conteudoDaMeta); midia != nil {
		eco.Midia = midia
	}
	return eco
}

// alteracaoDaMensagem lê uma operação sobre mensagem que já existe. A edição e a exclusão chegam
// **também** pelo eco do app — mesmos `type`, mesmo `original_message_id` —, então a leitura é a
// mesma nas duas direções.
func alteracaoDaMensagem(bruta mensagemDaMeta, quando time.Time) (whatsapp.AlteracaoDeMensagem, bool) {
	switch bruta.Type {
	case whatsapp.MensagemEditada:
		alteracao := whatsapp.AlteracaoDeMensagem{
			Alvo: bruta.Edit.OriginalMessageID, Tipo: bruta.Type, Quando: quando,
		}
		alteracao.TipoDoConteudo = bruta.Edit.Message.Type
		alteracao.Texto = bruta.Edit.Message.Text.Body
		if midia := midiaRecebida(bruta.Edit.Message); midia != nil {
			alteracao.Midia = midia
		}
		return alteracao, true
	case whatsapp.MensagemExcluida:
		return whatsapp.AlteracaoDeMensagem{
			Alvo: bruta.Revoke.OriginalMessageID, Tipo: bruta.Type, Quando: quando,
		}, true
	case whatsapp.MensagemReagida:
		return whatsapp.AlteracaoDeMensagem{
			Alvo: bruta.Reaction.MessageID, Tipo: bruta.Type, Emoji: bruta.Reaction.Emoji,
			Quando: quando,
		}, true
	default:
		return whatsapp.AlteracaoDeMensagem{}, false
	}
}

// codigoDoErro é o primeiro código de `errors[]`, quando a entrega traz algum.
func codigoDoErro(conteudo conteudoDaMeta) string {
	if len(conteudo.Errors) == 0 {
		return ""
	}
	return strconv.Itoa(conteudo.Errors[0].Code)
}

func mensagemRecebida(bruta mensagemDaMeta, contatos []contatoDaMeta, recebidoEm time.Time) whatsapp.MensagemRecebida {
	mensagem := whatsapp.MensagemRecebida{
		ID:         bruta.ID,
		De:         contatoDe(bruta.From, contatos),
		RecebidaEm: instanteDaMeta(bruta.Timestamp, recebidoEm),
		Tipo:       bruta.Type,
		Texto:      bruta.Text.Body,
		Responde:   bruta.Context.ID,
	}

	if midia := midiaRecebida(bruta.conteudoDaMeta); midia != nil {
		mensagem.Midia = midia
	}
	if escolha := escolhaDoContato(bruta.conteudoDaMeta); escolha != nil {
		mensagem.Escolha = escolha
	}
	return mensagem
}

// contatoDe monta a identidade do contato a partir do identificador do envelope:
// telefone ou BSUID, mais o nome e o BSUID da lista de contatos, quando ela vem.
func contatoDe(identificador string, contatos []contatoDaMeta) whatsapp.Contato {
	quem := identidade(identificador)
	for _, contato := range contatos {
		if contato.WaID != identificador && contato.WaID != "" {
			continue
		}
		quem.Nome = contato.Profile.Name
		if contato.BSUID != "" {
			quem.BSUID = contato.BSUID
		} else if contato.UserID != "" {
			quem.BSUID = contato.UserID
		}
		break
	}
	return quem
}

// identidade reconhece o que veio no lugar do telefone: só dígitos é número — a Meta manda sem o
// `+`, e o identificador do projeto é E.164 (ADR-002); o resto é BSUID, que é como a Meta
// identifica quem esconde o número (o `userId` durável, ou o `<id>@lid` da doc do provedor).
func identidade(valor string) whatsapp.Contato {
	semMais := strings.TrimPrefix(valor, "+")
	switch {
	case valor == "":
		return whatsapp.Contato{}
	case soDigitos(semMais):
		return whatsapp.Contato{Telefone: "+" + semMais}
	default:
		return whatsapp.Contato{BSUID: valor}
	}
}

func soDigitos(valor string) bool {
	for _, digito := range valor {
		if digito < '0' || digito > '9' {
			return false
		}
	}
	return true
}

// midiaRecebida devolve o anexo da mensagem, seja qual for o tipo. O tipo vem do `type` da
// mensagem, e é o mesmo nome que o canal usa para enviar.
func midiaRecebida(conteudo conteudoDaMeta) *whatsapp.MidiaRecebida {
	var anexo midiaDaMeta
	switch conteudo.Type {
	case "image":
		anexo = conteudo.Image
	case "video":
		anexo = conteudo.Video
	case "audio":
		anexo = conteudo.Audio
	case "document":
		anexo = conteudo.Document
	case "sticker":
		anexo = conteudo.Sticker
	default:
		return nil
	}
	if anexo.ID == "" {
		return nil
	}
	return &whatsapp.MidiaRecebida{
		ID:       anexo.ID,
		Tipo:     whatsapp.TipoMidia(conteudo.Type),
		MimeType: anexo.MimeType,
		Nome:     anexo.Filename,
		Legenda:  anexo.Caption,
		Sha256:   anexo.Sha256,
	}
}

// escolhaDoContato lê o clique em botão ou em linha de lista. O `id` é a chave que **nós**
// mandamos no menu, e é por ele que o fluxo continua — o rótulo é o que a pessoa viu.
func escolhaDoContato(conteudo conteudoDaMeta) *whatsapp.Escolha {
	switch conteudo.Type {
	case "interactive":
		if conteudo.Interactive.ButtonReply.ID != "" {
			return &whatsapp.Escolha{
				ID:     conteudo.Interactive.ButtonReply.ID,
				Rotulo: conteudo.Interactive.ButtonReply.Title,
			}
		}
		if conteudo.Interactive.ListReply.ID != "" {
			return &whatsapp.Escolha{
				ID:     conteudo.Interactive.ListReply.ID,
				Rotulo: conteudo.Interactive.ListReply.Title,
			}
		}
	case "button":
		if conteudo.Button.Payload != "" || conteudo.Button.Text != "" {
			return &whatsapp.Escolha{ID: conteudo.Button.Payload, Rotulo: conteudo.Button.Text}
		}
	}
	return nil
}

func statusDeEnvio(bruto statusDaMeta, recebidoEm time.Time) whatsapp.StatusDeEnvio {
	status := whatsapp.StatusDeEnvio{
		ID:         bruto.ID,
		InternalID: bruto.BizOpaqueCallbackData,
		Status:     bruto.Status,
		Destino:    e164(bruto.RecipientID),
		Quando:     instanteDaMeta(bruto.Timestamp, recebidoEm),
	}
	if len(bruto.Errors) > 0 {
		status.ErroCodigo = strconv.Itoa(bruto.Errors[0].Code)
		status.ErroMensagem = bruto.Errors[0].Title
	}
	return status
}

// e164 põe o `+` que a Meta não manda: o identificador do projeto é E.164 (ADR-002).
func e164(telefone string) string {
	if telefone == "" || strings.HasPrefix(telefone, "+") {
		return telefone
	}
	return "+" + telefone
}

// instanteDaMeta lê o `timestamp` em segundos; sem ele, vale o instante da entrega.
func instanteDaMeta(segundos string, padrao time.Time) time.Time {
	if segundos == "" {
		return padrao
	}
	n, err := strconv.ParseInt(segundos, 10, 64)
	if err != nil || n == 0 {
		return padrao
	}
	return time.Unix(n, 0).UTC()
}
