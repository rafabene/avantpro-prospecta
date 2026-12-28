// Package pilot é o adaptador do canal para o provedor Pilot Status (HTTP e webhook).
//
// É o único lugar que conhece o provedor: caminho, cabeçalho, corpo e código de erro dele
// ficam aqui. O resto do sistema importa apenas `internal/whatsapp`, a porta — e há teste que
// falha se algum pacote importar este (ADR-017).
//
// O contrato vem do OpenAPI do provedor (docs.pilotstatus.com.br/openapi.json): envio em
// `POST /v1/messages/send`, janela em `GET /v1/service-window`, catálogo em `GET /v1/templates`
// e mídia em `GET /v1/media/{mediaId}`. Mídia é copiada para o nosso armazenamento: o link do
// provedor é conveniência, e foto de criança não depende de URL de terceiro (ADR-017, regra 2).
package pilot

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/rafabene/avantpro-prospecta/apps/api/internal/whatsapp"
)

// Caminhos, cabeçalhos e limites do provedor ficam em um lugar só: é o que muda quando o
// contrato dele mudar de versão.
const (
	caminhoEnvio     = "/v1/messages/send"
	caminhoJanela    = "/v1/service-window"
	caminhoTemplates = "/v1/templates"
	caminhoMidia     = "/v1/media/"

	cabecalhoChave        = "x-api-key"
	cabecalhoNumero       = "x-whatsapp-number-id"
	cabecalhoIdempotencia = "Idempotency-Key"

	// Teto de leitura das respostas de controle: nenhuma delas é grande, e resposta enorme é
	// sintoma, não conteúdo.
	limiteResposta = 1 << 20
	// Teto da espera entre tentativas.
	esperaMaxima = 30 * time.Second

	// Endereço do provedor: é dele, e por isso mora no adaptador — não é configuração do
	// produto. `Config.BaseURL` existe para o teste apontar para um servidor falso.

	// O provedor recusa envio sem `markRead` explícito quando o número marca como lido por
	// padrão. Mandamos `false`: o atendente precisa ver a conversa como nova (ADR-017).
	marcarComoLida = false
)

// Config é o que o adaptador precisa para falar com o provedor. Vem da configuração validada
// (WA_*) e do relógio injetável do teste.
type Config struct {
	BaseURL       string
	Token         string
	PhoneNumberID string
	// WebhookSecrets são os segredos dos webhooks que entregam na nossa rota — um por webhook.
	WebhookSecrets []string
	Timeout        time.Duration
	MediaMaxBytes  int64
	Tentativas     int
	Espera         time.Duration
	Logger         *slog.Logger
	Agora          func() time.Time
	Dormir         func(ctx context.Context, d time.Duration) error
}

// Pilot fala com o provedor.
type Pilot struct {
	cfg  Config
	http *http.Client
}

// New monta o adaptador. Sem endereço, credencial ou número não há o que falar: falhar aqui é
// melhor que descobrir no primeiro envio.
func New(cfg Config) (*Pilot, error) {
	if cfg.BaseURL == "" {
		// Sem default no código: o endereço do provedor vem da configuração (ADR-022), e um
		// endereço embutido aqui seria a segunda fonte da verdade dele.
		return nil, errors.New("pilot: endereço do provedor é obrigatório")
	}
	if cfg.Token == "" {
		return nil, errors.New("pilot: credencial do provedor é obrigatória")
	}
	if cfg.PhoneNumberID == "" {
		return nil, errors.New("pilot: id do número no provedor é obrigatório")
	}
	if len(cfg.WebhookSecrets) == 0 {
		return nil, errors.New("pilot: segredo do webhook é obrigatório")
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 10 * time.Second
	}
	if cfg.Tentativas <= 0 {
		cfg.Tentativas = 3
	}
	if cfg.Espera <= 0 {
		cfg.Espera = 500 * time.Millisecond
	}
	if cfg.MediaMaxBytes <= 0 {
		cfg.MediaMaxBytes = 10 << 20
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.New(slog.DiscardHandler)
	}
	if cfg.Agora == nil {
		cfg.Agora = time.Now
	}
	if cfg.Dormir == nil {
		cfg.Dormir = dormir
	}

	return &Pilot{cfg: cfg, http: &http.Client{Timeout: cfg.Timeout}}, nil
}

// Capabilities diz o que esta rota de canal suporta. O Pilot Status oferece os quatro: catálogo
// de templates, janela de mensagem livre, mídia hospedada e status de entrega. O que varia por
// número é **estado**, não capacidade — e vem das outras operações (`windowType` da janela, por
// exemplo).
func (p *Pilot) Capabilities(context.Context) (whatsapp.Capabilities, error) {
	return whatsapp.Capabilities{Templates: true, Janela: true, Midia: true, Status: true}, nil
}

// Enviar manda mensagem livre para o destino.
func (p *Pilot) Enviar(ctx context.Context, envio whatsapp.Envio) (whatsapp.Comprovante, error) {
	if envio.ChaveDeIdempotencia == "" {
		return whatsapp.Comprovante{}, whatsapp.ErrMissingIdempotencyKey
	}
	if envio.Destino.Vazio() {
		return whatsapp.Comprovante{}, whatsapp.ErrEmptyDestination
	}
	if envio.Texto == "" && envio.Midia == nil {
		return whatsapp.Comprovante{}, whatsapp.ErrEmptyContent
	}

	corpo := corpoEnvio{
		DestinationNumber: envio.Destino.Valor(),
		Text:              envio.Texto,
	}
	p.marcarLida(&corpo)
	if envio.Midia != nil {
		corpo.Media = envio.Midia.Origem
		corpo.MediaType = string(envio.Midia.Tipo)
		corpo.MediaFilename = envio.Midia.Nome
		corpo.Caption = envio.Midia.Legenda
	}
	return p.enviar(ctx, envio.ChaveDeIdempotencia, corpo)
}

// EnviarTemplate manda template aprovado, com as variáveis dele.
func (p *Pilot) EnviarTemplate(ctx context.Context, envio whatsapp.EnvioTemplate) (whatsapp.Comprovante, error) {
	if envio.ChaveDeIdempotencia == "" {
		return whatsapp.Comprovante{}, whatsapp.ErrMissingIdempotencyKey
	}
	if envio.Destino.Vazio() {
		return whatsapp.Comprovante{}, whatsapp.ErrEmptyDestination
	}
	if envio.Template == "" {
		return whatsapp.Comprovante{}, fmt.Errorf("envio de template sem template")
	}

	corpo := corpoEnvio{
		DestinationNumber: envio.Destino.Valor(),
		TemplateID:        envio.Template,
		Variables:         envio.Variaveis,
	}
	p.marcarLida(&corpo)
	return p.enviar(ctx, envio.ChaveDeIdempotencia, corpo)
}

// Templates lista o catálogo do canal.
func (p *Pilot) Templates(ctx context.Context) ([]whatsapp.Template, error) {
	dados, _, err := p.fazer(ctx, func() (*http.Request, error) {
		return p.pedido(ctx, http.MethodGet, p.endereco(caminhoTemplates, nil), nil)
	})
	if err != nil {
		return nil, err
	}

	var resposta []respostaTemplate
	if err := json.Unmarshal(dados, &resposta); err != nil {
		return nil, fmt.Errorf("catálogo de templates inesperado: %w", err)
	}
	templates := make([]whatsapp.Template, 0, len(resposta))
	for _, t := range resposta {
		templates = append(templates, whatsapp.Template{
			ID:         t.ID,
			Nome:       t.Name,
			Categoria:  t.Category,
			Corpo:      textoDoTemplate(t.Body),
			Variaveis:  t.Variables,
			Origem:     t.Source,
			StatusMeta: t.MetaStatus,
			IdiomaMeta: t.MetaLanguage,
			Enviavel:   t.Sendable,
		})
	}
	return templates, nil
}

// JanelaAberta consulta o provedor e, quando ele não responde, cai na regra local de 24h sobre
// a última mensagem recebida (ADR-017, regra 5).
func (p *Pilot) JanelaAberta(ctx context.Context, destino whatsapp.Destino, ultimaEntrada time.Time) (whatsapp.Janela, error) {
	if destino.Vazio() {
		return whatsapp.Janela{}, whatsapp.ErrEmptyDestination
	}

	consulta := url.Values{"destinationNumber": {destino.Valor()}}
	dados, _, err := p.fazer(ctx, func() (*http.Request, error) {
		return p.pedido(ctx, http.MethodGet, p.endereco(caminhoJanela, consulta), nil)
	})
	if err != nil {
		// Recusa nossa — destino inválido, credencial, permissão — não vira fallback: o silêncio
		// esconderia o problema. Falha do provedor, sim: o domínio segue com a regra local.
		var recusa *whatsapp.ProviderError
		if errors.As(err, &recusa) && !recusa.Transient {
			return whatsapp.Janela{}, err
		}
		p.cfg.Logger.WarnContext(ctx, "janela: provedor não respondeu, aplicando a regra local",
			"erro", err)
		return whatsapp.JanelaLocal(ultimaEntrada, p.cfg.Agora()), nil
	}

	var resposta respostaJanela
	if err := json.Unmarshal(dados, &resposta); err != nil {
		return whatsapp.Janela{}, fmt.Errorf("janela inesperada do provedor: %w", err)
	}
	return whatsapp.Janela{
		Aberta:        resposta.Open,
		Tipo:          resposta.WindowType,
		UltimaEntrada: instante(resposta.LastInboundAt),
		Expira:        instante(resposta.ExpiresAt),
		DoProvedor:    true,
	}, nil
}

// BaixarMidia traz os bytes da mídia recebida: o provedor devolve base64 ou um link
// re-hospedado, e os dois viram bytes nossos.
func (p *Pilot) BaixarMidia(ctx context.Context, mediaID string) (whatsapp.MidiaBaixada, error) {
	if mediaID == "" {
		return whatsapp.MidiaBaixada{}, errors.New("baixar mídia: id vazio")
	}

	consulta := url.Values{"phoneNumberId": {p.cfg.PhoneNumberID}}
	dados, _, err := p.fazer(ctx, func() (*http.Request, error) {
		return p.pedido(ctx, http.MethodGet, p.endereco(caminhoMidia+url.PathEscape(mediaID), consulta), nil)
	})
	if err != nil {
		return whatsapp.MidiaBaixada{}, err
	}

	var resposta respostaMidia
	if err := json.Unmarshal(dados, &resposta); err != nil {
		return whatsapp.MidiaBaixada{}, fmt.Errorf("mídia inesperada do provedor: %w", err)
	}
	if resposta.Base64 != "" {
		bytes, err := decodificarBase64(resposta.Base64)
		if err != nil {
			return whatsapp.MidiaBaixada{}, fmt.Errorf("base64 da mídia %s: %w", mediaID, err)
		}
		if int64(len(bytes)) > p.cfg.MediaMaxBytes {
			return whatsapp.MidiaBaixada{}, whatsapp.ErrMediaTooLarge
		}
		return whatsapp.MidiaBaixada{Bytes: bytes, MimeType: resposta.MimeType, Nome: resposta.FileName}, nil
	}
	if resposta.URL == "" {
		return whatsapp.MidiaBaixada{}, fmt.Errorf("mídia %s sem url nem base64", mediaID)
	}
	return p.baixar(ctx, resposta.URL, resposta.MimeType, resposta.FileName)
}

// enviar é o caminho comum do envio livre e do envio de template: mesma rota, mesma chave de
// idempotência, mesma leitura de resposta.
func (p *Pilot) enviar(ctx context.Context, chave string, corpo corpoEnvio) (whatsapp.Comprovante, error) {
	corpoJSON, err := json.Marshal(corpo)
	if err != nil {
		return whatsapp.Comprovante{}, fmt.Errorf("montar o corpo do envio: %w", err)
	}

	dados, _, err := p.fazer(ctx, func() (*http.Request, error) {
		pedido, err := p.pedido(ctx, http.MethodPost, p.endereco(caminhoEnvio, nil), bytes.NewReader(corpoJSON))
		if err != nil {
			return nil, err
		}
		pedido.Header.Set("Content-Type", "application/json")
		pedido.Header.Set(cabecalhoIdempotencia, chave)
		return pedido, nil
	})
	if err != nil {
		return whatsapp.Comprovante{}, err
	}

	var resposta respostaEnvio
	if err := json.Unmarshal(dados, &resposta); err != nil {
		return whatsapp.Comprovante{}, fmt.Errorf("resposta de envio inesperada: %w", err)
	}
	aceito := p.cfg.Agora()
	if quando := instante(resposta.CreatedAt); !quando.IsZero() {
		aceito = quando
	}
	return whatsapp.Comprovante{
		InternalID:    resposta.ID,
		CorrelationID: resposta.CorrelationID,
		AceitoEm:      aceito,
	}, nil
}

// baixar copia os bytes do link re-hospedado, sem credencial: o link é do provedor e pode ser
// CDN. O limite de tamanho é o da configuração (`MEDIA_MAX_BYTES`).
func (p *Pilot) baixar(ctx context.Context, endereco, mime, nome string) (whatsapp.MidiaBaixada, error) {
	pedido, err := http.NewRequestWithContext(ctx, http.MethodGet, endereco, nil)
	if err != nil {
		return whatsapp.MidiaBaixada{}, fmt.Errorf("pedido de download da mídia: %w", err)
	}
	resposta, err := p.http.Do(pedido)
	if err != nil {
		return whatsapp.MidiaBaixada{}, fmt.Errorf("download da mídia: %w", err)
	}
	defer resposta.Body.Close()
	if resposta.StatusCode/100 != 2 {
		return whatsapp.MidiaBaixada{}, fmt.Errorf("download da mídia: %d", resposta.StatusCode)
	}

	// Um byte a mais que o limite: se vier, é porque passou dele.
	bytes, err := io.ReadAll(io.LimitReader(resposta.Body, p.cfg.MediaMaxBytes+1))
	if err != nil {
		return whatsapp.MidiaBaixada{}, fmt.Errorf("ler a mídia: %w", err)
	}
	if int64(len(bytes)) > p.cfg.MediaMaxBytes {
		return whatsapp.MidiaBaixada{}, whatsapp.ErrMediaTooLarge
	}
	if mime == "" {
		mime = resposta.Header.Get("Content-Type")
	}
	return whatsapp.MidiaBaixada{Bytes: bytes, MimeType: mime, Nome: nome}, nil
}

// fazer executa a chamada e repete só o que vale repetir: falha transitória do provedor ou de
// rede, até o número de tentativas configurado, com espera exponencial e jitter. O envio tem
// chave de idempotência, então repetir não duplica mensagem.
func (p *Pilot) fazer(ctx context.Context, montar func() (*http.Request, error)) ([]byte, int, error) {
	var ultimo error

	for tentativa := 1; tentativa <= p.cfg.Tentativas; tentativa++ {
		if tentativa > 1 {
			if err := p.cfg.Dormir(ctx, p.espera(tentativa)); err != nil {
				return nil, 0, err
			}
			p.cfg.Logger.WarnContext(ctx, "repetindo chamada ao canal",
				"tentativa", tentativa, "erro", ultimo)
		}

		pedido, err := montar()
		if err != nil {
			return nil, 0, err
		}
		resposta, err := p.http.Do(pedido)
		if err != nil {
			if ctx.Err() != nil {
				return nil, 0, err
			}
			ultimo = fmt.Errorf("chamada ao canal: %w", err)
			continue
		}
		dados, err := io.ReadAll(io.LimitReader(resposta.Body, limiteResposta))
		resposta.Body.Close()
		if err != nil {
			ultimo = fmt.Errorf("ler a resposta do canal: %w", err)
			continue
		}
		if resposta.StatusCode/100 == 2 {
			return dados, resposta.StatusCode, nil
		}

		recusa := recusaDoProvedor(resposta.StatusCode, dados)
		if !recusa.Transient {
			return dados, resposta.StatusCode, recusa
		}
		ultimo = recusa
	}

	return nil, 0, ultimo
}

// pedido monta a chamada com as duas credenciais que o provedor espera: a chave da API e o
// número que a chamada afeta. A chave pode ter escopo de número ou de workspace; com o número
// no cabeçalho, os dois casos funcionam.
func (p *Pilot) pedido(ctx context.Context, metodo, endereco string, corpo io.Reader) (*http.Request, error) {
	pedido, err := http.NewRequestWithContext(ctx, metodo, endereco, corpo)
	if err != nil {
		return nil, fmt.Errorf("montar pedido %s %s: %w", metodo, endereco, err)
	}
	pedido.Header.Set(cabecalhoChave, p.cfg.Token)
	pedido.Header.Set(cabecalhoNumero, p.cfg.PhoneNumberID)
	return pedido, nil
}

func (p *Pilot) endereco(caminho string, consulta url.Values) string {
	endereco := strings.TrimSuffix(p.cfg.BaseURL, "/") + caminho
	if len(consulta) > 0 {
		endereco += "?" + consulta.Encode()
	}
	return endereco
}

// marcarLida fixa o `markRead` no corpo: `false` como ponteiro, porque o campo com `omitempty`
// não viajaria sendo `false` — e o padrão do provedor é marcar como lida.
func (p *Pilot) marcarLida(corpo *corpoEnvio) {
	lida := marcarComoLida
	corpo.MarkRead = &lida
}

// espera é o backoff entre tentativas: exponencial, com jitter — sem o jitter, quem falhou
// junto volta junto.
func (p *Pilot) espera(tentativa int) time.Duration {
	base := p.cfg.Espera
	for i := 2; i < tentativa; i++ {
		base *= 2
		if base >= esperaMaxima {
			return esperaMaxima
		}
	}
	return time.Duration(float64(base) * (0.75 + rand.Float64()*0.5))
}

// recusaDoProvedor traduz a resposta de erro dele: o código é preservado, e a tradução para o
// nosso catálogo é do domínio. O que se decide aqui é só se vale repetir.
func recusaDoProvedor(status int, corpo []byte) *whatsapp.ProviderError {
	var resposta respostaErro
	_ = json.Unmarshal(corpo, &resposta)

	mensagem := resposta.Error
	if mensagem == "" {
		mensagem = http.StatusText(status)
	}
	if resposta.Reason != "" && resposta.Reason != mensagem {
		mensagem += ": " + resposta.Reason
	}
	return &whatsapp.ProviderError{
		Status:    status,
		Codigo:    resposta.Code,
		Mensagem:  mensagem,
		Transient: transitorio(status, resposta.Code),
	}
}

// transitorio diz o que vale repetir, pelo contrato do provedor:
//
//   - `503` dele é "a loja de idempotência caiu e **nada** foi enviado" — repetir com a mesma
//     chave é seguro;
//   - `429` dele é **cota de mensagens do plano**, não taxa de requisição: repetir hoje não
//     resolve, e insistir só consome tentativa;
//   - `409 IDEMPOTENCY_KEY_IN_USE` pede repetir "em um instante" com a mesma chave; os outros
//     `409` são conflito de verdade;
//   - `5xx` é falha dele;
//   - o resto é recusa nossa: repetir não muda a resposta.
func transitorio(status int, codigo string) bool {
	switch {
	case status == http.StatusConflict:
		return codigo == "IDEMPOTENCY_KEY_IN_USE"
	case status == http.StatusTooManyRequests:
		return false
	case status >= 500:
		return true
	default:
		return false
	}
}

func instante(valor string) time.Time {
	if valor == "" {
		return time.Time{}
	}
	quando, err := time.Parse(time.RFC3339, valor)
	if err != nil {
		return time.Time{}
	}
	return quando
}

// decodificarBase64 aceita os dois formatos que o provedor usa: base64 puro e data URI.
func decodificarBase64(valor string) ([]byte, error) {
	if i := strings.Index(valor, ";base64,"); i >= 0 {
		valor = valor[i+len(";base64,"):]
	}
	return base64.StdEncoding.DecodeString(valor)
}

func dormir(ctx context.Context, d time.Duration) error {
	temporizador := time.NewTimer(d)
	defer temporizador.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-temporizador.C:
		return nil
	}
}

// corpoEnvio é o corpo de `POST /v1/messages/send`: o mesmo para mensagem livre e para
// template, com o que não se usa omitido. `deliverAt`/`deliverUntil` nunca são enviados — o
// agendamento é nosso (ADR-017, regra 4) — e `marketingOptions` também não.
type corpoEnvio struct {
	DestinationNumber string            `json:"destinationNumber"`
	Text              string            `json:"text,omitempty"`
	TemplateID        string            `json:"templateId,omitempty"`
	Variables         map[string]string `json:"variables,omitempty"`
	Media             string            `json:"media,omitempty"`
	MediaType         string            `json:"mediaType,omitempty"`
	MediaFilename     string            `json:"mediaFilename,omitempty"`
	Caption           string            `json:"caption,omitempty"`
	MarkRead          *bool             `json:"markRead,omitempty"`
}

type respostaEnvio struct {
	ID            string `json:"id"`
	CorrelationID string `json:"correlationId"`
	CreatedAt     string `json:"createdAt"`
}

type respostaJanela struct {
	Open          bool   `json:"open"`
	WindowType    string `json:"windowType"`
	LastInboundAt string `json:"lastInboundAt"`
	ExpiresAt     string `json:"expiresAt"`
}

type respostaMidia struct {
	URL      string `json:"url"`
	Base64   string `json:"base64"`
	MimeType string `json:"mimeType"`
	FileName string `json:"fileName"`
}

type respostaTemplate struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Category     string   `json:"category"`
	Body         string   `json:"body"`
	Variables    []string `json:"variables"`
	Source       string   `json:"source"`
	MetaStatus   string   `json:"metaStatus"`
	MetaLanguage string   `json:"metaLanguage"`
	Sendable     bool     `json:"sendable"`
}

// corpoDoTemplate é o template guardado no provedor, que vem como JSON dentro de `body`. Só os
// textos interessam: botão e mídia de cabeçalho não entram na thread.
type corpoDoTemplate struct {
	Header struct {
		Text string `json:"text"`
	} `json:"header"`
	Body struct {
		Text string `json:"text"`
	} `json:"body"`
	Footer struct {
		Text string `json:"text"`
	} `json:"footer"`
}

// textoDoTemplate junta cabeçalho, corpo e rodapé do template, com as variáveis em `{{nome}}`.
// O `body` que não é JSON fica como veio: é texto puro, que o provedor também aceita.
func textoDoTemplate(body string) string {
	var corpo corpoDoTemplate
	if err := json.Unmarshal([]byte(body), &corpo); err != nil {
		return body
	}
	partes := make([]string, 0, 3)
	for _, texto := range []string{corpo.Header.Text, corpo.Body.Text, corpo.Footer.Text} {
		if strings.TrimSpace(texto) != "" {
			partes = append(partes, texto)
		}
	}
	return strings.Join(partes, "\n\n")
}

// respostaErro é a recusa do provedor: `code` quando ele tem um, `reason` no 429 de cota.
type respostaErro struct {
	Error  string `json:"error"`
	Code   string `json:"code"`
	Reason string `json:"reason"`
}
