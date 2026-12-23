package pilot

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rafabene/avantpro-prospecta/apps/api/internal/whatsapp"
)

// provedorFalso é o provedor de mentira: responde o que o teste mandar, na ordem, e guarda o
// que recebeu. A última resposta se repete quando as chamadas passam da lista.
type provedorFalso struct {
	t         *testing.T
	respostas []resposta
	pedidos   []*http.Request
	corpos    []string
}

type resposta struct {
	status int
	corpo  string
}

func (f *provedorFalso) servir(escrita http.ResponseWriter, pedido *http.Request) {
	corpo := ""
	if pedido.Body != nil {
		dados := make([]byte, 0, 4096)
		buf := make([]byte, 1024)
		for {
			n, err := pedido.Body.Read(buf)
			dados = append(dados, buf[:n]...)
			if err != nil {
				break
			}
		}
		corpo = string(dados)
	}
	f.pedidos = append(f.pedidos, pedido)
	f.corpos = append(f.corpos, corpo)

	indice := len(f.pedidos) - 1
	if indice >= len(f.respostas) {
		indice = len(f.respostas) - 1
	}
	escolhida := f.respostas[indice]

	escrita.Header().Set("Content-Type", "application/json")
	escrita.WriteHeader(escolhida.status)
	_, _ = escrita.Write([]byte(escolhida.corpo))
}

func novoProvedorFalso(t *testing.T, respostas ...resposta) (*provedorFalso, string) {
	t.Helper()

	falso := &provedorFalso{t: t, respostas: respostas}
	servidor := httptest.NewServer(http.HandlerFunc(falso.servir))
	t.Cleanup(servidor.Close)
	return falso, servidor.URL
}

var momentoFixo = time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

func novoPilot(t *testing.T, endereco string) *Pilot {
	return novoPilotComSegredos(t, endereco, []string{segredoDoTeste})
}

// novoPilotComSegredos existe para o caso dos dois webhooks: o provedor emite um segredo por
// webhook, e os dois entregam na mesma rota.
func novoPilotComSegredos(t *testing.T, endereco string, segredos []string) *Pilot {
	t.Helper()

	adaptador, err := New(Config{
		BaseURL:        endereco,
		Token:          "ps_de_teste",
		PhoneNumberID:  "1099887766",
		WebhookSecrets: segredos,
		MediaMaxBytes:  64,
		Agora:          func() time.Time { return momentoFixo },
		Dormir:         func(context.Context, time.Duration) error { return nil },
	})
	if err != nil {
		t.Fatalf("montar o adaptador: %v", err)
	}
	return adaptador
}

func TestEnviarMensagemLivre(t *testing.T) {
	falso, endereco := novoProvedorFalso(t, resposta{
		status: http.StatusAccepted,
		corpo:  `{"id":"msg_123","correlationId":"corr_1","status":"QUEUED","createdAt":"2026-12-20T11:59:00Z"}`,
	})
	adaptador := novoPilot(t, endereco)

	comprovante, err := adaptador.Enviar(context.Background(), whatsapp.Envio{
		Destino:             whatsapp.Destino{Telefone: "+5511999998888"},
		ChaveDeIdempotencia: "conv-1:regra:janela",
		Texto:               "Oi! Podemos confirmar a aula?",
	})
	if err != nil {
		t.Fatalf("enviar: %v", err)
	}

	pedido := falso.pedidos[0]
	if pedido.Method != http.MethodPost || pedido.URL.Path != caminhoEnvio {
		t.Fatalf("esperava POST %s, veio %s %s", caminhoEnvio, pedido.Method, pedido.URL.Path)
	}
	if veio := pedido.Header.Get(cabecalhoChave); veio != "ps_de_teste" {
		t.Fatalf("credencial no cabeçalho: %q", veio)
	}
	if veio := pedido.Header.Get(cabecalhoNumero); veio != "1099887766" {
		t.Fatalf("número no cabeçalho: %q", veio)
	}
	if veio := pedido.Header.Get(cabecalhoIdempotencia); veio != "conv-1:regra:janela" {
		t.Fatalf("chave de idempotência: %q", veio)
	}

	var corpo map[string]any
	if err := json.Unmarshal([]byte(falso.corpos[0]), &corpo); err != nil {
		t.Fatalf("corpo do envio: %v", err)
	}
	if corpo["destinationNumber"] != "+5511999998888" {
		t.Fatalf("destino: %v", corpo["destinationNumber"])
	}
	if corpo["text"] != "Oi! Podemos confirmar a aula?" {
		t.Fatalf("texto: %v", corpo["text"])
	}
	// O padrão do provedor é marcar como lida; o nosso é não marcar, para o atendente ver a
	// conversa como nova. `false` precisa viajar, e por isso o campo é ponteiro.
	if lida, existe := corpo["markRead"]; !existe || lida != false {
		t.Fatalf("markRead deveria viajar como false, veio %v (existe: %v)", lida, existe)
	}
	if _, veio := corpo["deliverAt"]; veio {
		t.Fatal("agendamento é nosso: deliverAt não deveria ser enviado")
	}

	if comprovante.InternalID != "msg_123" || comprovante.CorrelationID != "corr_1" {
		t.Fatalf("comprovante: %+v", comprovante)
	}
	if !comprovante.AceitoEm.Equal(time.Date(2026, 12, 20, 11, 59, 0, 0, time.UTC)) {
		t.Fatalf("aceito em: %v", comprovante.AceitoEm)
	}
}

func TestEnviarMidia(t *testing.T) {
	falso, endereco := novoProvedorFalso(t, resposta{status: http.StatusAccepted, corpo: `{"id":"msg_9"}`})
	adaptador := novoPilot(t, endereco)

	_, err := adaptador.Enviar(context.Background(), whatsapp.Envio{
		Destino:             whatsapp.Destino{BSUID: "BR.134912086"},
		ChaveDeIdempotencia: "conv-2:regra",
		Midia: &whatsapp.Midia{
			Tipo:    whatsapp.MidiaImagem,
			Origem:  "https://exemplo.test/foto.jpg",
			Nome:    "foto.jpg",
			Legenda: "A turma de terça",
		},
	})
	if err != nil {
		t.Fatalf("enviar mídia: %v", err)
	}

	var corpo map[string]any
	if err := json.Unmarshal([]byte(falso.corpos[0]), &corpo); err != nil {
		t.Fatalf("corpo: %v", err)
	}
	// Sem telefone, o destino é o BSUID: o canal aceita os dois na mesma posição.
	if corpo["destinationNumber"] != "BR.134912086" {
		t.Fatalf("destino por BSUID: %v", corpo["destinationNumber"])
	}
	if corpo["media"] != "https://exemplo.test/foto.jpg" || corpo["mediaType"] != "image" {
		t.Fatalf("mídia: %v / %v", corpo["media"], corpo["mediaType"])
	}
	if corpo["caption"] != "A turma de terça" || corpo["mediaFilename"] != "foto.jpg" {
		t.Fatalf("legenda e nome: %v / %v", corpo["caption"], corpo["mediaFilename"])
	}
}

func TestEnviarTemplate(t *testing.T) {
	falso, endereco := novoProvedorFalso(t, resposta{status: http.StatusAccepted, corpo: `{"id":"msg_7"}`})
	adaptador := novoPilot(t, endereco)

	_, err := adaptador.EnviarTemplate(context.Background(), whatsapp.EnvioTemplate{
		Destino:             whatsapp.Destino{Telefone: "+5511999998888"},
		ChaveDeIdempotencia: "conv-3:cadencia",
		Template:            "lembrete_aula",
		Variaveis:           map[string]string{"nome": "Ana", "horario": "18h"},
	})
	if err != nil {
		t.Fatalf("enviar template: %v", err)
	}

	var corpo map[string]any
	if err := json.Unmarshal([]byte(falso.corpos[0]), &corpo); err != nil {
		t.Fatalf("corpo: %v", err)
	}
	if corpo["templateId"] != "lembrete_aula" {
		t.Fatalf("template: %v", corpo["templateId"])
	}
	variaveis, ok := corpo["variables"].(map[string]any)
	if !ok || variaveis["nome"] != "Ana" || variaveis["horario"] != "18h" {
		t.Fatalf("variáveis: %v", corpo["variables"])
	}
	if _, veio := corpo["text"]; veio {
		t.Fatal("texto e template são exclusivos: text não deveria ser enviado")
	}
}

// O envio inválido para antes da rede: o provedor não precisa saber do nosso bug, e a chave
// perdida é bug de fluxo.
func TestEnvioInvalidoNaoChamaOProvedor(t *testing.T) {
	casos := []struct {
		nome  string
		envio whatsapp.Envio
		quero error
	}{
		{
			nome:  "sem chave de idempotência",
			envio: whatsapp.Envio{Destino: whatsapp.Destino{Telefone: "+5511999998888"}, Texto: "oi"},
			quero: whatsapp.ErrMissingIdempotencyKey,
		},
		{
			nome:  "sem destino",
			envio: whatsapp.Envio{ChaveDeIdempotencia: "k", Texto: "oi"},
			quero: whatsapp.ErrEmptyDestination,
		},
		{
			nome:  "sem texto nem mídia",
			envio: whatsapp.Envio{Destino: whatsapp.Destino{Telefone: "+5511999998888"}, ChaveDeIdempotencia: "k"},
			quero: whatsapp.ErrEmptyContent,
		},
	}

	for _, caso := range casos {
		t.Run(caso.nome, func(t *testing.T) {
			falso, endereco := novoProvedorFalso(t, resposta{status: http.StatusAccepted, corpo: `{}`})
			adaptador := novoPilot(t, endereco)

			if _, err := adaptador.Enviar(context.Background(), caso.envio); !errors.Is(err, caso.quero) {
				t.Fatalf("esperava %v, veio %v", caso.quero, err)
			}
			if len(falso.pedidos) != 0 {
				t.Fatalf("não deveria chamar o provedor, chamou %d vez(es)", len(falso.pedidos))
			}
		})
	}
}

func TestBaixarMidiaPorBase64(t *testing.T) {
	// "viva a escola" em base64, com o prefixo de data URI que o provedor às vezes manda.
	falso, endereco := novoProvedorFalso(t, resposta{
		status: http.StatusOK,
		corpo:  `{"base64":"data:image/jpeg;base64,dml2YSBhIGVzY29sYQ==","mimeType":"image/jpeg","fileName":"foto.jpg"}`,
	})
	adaptador := novoPilot(t, endereco)

	midia, err := adaptador.BaixarMidia(context.Background(), "media_1")
	if err != nil {
		t.Fatalf("baixar mídia: %v", err)
	}
	if string(midia.Bytes) != "viva a escola" || midia.MimeType != "image/jpeg" || midia.Nome != "foto.jpg" {
		t.Fatalf("mídia: %q / %q / %q", midia.Bytes, midia.MimeType, midia.Nome)
	}
	if veio := falso.pedidos[0].URL.Query().Get("phoneNumberId"); veio != "1099887766" {
		t.Fatalf("consulta de mídia sem o número: %q", veio)
	}
}

func TestBaixarMidiaPorLink(t *testing.T) {
	conteudo := httptest.NewServer(http.HandlerFunc(func(escrita http.ResponseWriter, _ *http.Request) {
		escrita.Header().Set("Content-Type", "image/png")
		_, _ = escrita.Write([]byte("bytes-de-foto"))
	}))
	t.Cleanup(conteudo.Close)

	falso, endereco := novoProvedorFalso(t, resposta{
		status: http.StatusOK,
		corpo:  `{"url":"` + conteudo.URL + `/media/9","mimeType":"","fileName":"foto.png"}`,
	})
	adaptador := novoPilot(t, endereco)

	midia, err := adaptador.BaixarMidia(context.Background(), "media_9")
	if err != nil {
		t.Fatalf("baixar mídia: %v", err)
	}
	if string(midia.Bytes) != "bytes-de-foto" {
		t.Fatalf("bytes: %q", midia.Bytes)
	}
	if midia.MimeType != "image/png" { // veio do Content-Type: o provedor não informou
		t.Fatalf("tipo: %q", midia.MimeType)
	}
	if len(falso.pedidos) != 1 {
		t.Fatalf("o download do link não deveria passar pela API do provedor: %d pedido(s)", len(falso.pedidos))
	}
}

func TestBaixarMidiaAcimaDoLimite(t *testing.T) {
	grande := strings.Repeat("x", 200) // o limite do adaptador no teste é 64 bytes

	conteudo := httptest.NewServer(http.HandlerFunc(func(escrita http.ResponseWriter, _ *http.Request) {
		_, _ = escrita.Write([]byte(grande))
	}))
	t.Cleanup(conteudo.Close)

	_, endereco := novoProvedorFalso(t, resposta{
		status: http.StatusOK,
		corpo:  `{"url":"` + conteudo.URL + `"}`,
	})
	adaptador := novoPilot(t, endereco)

	if _, err := adaptador.BaixarMidia(context.Background(), "media_grande"); !errors.Is(err, whatsapp.ErrMediaTooLarge) {
		t.Fatalf("esperava ErrMediaTooLarge, veio %v", err)
	}
}

func TestJanelaDoProvedor(t *testing.T) {
	_, endereco := novoProvedorFalso(t, resposta{
		status: http.StatusOK,
		corpo: `{"open":true,"windowType":"META_24H","lastInboundAt":"2026-12-20T10:00:00Z",` +
			`"expiresAt":"2026-12-21T10:00:00Z"}`,
	})
	adaptador := novoPilot(t, endereco)

	janela, err := adaptador.JanelaAberta(context.Background(),
		whatsapp.Destino{Telefone: "+5511999998888"}, time.Time{})
	if err != nil {
		t.Fatalf("janela: %v", err)
	}
	if !janela.Aberta || janela.Tipo != whatsapp.JanelaMeta24h || !janela.DoProvedor {
		t.Fatalf("janela: %+v", janela)
	}
	if !janela.Expira.Equal(time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)) {
		t.Fatalf("expira em: %v", janela.Expira)
	}
}

// Quando o provedor não responde, a regra de 24h vale sobre a última mensagem recebida — e a
// janela diz que veio do fallback, para quem lê saber a diferença.
func TestJanelaComFallbackLocal(t *testing.T) {
	casos := []struct {
		nome          string
		ultimaEntrada time.Time
		queroAberta   bool
	}{
		{nome: "mensagem há uma hora", ultimaEntrada: momentoFixo.Add(-1 * time.Hour), queroAberta: true},
		{nome: "mensagem há 25 horas", ultimaEntrada: momentoFixo.Add(-25 * time.Hour), queroAberta: false},
		{nome: "sem mensagem recebida", ultimaEntrada: time.Time{}, queroAberta: false},
	}

	for _, caso := range casos {
		t.Run(caso.nome, func(t *testing.T) {
			_, endereco := novoProvedorFalso(t, resposta{status: http.StatusInternalServerError, corpo: `{"error":"boom"}`})
			adaptador := novoPilot(t, endereco)

			janela, err := adaptador.JanelaAberta(context.Background(),
				whatsapp.Destino{Telefone: "+5511999998888"}, caso.ultimaEntrada)
			if err != nil {
				t.Fatalf("o fallback não é erro: %v", err)
			}
			if janela.Aberta != caso.queroAberta {
				t.Fatalf("aberta: queria %v, veio %v", caso.queroAberta, janela.Aberta)
			}
			if janela.DoProvedor {
				t.Fatal("o fallback não pode se passar por resposta do provedor")
			}
			if janela.Tipo != "" {
				t.Fatalf("o canal não respondeu se aplica janela: %q", janela.Tipo)
			}
		})
	}
}

// Recusa nossa não vira fallback: o silêncio esconderia destino inválido ou credencial errada.
func TestJanelaComRecusaNossaNaoUsaFallback(t *testing.T) {
	_, endereco := novoProvedorFalso(t, resposta{
		status: http.StatusNotFound,
		corpo:  `{"error":"número não encontrado","code":"NUMBER_NOT_FOUND"}`,
	})
	adaptador := novoPilot(t, endereco)

	_, err := adaptador.JanelaAberta(context.Background(),
		whatsapp.Destino{Telefone: "+5511999998888"}, momentoFixo.Add(-1*time.Hour))
	var recusa *whatsapp.ProviderError
	if !errors.As(err, &recusa) || recusa.Codigo != "NUMBER_NOT_FOUND" {
		t.Fatalf("esperava a recusa preservada, veio %v", err)
	}
}

func TestTemplates(t *testing.T) {
	_, endereco := novoProvedorFalso(t, resposta{
		status: http.StatusOK,
		corpo: `[{"id":"tpl_1","name":"boas_vindas","category":"UTILITY","body":"{\"header\":{\"format\":\"TEXT\",\"text\":\"Oi\"},\"body\":{\"text\":\"Olá {{nome}}\"},\"footer\":{\"text\":\"Escola\"}}",` +
			`"variables":["nome"],"source":"META","metaStatus":"APPROVED","metaLanguage":"pt_BR","sendable":true}]`,
	})
	adaptador := novoPilot(t, endereco)

	templates, err := adaptador.Templates(context.Background())
	if err != nil {
		t.Fatalf("templates: %v", err)
	}
	if len(templates) != 1 {
		t.Fatalf("esperava um template, veio %d", len(templates))
	}
	primeiro := templates[0]
	if primeiro.ID != "tpl_1" || primeiro.Nome != "boas_vindas" || primeiro.StatusMeta != "APPROVED" || !primeiro.Enviavel {
		t.Fatalf("template: %+v", primeiro)
	}
	if primeiro.Corpo != "Oi\n\nOlá {{nome}}\n\nEscola" {
		t.Fatalf("o texto aprovado é cabeçalho, corpo e rodapé: %q", primeiro.Corpo)
	}
	if len(primeiro.Variaveis) != 1 || primeiro.Variaveis[0] != "nome" {
		t.Fatalf("variáveis: %v", primeiro.Variaveis)
	}
}

func TestCapabilities(t *testing.T) {
	_, endereco := novoProvedorFalso(t, resposta{status: http.StatusOK, corpo: `{}`})
	adaptador := novoPilot(t, endereco)

	capacidades, err := adaptador.Capabilities(context.Background())
	if err != nil {
		t.Fatalf("capabilities: %v", err)
	}
	if !capacidades.Templates || !capacidades.Janela || !capacidades.Midia || !capacidades.Status {
		t.Fatalf("o Pilot Status suporta os quatro: %+v", capacidades)
	}
}

func TestRepeteFalhaTransitoriaDoProvedor(t *testing.T) {
	falso, endereco := novoProvedorFalso(t,
		resposta{status: http.StatusInternalServerError, corpo: `{"error":"instável"}`},
		resposta{status: http.StatusAccepted, corpo: `{"id":"msg_ok"}`},
	)
	adaptador := novoPilot(t, endereco)

	comprovante, err := adaptador.Enviar(context.Background(), whatsapp.Envio{
		Destino:             whatsapp.Destino{Telefone: "+5511999998888"},
		ChaveDeIdempotencia: "k",
		Texto:               "oi",
	})
	if err != nil {
		t.Fatalf("deveria ter repetido e vencido: %v", err)
	}
	if len(falso.pedidos) != 2 {
		t.Fatalf("esperava duas chamadas, veio %d", len(falso.pedidos))
	}
	if comprovante.InternalID != "msg_ok" {
		t.Fatalf("comprovante: %+v", comprovante)
	}
	// A mesma chave nas duas tentativas: repetir não pode duplicar mensagem.
	if primeira, segunda := falso.pedidos[0].Header.Get(cabecalhoIdempotencia), falso.pedidos[1].Header.Get(cabecalhoIdempotencia); primeira != "k" || segunda != "k" {
		t.Fatalf("chave de idempotência mudou entre tentativas: %q / %q", primeira, segunda)
	}
}

// O que não se repete: recusa nossa e cota do plano. Insistir nelas gasta tentativa e não muda
// a resposta.
func TestNaoRepeteOQueNaoValeRepetir(t *testing.T) {
	casos := []struct {
		nome   string
		status int
		corpo  string
	}{
		{nome: "recusa nossa", status: http.StatusForbidden, corpo: `{"error":"sem permissão","code":"PERMISSION_DENIED"}`},
		{nome: "cota de mensagens do plano", status: http.StatusTooManyRequests, corpo: `{"error":"Plan message quota exhausted","reason":"Plan limit reached (500 messages)"}`},
		{nome: "conflito de verdade", status: http.StatusConflict, corpo: `{"error":"chave reusada","code":"IDEMPOTENCY_KEY_REUSED"}`},
	}

	for _, caso := range casos {
		t.Run(caso.nome, func(t *testing.T) {
			falso, endereco := novoProvedorFalso(t, resposta{status: caso.status, corpo: caso.corpo})
			adaptador := novoPilot(t, endereco)

			_, err := adaptador.Enviar(context.Background(), whatsapp.Envio{
				Destino:             whatsapp.Destino{Telefone: "+5511999998888"},
				ChaveDeIdempotencia: "k",
				Texto:               "oi",
			})
			var recusa *whatsapp.ProviderError
			if !errors.As(err, &recusa) || recusa.Transient {
				t.Fatalf("esperava recusa definitiva, veio %v", err)
			}
			if len(falso.pedidos) != 1 {
				t.Fatalf("não deveria repetir: %d chamada(s)", len(falso.pedidos))
			}
		})
	}
}

// O 409 do provedor que pede repetir "em um instante" com a mesma chave.
func TestRepeteChaveEmUso(t *testing.T) {
	falso, endereco := novoProvedorFalso(t,
		resposta{status: http.StatusConflict, corpo: `{"error":"chave em uso","code":"IDEMPOTENCY_KEY_IN_USE"}`},
		resposta{status: http.StatusAccepted, corpo: `{"id":"msg_depois"}`},
	)
	adaptador := novoPilot(t, endereco)

	if _, err := adaptador.Enviar(context.Background(), whatsapp.Envio{
		Destino:             whatsapp.Destino{Telefone: "+5511999998888"},
		ChaveDeIdempotencia: "k",
		Texto:               "oi",
	}); err != nil {
		t.Fatalf("deveria repetir: %v", err)
	}
	if len(falso.pedidos) != 2 {
		t.Fatalf("esperava duas chamadas, veio %d", len(falso.pedidos))
	}
}

func TestTransitorio(t *testing.T) {
	casos := []struct {
		nome   string
		status int
		codigo string
		quero  bool
	}{
		{"503 do provedor: nada foi enviado, repetir é seguro", http.StatusServiceUnavailable, "", true},
		{"500: falha dele", http.StatusInternalServerError, "", true},
		{"429: é cota do plano, não taxa", http.StatusTooManyRequests, "", false},
		{"409 com chave em uso: repetir em um instante", http.StatusConflict, "IDEMPOTENCY_KEY_IN_USE", true},
		{"409 de outro motivo: conflito de verdade", http.StatusConflict, "NUMBER_BLOCKED", false},
		{"422: recusa de conteúdo", http.StatusUnprocessableEntity, "BILLING_SUSPENDED", false},
		{"400: corpo inválido", http.StatusBadRequest, "INVALID_BODY", false},
	}

	for _, caso := range casos {
		t.Run(caso.nome, func(t *testing.T) {
			if veio := transitorio(caso.status, caso.codigo); veio != caso.quero {
				t.Fatalf("transitorio(%d, %q): queria %v, veio %v", caso.status, caso.codigo, caso.quero, veio)
			}
		})
	}
}

func TestNewRecusaConfigIncompleta(t *testing.T) {
	casos := []struct {
		nome string
		cfg  Config
	}{
		{"sem credencial", Config{BaseURL: "https://exemplo.test", PhoneNumberID: "1"}},
		{"sem número", Config{BaseURL: "https://exemplo.test", Token: "t"}},
	}
	for _, caso := range casos {
		t.Run(caso.nome, func(t *testing.T) {
			if _, err := New(caso.cfg); err == nil {
				t.Fatal("configuração incompleta deveria falhar na montagem")
			}
		})
	}
}

func TestTextoDoTemplateEmTextoPuro(t *testing.T) {
	if got := textoDoTemplate("Olá {{nome}}"); got != "Olá {{nome}}" {
		t.Fatalf("o body que não é JSON fica como veio: %q", got)
	}
}
