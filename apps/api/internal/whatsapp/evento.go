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
	// Ecos são as mensagens que saíram do número pelo app e voltaram pelo webhook: na
	// coexistência, é o atendente respondendo no celular (ADR-016).
	Ecos []Eco
	// AccountUpdates são os avisos de ciclo de vida da conta do número (`account_update`): o
	// canal caiu, ou voltou.
	AccountUpdates []AccountUpdate
	// Alteracoes são operações sobre mensagens que **já estão** na thread: edição, exclusão e
	// reação. Não são mensagem nova (ADR-016).
	Alteracoes []AlteracaoDeMensagem
	Statuses   []StatusDeEnvio
}

// Vazio diz se a entrega não trouxe nada que o produto trate.
func (e Evento) Vazio() bool {
	return len(e.Mensagens) == 0 && len(e.Ecos) == 0 && len(e.AccountUpdates) == 0 &&
		len(e.Alteracoes) == 0 && len(e.Statuses) == 0
}

// Contato é quem está do outro lado da conversa: de quem a mensagem veio, ou para quem ela foi.
type Contato struct {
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
	De         Contato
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

// Origem de uma mensagem que saiu do nosso lado. A distinção é de negócio, e não de direção: o
// eco do **app** é gente respondendo, e põe a conversa sob posse humana (ADR-005); o que sai pela
// nossa **API** é a nossa própria voz, e não muda dono.
const (
	OrigemApp = "app"
	OrigemAPI = "api"
)

// Eco é uma mensagem que saiu do número e voltou pelo webhook: na coexistência, o que o
// atendente respondeu no WhatsApp Business app (`smb_message_echoes`, ADR-016). Entra na thread
// como saída **humana** — e nunca como mensagem do contato, senão o contato apareceria dizendo o
// que nós dissemos.
type Eco struct {
	// ID é o `wamid` da mensagem que saiu: a chave da dedupe, como na recebida.
	ID   string
	Para Contato
	// EnviadaEm é o relógio de quem enviou, e não o da entrega.
	EnviadaEm time.Time
	Tipo      string
	Texto     string
	Midia     *MidiaRecebida
	// Responde é o `wamid` da mensagem que esta responde, quando ela cita uma.
	Responde string
}

// O que a Meta manda no `type` de uma operação sobre mensagem que já existe. Edição e exclusão
// só existem na coexistência, e o prazo é dela (15 minutos e 2 dias, respectivamente); a reação
// removida chega como o mesmo objeto **sem** `emoji`.
const (
	MensagemEditada  = "edit"
	MensagemExcluida = "revoke"
	MensagemReagida  = "reaction"
)

// TipoNaoSuportado é a entrega que a Meta não conseguiu nos mandar: o conteúdo não vem, e o
// `unsupported.type` diz o que era. Descartar em silêncio esconde lead real (ADR-016), então ela
// entra como mensagem — sem conteúdo — e o log diz o que não soubemos ler.
const TipoNaoSuportado = "unsupported"

// AlteracaoDeMensagem é uma operação sobre a mensagem que já está na thread. Lida como mensagem
// nova, ela viraria uma linha vazia no lugar do que o usuário corrigiu — que é o estrago que a
// edição e a exclusão existem para evitar (ADR-016).
type AlteracaoDeMensagem struct {
	// Alvo é o `wamid` da mensagem que já existe: a edição e a exclusão apontam para ela por
	// `original_message_id`; a reação, por `message_id`.
	Alvo string
	// Tipo é o `type` que a Meta mandou — um dos três acima: a **operação**.
	Tipo string
	// TipoDoConteudo é o `type` do conteúdo novo, e é ele que a mensagem passa a ter depois da
	// edição (`text`, `image`, …) — a operação e o conteúdo são coisas diferentes.
	TipoDoConteudo string
	// Texto e Midia são o conteúdo **novo** da edição.
	Texto string
	Midia *MidiaRecebida
	// Emoji da reação; vazio quando ela foi removida.
	Emoji string
	// Quando é o relógio de quem alterou.
	Quando time.Time
}

// Estados da conexão do canal. "Canal" e "conexão" não estão no vocabulário do negócio, então o
// identificador é de mecanismo — em inglês (ADR-021, `standards/glossario.md`).
const (
	ChannelConnected    = "connected"
	ChannelDisconnected = "disconnected"
)

// AccountUpdate é o que o `account_update` da Meta conta: a conta do número mudou de estado. O
// `Event` diz o que aconteceu (`PARTNER_REMOVED`, `PARTNER_ADDED`, `ACCOUNT_RECONNECTED`, …) e o
// `Reason` diz **por quê** — e só vem na desconexão, no `disconnection_info`: sem ele,
// `PRIMARY_INACTIVITY` (volta quando abrirem o app) e `ACCOUNT_DISCONNECTED` (acabou) ficam
// iguais, que é o erro que o runbook manda evitar.
type AccountUpdate struct {
	Event       string
	Reason      string
	InitiatedBy string
	// WABA é o `waba_info.waba_id`: é o alvo do registro, e **não** o telefone — a auditoria
	// não guarda telefone (ADR-019).
	WABA string
	When time.Time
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
	ID string
	// InternalID é o id que o canal devolveu no aceite do envio, quando a entrega o traz: é o
	// que casa a entrega com a mensagem antes de o `wamid` ser conhecido.
	InternalID string
	Status     string
	Destino    string
	Quando     time.Time
	// Código e mensagem do erro, quando o estado é `failed` — é o que a tradução do catálogo usa.
	ErroCodigo   string
	ErroMensagem string
}
