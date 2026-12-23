// Package whatsapp é a porta do canal de mensagens.
//
// O domínio fala com esta porta e nunca com o provedor: nenhum pacote de negócio importa um
// adaptador, e há teste que falha se importar. Trocar de canal é trocar o adaptador — a regra
// de negócio não muda, e é para isso que existe `Capabilities`: o domínio pergunta o que o
// canal faz em vez de saber qual provedor está atrás (ADR-017).
//
// Idioma: as operações e o conteúdo de negócio falam português, que é a língua do domínio; o
// que é fato do provedor — `Capabilities`, ids, `wamid`, status — fica em inglês, como manda o
// glossário.
package whatsapp

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// Port é o contrato do canal.
type Port interface {
	// Enviar manda mensagem livre. A chave de idempotência é obrigatória: é ela que impede
	// mensagem repetida quando o envio é tentado de novo.
	Enviar(ctx context.Context, envio Envio) (Comprovante, error)
	// EnviarTemplate manda template aprovado, com as variáveis dele.
	EnviarTemplate(ctx context.Context, envio EnvioTemplate) (Comprovante, error)
	// BaixarMidia traz os bytes da mídia recebida. O link do provedor é conveniência: mídia é
	// nossa, e vai para o nosso armazenamento.
	BaixarMidia(ctx context.Context, mediaID string) (MidiaBaixada, error)
	// JanelaAberta diz se o canal aceita mensagem livre para o destino agora. O provedor é
	// consultado; `ultimaEntrada` é o fallback quando ele não responde.
	JanelaAberta(ctx context.Context, destino Destino, ultimaEntrada time.Time) (Janela, error)
	// Templates lista o catálogo do canal.
	Templates(ctx context.Context) ([]Template, error)
	// Capabilities diz o que esta rota de canal suporta.
	Capabilities(ctx context.Context) (Capabilities, error)
}

// Erros que o domínio trata sem conhecer o provedor.
var (
	ErrMissingIdempotencyKey = errors.New("envio sem chave de idempotência")
	ErrEmptyDestination      = errors.New("envio sem destino")
	ErrEmptyContent          = errors.New("envio sem texto nem mídia")
	ErrCapabilityUnsupported = errors.New("canal não suporta a capacidade")
	ErrMediaTooLarge         = errors.New("mídia acima do limite configurado")
)

// Destino é para quem a mensagem vai: telefone em E.164 ou o BSUID, quando o número não é
// conhecido (ADR-002). O canal aceita os dois na mesma posição.
type Destino struct {
	Telefone string
	BSUID    string
}

// Vazio diz se não há como endereçar o envio.
func (d Destino) Vazio() bool { return d.Telefone == "" && d.BSUID == "" }

// Valor devolve o que o canal recebe: o telefone quando existe, senão o BSUID.
func (d Destino) Valor() string {
	if d.Telefone != "" {
		return d.Telefone
	}
	return d.BSUID
}

// TipoMidia é o tipo de anexo que o canal entende.
type TipoMidia string

const (
	MidiaImagem    TipoMidia = "image"
	MidiaVideo     TipoMidia = "video"
	MidiaDocumento TipoMidia = "document"
	MidiaAudio     TipoMidia = "audio"
	MidiaVoz       TipoMidia = "voice"
)

// Midia é o anexo de um envio. Origem é URL http(s) pública ou data URI base64, que é o que o
// canal aceita; a legenda só vale para imagem, vídeo e documento.
type Midia struct {
	Tipo    TipoMidia
	Origem  string
	Nome    string
	Legenda string
}

// Envio é a mensagem livre, dentro da janela.
type Envio struct {
	Destino             Destino
	ChaveDeIdempotencia string
	Texto               string
	Midia               *Midia
}

// EnvioTemplate é a mensagem fora da janela: template aprovado, com variáveis.
type EnvioTemplate struct {
	Destino             Destino
	ChaveDeIdempotencia string
	Template            string
	Variaveis           map[string]string
}

// Comprovante é o que o canal devolve ao aceitar o envio. O `wamid` **não** vem aqui: chega
// depois, pelo webhook ou pela consulta de status.
type Comprovante struct {
	InternalID    string
	CorrelationID string
	AceitoEm      time.Time
}

// MidiaBaixada são os bytes da mídia, com o tipo e o nome que o provedor informou.
type MidiaBaixada struct {
	Bytes    []byte
	MimeType string
	Nome     string
}

// Tipos de janela que o provedor reporta.
const (
	JanelaMeta24h = "META_24H"
	JanelaNenhuma = "NONE"
)

// Janela é o estado da janela de mensagem livre para um destino. DoProvedor é falso quando o
// estado veio do fallback local — o provedor não respondeu, e a regra de 24h foi aplicada com
// a última mensagem recebida.
type Janela struct {
	Aberta        bool
	Tipo          string
	UltimaEntrada time.Time
	Expira        time.Time
	DoProvedor    bool
}

// DuracaoDaJanela é a janela de mensagem livre da Meta: 24 horas desde a última mensagem recebida.
const DuracaoDaJanela = 24 * time.Hour

// JanelaLocal é o fallback da janela: a regra de 24h aplicada com a última mensagem recebida,
// quando o canal não responde ou não está ligado (ADR-017, regra 5). O `Tipo` fica vazio de
// propósito — ninguém disse se o canal aplica janela. Sem mensagem recebida, não há janela.
func JanelaLocal(ultimaEntrada, agora time.Time) Janela {
	if ultimaEntrada.IsZero() {
		return Janela{}
	}
	expira := ultimaEntrada.Add(DuracaoDaJanela)
	return Janela{
		Aberta:        agora.Before(expira),
		UltimaEntrada: ultimaEntrada,
		Expira:        expira,
	}
}

// As categorias de template da Meta, que decidem o custo (ADR-001).
const (
	CategoriaMarketing    = "MARKETING"
	CategoriaUtilidade    = "UTILITY"
	CategoriaAutenticacao = "AUTHENTICATION"
)

// Template é uma entrada do catálogo do canal.
type Template struct {
	ID        string
	Nome      string
	Categoria string
	// Corpo é o texto aprovado, com as variáveis em `{{nome}}`.
	Corpo      string
	Variaveis  []string
	Origem     string
	StatusMeta string
	IdiomaMeta string
	// Enviavel diz se o canal aceita enviar o template neste número: aprovado e da origem certa.
	Enviavel bool
}

// Preencher devolve o texto aprovado com cada variável no lugar do seu `{{nome}}`. A copy não
// muda: só as variáveis entram (ADR-017, regra 3).
func (t Template) Preencher(variaveis map[string]string) string {
	pares := make([]string, 0, 2*len(t.Variaveis))
	for _, nome := range t.Variaveis {
		if valor, ok := variaveis[nome]; ok {
			pares = append(pares, "{{"+nome+"}}", valor)
		}
	}
	return strings.NewReplacer(pares...).Replace(t.Corpo)
}

// Capabilities é o que a rota de canal suporta.
//
// É o que evita o domínio perguntar "estou em qual provedor?": um canal sem template aprovado,
// ou que não aplica janela, declara isso aqui, e a regra de negócio **pergunta** em vez de
// presumir. A capacidade é da rota; o estado por destino (janela aberta ou fechada, template
// disponível) vem das outras operações.
type Capabilities struct {
	Templates bool
	Janela    bool
	Midia     bool
	Status    bool
}

// ProviderError é a recusa do canal, com o código dele preservado. Traduzir para o nosso
// código é do domínio (catálogo), não do adaptador — aqui só se sabe se vale tentar de novo.
type ProviderError struct {
	Status    int
	Codigo    string
	Mensagem  string
	Transient bool
}

func (e *ProviderError) Error() string {
	return fmt.Sprintf("canal recusou %d %s: %s", e.Status, e.Codigo, e.Mensagem)
}

// Erros do lado de entrada.
var (
	ErrAssinaturaInvalida = errors.New("assinatura da entrega não confere")
	ErrEventoDesconhecido = errors.New("evento não tratado")
	// Payload malformado é recusa definitiva: repetir não conserta. A rota responde `200` com
	// `warn`, e não `5xx`, para não gastar as tentativas do provedor com o que não vai mudar.
	ErrPayloadInvalido = errors.New("payload da entrega inválido")
)

// Processar na requisição, e não depois, é deliberado: guardar o corpo cru para processar mais
// tarde seria guardar conteúdo de mensagem em repouso, que é dado pessoal sem base (ADR-019). O
// que sai da requisição é a **reação** — bot, IA e envio —, porque ela amarra o aceite a
// terceiros.
//
// Recebedor é o lado de entrada do canal: confere a assinatura, interpreta o envelope do
// provedor e devolve o **evento** já no nosso vocabulário. Tanto a assinatura — algoritmo,
// cabeçalho e segredo — quanto o formato do envelope são do adaptador: o domínio nunca vê
// `entry[].changes[]`.
type Recebedor interface {
	Receber(ctx context.Context, cabecalho http.Header, corpo []byte) (Evento, error)
}

// Processador consome o evento interpretado. É o domínio, e a sua responsabilidade é uma só:
// gravar o efeito. "Evento que não tratamos" é decisão do recebedor — por isso o que ele
// devolve é falha de verdade, e a rota responde `5xx` para o provedor repetir.
//
// Duas entregas com a mesma Chave podem chegar (a entrega é "ao menos uma vez"): quem deduplica
// é ele, na mesma transação em que grava o efeito.
type Processador interface {
	Processar(ctx context.Context, evento Evento) error
}
