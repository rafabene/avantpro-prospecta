package whatsapp

import "time"

// O lado de entrada do canal, no nosso vocabulário.
//
// O domínio nunca vê `entry[].changes[]`: o adaptador interpreta o envelope do provedor e
// entrega isto. Um evento pode trazer **várias** mensagens e **vários** status — a Meta agrupa
// entrega — por isso são listas, e não um item.

// Evento é uma entrega já interpretada.
type Evento struct {
	// Chave identifica a entrega, para a dedupe do "ao menos uma vez".
	Chave      string
	RecebidoEm time.Time
	Mensagens  []MensagemRecebida
	Statuses   []StatusDeEnvio
}

// Vazio diz se a entrega não trouxe nada que o produto trate.
func (e Evento) Vazio() bool { return len(e.Mensagens) == 0 && len(e.Statuses) == 0 }

// De quem veio a mensagem.
type De struct {
	// Telefone em E.164 **com** o `+`. Vazio quando o WhatsApp esconde o número e o provedor
	// ainda não o conhece — aí o que identifica é o BSUID (ADR-002).
	Telefone string
	BSUID    string
	// Nome que o contato usa no WhatsApp, quando o provedor manda.
	Nome string
}

// MensagemRecebida é uma mensagem que chegou de quem conversa com o número.
type MensagemRecebida struct {
	// ID é o `wamid` da Meta: a chave natural da dedupe da ingestão.
	ID         string
	De         De
	RecebidaEm time.Time
	// Tipo é o tipo que o provedor mandou (`text`, `image`, `interactive`, …). Fica aqui mesmo
	// quando não modelamos o conteúdo: mensagem que não sabemos ler continua sendo mensagem, e
	// some em silêncio não pode.
	Tipo string

	Texto   string
	Midia   *MidiaRecebida
	Escolha *Escolha

	// Responde é o `wamid` da mensagem que esta responde, quando ela cita uma.
	Responde string
}

// MidiaRecebida é o anexo que chegou. Os bytes não vêm no evento: quem baixa é `BaixarMidia`,
// porque mídia é nossa e não pode depender de link de terceiro (ADR-017, regra 2).
type MidiaRecebida struct {
	ID       string
	Tipo     TipoMidia
	MimeType string
	Nome     string
	Legenda  string
	// Sha256 é o que o provedor informa, para conferir o que for baixado.
	Sha256 string
}

// Escolha é o clique em botão ou em linha de lista — o `id` é a chave que **nós** mandamos no
// menu, e é por ele que o fluxo continua.
type Escolha struct {
	ID     string
	Rotulo string
}

// Estados de entrega, na ordem em que caminham.
const (
	StatusEnviado   = "sent"
	StatusEntregue  = "delivered"
	StatusLido      = "read"
	StatusFalhou    = "failed"
	StatusCancelado = "canceled"
)

// StatusDeEnvio é a mudança de estado de uma mensagem **nossa**.
type StatusDeEnvio struct {
	// ID é o `wamid` da mensagem nossa.
	ID      string
	Status  string
	Destino string
	Quando  time.Time
	// Código e mensagem do erro, quando o estado é `failed` — é o que a tradução do catálogo usa.
	ErroCodigo   string
	ErroMensagem string
}
