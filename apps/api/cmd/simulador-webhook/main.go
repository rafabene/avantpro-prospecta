// Comando de desenvolvimento e de homologação: entrega ao webhook os envelopes do provedor, assinados
// como ele assina, a partir das fixtures do parser.
//
// As fixtures são as **mesmas** que provam o parser (`internal/whatsapp/pilot/testdata/webhook`): um
// payload novo do provedor entra lá uma vez, e vale para o teste e para cá.
//
// Produção é recusada pelo **destino**, e não pelo ambiente de quem roda: só passam a própria máquina
// e os hosts de homologação declarados em `hostsDeHomologacao`.
package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/joho/godotenv"

	"github.com/rafabene/avantpro-prospecta/apps/api/internal/config"
)

const (
	diretorioDasFixtures = "internal/whatsapp/pilot/testdata/webhook"
	caminhoDoWebhook     = "/webhooks/whatsapp"
)

// hostsDeHomologacao são os únicos destinos fora da própria máquina. A lista mora no código, e não em
// variável, porque uma variável aceitaria o endereço de produção por engano. Está vazia enquanto o
// ambiente não existe: o host entra aqui quando a homologação for criada.
var hostsDeHomologacao = []string{}

func main() {
	_ = godotenv.Load("../../.env")
	_ = godotenv.Load(".env")

	fixture := flag.String("fixture", "", "nome da fixture, sem .json (vazio = todas)")
	base := flag.String("url", "", "endereço da API (vazio = a local, na porta do ambiente)")
	exata := flag.Bool("exata", false, "envia o arquivo como está, com o id e o horário originais")
	flag.Parse()

	if err := executar(*base, *fixture, *exata); err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		os.Exit(1)
	}
}

func executar(base, fixture string, exata bool) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if len(cfg.WebhookSecrets) == 0 {
		return errors.New("WA_HMAC_SECRETS está vazia: o simulador assina com o segredo do ambiente, e a rota do webhook só existe com o canal ligado (WA_PROVIDER)")
	}
	if base == "" {
		base = "http://localhost:" + cfg.Port
	}
	destino, err := destinoPermitido(base, hostsDeHomologacao)
	if err != nil {
		return err
	}
	arquivos, err := escolherFixtures(diretorioDasFixtures, fixture)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	s := simulador{destino: destino, segredo: cfg.WebhookSecrets[0], exata: exata, agora: time.Now}
	fmt.Printf("destino: %s\n", destino)
	falhas := 0
	for _, arquivo := range arquivos {
		nome := nomeDaFixture(arquivo)
		if err := s.entregarArquivo(ctx, arquivo); err != nil {
			falhas++
			fmt.Printf("  falhou  %s: %v\n", nome, err)
			continue
		}
		fmt.Printf("  aceita  %s\n", nome)
	}
	if falhas > 0 {
		return fmt.Errorf("%d de %d entregas falharam", falhas, len(arquivos))
	}
	return nil
}

// destinoPermitido devolve a URL do webhook, ou recusa: o que não é local nem homologação declarada é
// tratado como produção. Fora da máquina, só com TLS.
func destinoPermitido(base string, homologacao []string) (string, error) {
	alvo, err := url.Parse(base)
	if err != nil || alvo.Hostname() == "" || (alvo.Scheme != "http" && alvo.Scheme != "https") {
		return "", fmt.Errorf("%q não é URL http(s) com host", base)
	}
	host := strings.ToLower(alvo.Hostname())
	if !hostLocal(host) {
		if !slices.Contains(homologacao, host) {
			return "", fmt.Errorf("destino recusado: %q não é local nem homologação declarada, e o simulador nunca roda contra produção", host)
		}
		if alvo.Scheme != "https" {
			return "", fmt.Errorf("destino recusado: %q exige https", host)
		}
	}
	return (&url.URL{Scheme: alvo.Scheme, Host: alvo.Host, Path: caminhoDoWebhook}).String(), nil
}

func hostLocal(host string) bool {
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

// escolherFixtures devolve todas, em ordem de nome, ou só a pedida. O nome é comparado com o que
// existe no diretório, e por isso não vira caminho.
func escolherFixtures(diretorio, nome string) ([]string, error) {
	arquivos, err := filepath.Glob(filepath.Join(diretorio, "*.json"))
	if err != nil {
		return nil, fmt.Errorf("listar as fixtures: %w", err)
	}
	if len(arquivos) == 0 {
		return nil, fmt.Errorf("nenhuma fixture em %s: rode por `make webhook-simulate`", diretorio)
	}
	if nome == "" {
		return arquivos, nil
	}
	nomes := make([]string, 0, len(arquivos))
	for _, arquivo := range arquivos {
		if nomeDaFixture(arquivo) == nome {
			return []string{arquivo}, nil
		}
		nomes = append(nomes, nomeDaFixture(arquivo))
	}
	return nil, fmt.Errorf("fixture %q não existe; as que existem:\n  %s", nome, strings.Join(nomes, "\n  "))
}

func nomeDaFixture(arquivo string) string {
	return strings.TrimSuffix(filepath.Base(arquivo), ".json")
}

type simulador struct {
	destino string
	segredo string
	exata   bool
	agora   func() time.Time
}

func (s simulador) entregarArquivo(ctx context.Context, arquivo string) error {
	corpo, err := os.ReadFile(arquivo)
	if err != nil {
		return fmt.Errorf("ler a fixture: %w", err)
	}
	sufixo := rand.Text()
	if !s.exata {
		corpo = renovar(corpo, sufixo, s.agora())
	}
	return s.entregar(ctx, corpo, "simulador:"+nomeDaFixture(arquivo)+":"+sufixo)
}

var (
	wamidDaFixture   = regexp.MustCompile(`"wamid\.[^"]+`)
	horarioDaFixture = regexp.MustCompile(`("(?:timestamp|time)":\s*"?)\d+`)
)

// renovar dá ids e horários novos ao envelope: a dedupe é pelo `wamid`, e a fixture como está só
// entraria no banco uma vez. A troca é no texto, e não no JSON decodificado, para o resto do envelope
// continuar byte a byte o do provedor.
func renovar(corpo []byte, sufixo string, agora time.Time) []byte {
	corpo = wamidDaFixture.ReplaceAll(corpo, []byte("${0}."+sufixo))
	return horarioDaFixture.ReplaceAll(corpo, []byte("${1}"+strconv.FormatInt(agora.Unix(), 10)))
}

// cliente não segue redirecionamento: a resposta de um destino permitido não pode levar a entrega para
// um que não é.
var cliente = &http.Client{
	Timeout:       10 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func (s simulador) entregar(ctx context.Context, corpo []byte, chave string) error {
	pedido, err := http.NewRequestWithContext(ctx, http.MethodPost, s.destino, bytes.NewReader(corpo))
	if err != nil {
		return fmt.Errorf("montar a entrega: %w", err)
	}
	mac := hmac.New(sha256.New, []byte(s.segredo))
	mac.Write(corpo)
	pedido.Header.Set("Content-Type", "application/json")
	pedido.Header.Set("x-pilot-status-signature", hex.EncodeToString(mac.Sum(nil)))
	pedido.Header.Set("Idempotency-Key", chave)

	resposta, err := cliente.Do(pedido)
	if err != nil {
		return fmt.Errorf("a API não respondeu (ela está de pé?): %w", err)
	}
	defer resposta.Body.Close()

	switch resposta.StatusCode {
	case http.StatusOK:
		return nil
	case http.StatusUnauthorized:
		return errors.New("assinatura recusada (401): WA_HMAC_SECRETS daqui não é a do destino")
	case http.StatusNotFound:
		return errors.New("rota inexistente (404): o canal está desligado no destino (WA_PROVIDER)")
	default:
		return fmt.Errorf("resposta HTTP %d", resposta.StatusCode)
	}
}
