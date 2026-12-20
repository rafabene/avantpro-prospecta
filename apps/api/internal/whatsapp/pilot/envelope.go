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

type mensagemDaMeta struct {
	From      string `json:"from"`
	To        string `json:"to"`
	ID        string `json:"id"`
	Timestamp string `json:"timestamp"`
	Type      string `json:"type"`
	Text      struct {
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
	Errors      []struct {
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
			if mudanca.Field != campoMensagens {
				// Campo que não tratamos (status de template, conta, eco de coexistência): o que
				// interessa é o que **esta** entrega trouxe de útil, e o resto fica registrado.
				p.cfg.Logger.Info("entrega do canal com campo não tratado", "field", mudanca.Field)
				continue
			}
			p.interpretarMensagens(mudanca.Value, recebidoEm, &evento)
		}
	}
	if evento.Vazio() {
		return whatsapp.Evento{}, whatsapp.ErrEventoDesconhecido
	}
	return evento, nil
}

func (p *Pilot) interpretarMensagens(valor valorDaMeta, recebidoEm time.Time, evento *whatsapp.Evento) {
	// Eco é mensagem que **nós** enviamos: nunca pode virar mensagem de entrada, ou o contato
	// aparece dizendo o que nós dissemos. A chave não é estável, então olhamos as duas.
	for _, eco := range valor.MessageEchoes {
		p.cfg.Logger.Info("eco do nosso próprio envio: a coexistência ainda não é tratada", "id", eco.ID)
	}
	for _, bruta := range valor.Messages {
		if ehEco(bruta, valor.Metadata.DisplayPhoneNumber) {
			p.cfg.Logger.Info("eco do nosso próprio envio: a coexistência ainda não é tratada", "id", bruta.ID)
			continue
		}
		evento.Mensagens = append(evento.Mensagens, mensagemRecebida(bruta, valor.Contacts, recebidoEm))
	}
	for _, bruto := range valor.Statuses {
		evento.Statuses = append(evento.Statuses, statusDeEnvio(bruto, recebidoEm))
	}
}

// ehEco diz se a mensagem é nossa: a de entrada não tem `to`, e a nossa tem — ou vem do próprio
// número que o envelope declara.
func ehEco(mensagem mensagemDaMeta, nossoNumero string) bool {
	if mensagem.To != "" {
		return true
	}
	return nossoNumero != "" && mensagem.From == nossoNumero
}

func mensagemRecebida(bruta mensagemDaMeta, contatos []contatoDaMeta, recebidoEm time.Time) whatsapp.MensagemRecebida {
	mensagem := whatsapp.MensagemRecebida{
		ID:         bruta.ID,
		De:         deQuem(bruta.From, contatos),
		RecebidaEm: instanteDaMeta(bruta.Timestamp, recebidoEm),
		Tipo:       bruta.Type,
		Texto:      bruta.Text.Body,
		Responde:   bruta.Context.ID,
	}

	if midia := midiaRecebida(bruta); midia != nil {
		mensagem.Midia = midia
	}
	if escolha := escolhaDoContato(bruta); escolha != nil {
		mensagem.Escolha = escolha
	}
	return mensagem
}

// deQuem monta a identidade do contato: telefone em E.164 **com o `+`** (a Meta manda só os
// dígitos), o BSUID quando vem, e o nome do perfil.
func deQuem(telefone string, contatos []contatoDaMeta) whatsapp.De {
	quem := whatsapp.De{Telefone: e164(telefone)}
	for _, contato := range contatos {
		if contato.WaID != telefone && contato.WaID != "" {
			continue
		}
		quem.Nome = contato.Profile.Name
		if contato.BSUID != "" {
			quem.BSUID = contato.BSUID
		} else {
			quem.BSUID = contato.UserID
		}
		break
	}
	return quem
}

// midiaRecebida devolve o anexo da mensagem, seja qual for o tipo. O tipo vem do `type` da
// mensagem, e é o mesmo nome que o canal usa para enviar.
func midiaRecebida(bruta mensagemDaMeta) *whatsapp.MidiaRecebida {
	var anexo midiaDaMeta
	switch bruta.Type {
	case "image":
		anexo = bruta.Image
	case "video":
		anexo = bruta.Video
	case "audio":
		anexo = bruta.Audio
	case "document":
		anexo = bruta.Document
	case "sticker":
		anexo = bruta.Sticker
	default:
		return nil
	}
	if anexo.ID == "" {
		return nil
	}
	return &whatsapp.MidiaRecebida{
		ID:       anexo.ID,
		Tipo:     whatsapp.TipoMidia(bruta.Type),
		MimeType: anexo.MimeType,
		Nome:     anexo.Filename,
		Legenda:  anexo.Caption,
		Sha256:   anexo.Sha256,
	}
}

// escolhaDoContato lê o clique em botão ou em linha de lista. O `id` é a chave que **nós**
// mandamos no menu, e é por ele que o fluxo continua — o rótulo é o que a pessoa viu.
func escolhaDoContato(bruta mensagemDaMeta) *whatsapp.Escolha {
	switch bruta.Type {
	case "interactive":
		if bruta.Interactive.ButtonReply.ID != "" {
			return &whatsapp.Escolha{
				ID:     bruta.Interactive.ButtonReply.ID,
				Rotulo: bruta.Interactive.ButtonReply.Title,
			}
		}
		if bruta.Interactive.ListReply.ID != "" {
			return &whatsapp.Escolha{
				ID:     bruta.Interactive.ListReply.ID,
				Rotulo: bruta.Interactive.ListReply.Title,
			}
		}
	case "button":
		if bruta.Button.Payload != "" || bruta.Button.Text != "" {
			return &whatsapp.Escolha{ID: bruta.Button.Payload, Rotulo: bruta.Button.Text}
		}
	}
	return nil
}

func statusDeEnvio(bruto statusDaMeta, recebidoEm time.Time) whatsapp.StatusDeEnvio {
	status := whatsapp.StatusDeEnvio{
		ID:      bruto.ID,
		Status:  bruto.Status,
		Destino: e164(bruto.RecipientID),
		Quando:  instanteDaMeta(bruto.Timestamp, recebidoEm),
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
