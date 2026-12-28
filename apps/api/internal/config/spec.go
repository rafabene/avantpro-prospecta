package config

import (
	"fmt"
	"io"
	"net/url"
	"os"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/joho/godotenv"
)

// Variable descreve uma variável de ambiente: o contrato que valida e documenta saem
// daqui, para não existir help dizendo "debug|info" enquanto o validador aceita outro
// valor (ADR-022).
type Variable struct {
	Name string
	// Group só ordena a leitura e o help.
	Group string
	// When explica, em português, quando a variável é obrigatória.
	When string
	// Required diz se a variável é obrigatória com a configuração já lida até aqui.
	Required func(cfg *Config) bool
	// Accepts descreve o domínio do valor, para o help.
	Accepts string
	// Values é preenchido quando o domínio é fechado (enum).
	Values []string
	// Secret evita que o valor apareça no help.
	Secret bool
	// Set converte e atribui, devolvendo erro com o valor ofensor.
	Set func(cfg *Config, raw string) error
}

func sempre(*Config) bool { return true }

func comCanal(cfg *Config) bool { return cfg.ChannelProvider != "" }

// Spec é o contrato de configuração. Ordem importa: variável que decide
// obrigatoriedade de outra vem antes.
var Spec = []Variable{
	{
		Name: "ENVIRONMENT", Group: "Base", When: "sempre", Required: sempre,
		Accepts: "development|staging|production", Values: []string{"development", "staging", "production"},
		Set: func(cfg *Config, raw string) error {
			if !oneOf(raw, "development", "staging", "production") {
				return fmt.Errorf("%q não é development, staging ou production", raw)
			}
			cfg.Environment = raw
			return nil
		},
	},
	{
		Name: "PORT", Group: "Base", When: "sempre", Required: sempre,
		Accepts: "inteiro 1-65535",
		Set: func(cfg *Config, raw string) error {
			n, err := strconv.Atoi(raw)
			if err != nil || n < 1 || n > 65535 {
				return fmt.Errorf("%q não é porta válida (1-65535)", raw)
			}
			cfg.Port = raw
			return nil
		},
	},
	{
		Name: "LOG_LEVEL", Group: "Base", When: "sempre", Required: sempre,
		Accepts: "debug|info|warn|error", Values: []string{"debug", "info", "warn", "error"},
		Set: func(cfg *Config, raw string) error {
			if !oneOf(raw, "debug", "info", "warn", "error") {
				return fmt.Errorf("%q não é debug, info, warn ou error", raw)
			}
			cfg.LogLevel = raw
			return nil
		},
	},
	{
		Name: "SCHOOL_TIMEZONE", Group: "Base", When: "sempre", Required: sempre,
		Accepts: "fuso IANA, ex. America/Sao_Paulo",
		Set: func(cfg *Config, raw string) error {
			fuso, err := time.LoadLocation(raw)
			if err != nil {
				return fmt.Errorf("%q não é identificador IANA, ex. America/Sao_Paulo", raw)
			}
			cfg.SchoolTimezone = fuso
			return nil
		},
	},
	{
		Name: "DATABASE_URL", Group: "Banco", When: "sempre", Required: sempre,
		Accepts: "URL postgres://",
		Set: func(cfg *Config, raw string) error {
			if err := urlValida(raw, "postgres", "postgresql"); err != nil {
				return err
			}
			cfg.DatabaseURL = raw
			return nil
		},
	},
	{
		Name: "WA_PROVIDER", Group: "Canal", When: "opcional; vazio desliga o canal",
		Required: func(*Config) bool { return false },
		Accepts:  "pilot|meta (vazio = canal desligado)", Values: []string{"pilot", "meta"},
		Set: func(cfg *Config, raw string) error {
			if !oneOf(raw, "pilot", "meta") {
				return fmt.Errorf("%q não é pilot ou meta", raw)
			}
			cfg.ChannelProvider = raw
			return nil
		},
	},
	{
		Name: "WA_PHONE_NUMBER_ID", Group: "Canal", When: "com canal ligado", Required: comCanal,
		Accepts: "id do número no provedor",
		Set:     stringVar(func(cfg *Config, v string) { cfg.PhoneNumberID = v }),
	},
	{
		Name: "WA_WABA_ID", Group: "Canal", When: "com canal ligado", Required: comCanal,
		Accepts: "id da conta WhatsApp Business",
		Set:     stringVar(func(cfg *Config, v string) { cfg.WABAID = v }),
	},
	{
		Name: "WA_TOKEN", Group: "Canal", When: "com canal ligado", Required: comCanal,
		Accepts: "segredo do provedor", Secret: true,
		Set: stringVar(func(cfg *Config, v string) { cfg.ChannelToken = v }),
	},
	{
		// O endereço do provedor é configuração, e não constante do código: é o que permite apontar
		// o ambiente para um provedor falso, no e2e e no desenvolvimento (ADR-022).
		Name: "WA_BASE_URL", Group: "Canal", When: "com canal ligado", Required: comCanal,
		Accepts: "URL http(s)",
		Set: func(cfg *Config, raw string) error {
			if err := urlValida(raw, "http", "https"); err != nil {
				return err
			}
			cfg.ChannelBaseURL = raw
			return nil
		},
	},
	{
		Name: "WA_HMAC_SECRETS", Group: "Canal", When: "com canal ligado", Required: comCanal,
		Accepts: "segredos de assinatura dos webhooks, um por webhook, separados por virgula", Secret: true,
		Set: listaVar(func(cfg *Config, v []string) { cfg.WebhookSecrets = v }),
	},
	{
		// O preço do template não vem do provedor: é a tabela da Meta, que muda, e por isso é
		// configuração (ADR-001). Em centavos de real, como todo dinheiro na fronteira.
		Name: "TEMPLATE_COST_MARKETING_CENTS", Group: "Canal", When: "opcional",
		Required: func(*Config) bool { return false },
		Accepts:  "inteiro em centavos (ex. 35)",
		Set:      custoDeTemplate("marketing"),
	},
	{
		Name: "TEMPLATE_COST_UTILITY_CENTS", Group: "Canal", When: "opcional",
		Required: func(*Config) bool { return false },
		Accepts:  "inteiro em centavos (ex. 8)",
		Set:      custoDeTemplate("utilidade"),
	},
	{
		Name: "TEMPLATE_COST_AUTHENTICATION_CENTS", Group: "Canal", When: "opcional",
		Required: func(*Config) bool { return false },
		Accepts:  "inteiro em centavos (ex. 8)",
		Set:      custoDeTemplate("autenticacao"),
	},
	{
		Name: "FOLLOWUP_WORKER_ENABLED", Group: "Worker", When: "sempre", Required: sempre,
		Accepts: "true|false",
		Set:     boolVar(func(cfg *Config, v bool) { cfg.WorkerEnabled = v }),
	},
	{
		Name: "FOLLOWUP_BATCH_SIZE", Group: "Worker", When: "sempre", Required: sempre,
		Accepts: "inteiro 1-100",
		Set: func(cfg *Config, raw string) error {
			n, err := strconv.Atoi(raw)
			if err != nil || n < 1 || n > 100 {
				return fmt.Errorf("%q não é inteiro entre 1 e 100", raw)
			}
			cfg.WorkerBatch = n
			return nil
		},
	},
	{
		Name: "LLM_API_KEY", Group: "IA", When: "opcional; exige LLM_MODEL", Required: comIA,
		Accepts: "segredo", Secret: true,
		Set: stringVar(func(cfg *Config, v string) { cfg.LLMAPIKey = v }),
	},
	{
		Name: "LLM_MODEL", Group: "IA", When: "opcional; exige LLM_API_KEY", Required: comIA,
		Accepts: "nome do modelo",
		Set:     stringVar(func(cfg *Config, v string) { cfg.LLMModel = v }),
	},
	{
		Name: "LLM_TIMEOUT_MS", Group: "IA", When: "sempre", Required: sempre,
		Accepts: "duração (3000, 3s, 1m)",
		Set:     durationVar(func(cfg *Config, v time.Duration) { cfg.LLMTimeout = v }),
	},
	{
		Name: "MEDIA_BUCKET", Group: "Mídia", When: "opcional", Required: func(*Config) bool { return false },
		Accepts: "nome do bucket local",
		Set:     stringVar(func(cfg *Config, v string) { cfg.MediaBucket = v }),
	},
	{
		Name: "MEDIA_MAX_BYTES", Group: "Mídia", When: "opcional", Required: func(*Config) bool { return false },
		Accepts: "inteiro em bytes",
		Set: func(cfg *Config, raw string) error {
			n, err := strconv.ParseInt(raw, 10, 64)
			if err != nil || n <= 0 {
				return fmt.Errorf("%q não é inteiro positivo", raw)
			}
			cfg.MediaMaxBytes = n
			return nil
		},
	},
	{
		Name: "SESSION_TTL_IDLE", Group: "Acesso", When: "sempre", Required: sempre,
		Accepts: "duração (30m, 2h)",
		Set:     durationVar(func(cfg *Config, v time.Duration) { cfg.SessionIdleTTL = v }),
	},
	{
		Name: "SESSION_TTL_ABSOLUTE", Group: "Acesso", When: "sempre", Required: sempre,
		Accepts: "duração (168h)",
		Set:     durationVar(func(cfg *Config, v time.Duration) { cfg.SessionAbsoluteTTL = v }),
	},
	{
		Name: "POSSE_TTL", Group: "Inbox", When: "sempre", Required: sempre,
		Accepts: "duração positiva (2m)",
		Set:     duracaoPositiva(func(cfg *Config, v time.Duration) { cfg.PosseTTL = v }),
	},
	{
		Name: "POSSE_VARREDURA_INTERVALO", Group: "Inbox", When: "sempre", Required: sempre,
		Accepts: "duração positiva (15s)",
		Set:     duracaoPositiva(func(cfg *Config, v time.Duration) { cfg.PosseVarreduraIntervalo = v }),
	},
	{
		// Quanto o tempo real guarda de evento para a reconexão do SSE (ADR-006). É configuração,
		// e não constante: o piloto quer uma janela folgada, e a produção pode encurtá-la sem
		// deploy quando a tabela pesar (ADR-022).
		Name: "EVENTO_RETENCAO", Group: "Inbox", When: "sempre", Required: sempre,
		Accepts: "duração positiva (24h)",
		Set:     duracaoPositiva(func(cfg *Config, v time.Duration) { cfg.EventoRetencao = v }),
	},
	{
		Name: "ALLOWED_ORIGIN", Group: "Acesso", When: "sempre", Required: sempre,
		Accepts: "URL http(s)",
		Set: func(cfg *Config, raw string) error {
			if err := urlValida(raw, "http", "https"); err != nil {
				return err
			}
			cfg.CORSOrigin = raw
			return nil
		},
	},
}

func comIA(cfg *Config) bool { return cfg.LLMAPIKey != "" || cfg.LLMModel != "" }

func stringVar(destino func(*Config, string)) func(*Config, string) error {
	return func(cfg *Config, raw string) error {
		destino(cfg, raw)
		return nil
	}
}

// listaVar lê uma lista separada por virgula. O provedor emite **um segredo por webhook**, e o
// produto cria mais de um (conversas e monitoramento): a lista é o que a configuração precisa
// representar — um valor por nome inventado seria adivinhar quais webhooks existirão.
func listaVar(destino func(*Config, []string)) func(*Config, string) error {
	return func(cfg *Config, raw string) error {
		var valores []string
		for _, parte := range strings.Split(raw, ",") {
			if limpo := strings.TrimSpace(parte); limpo != "" {
				valores = append(valores, limpo)
			}
		}
		destino(cfg, valores)
		return nil
	}
}

func boolVar(destino func(*Config, bool)) func(*Config, string) error {
	return func(cfg *Config, raw string) error {
		v, err := strconv.ParseBool(raw)
		if err != nil {
			return fmt.Errorf("%q não é booleano (true/false)", raw)
		}
		destino(cfg, v)
		return nil
	}
}

func durationVar(destino func(*Config, time.Duration)) func(*Config, string) error {
	return func(cfg *Config, raw string) error {
		d, err := duracaoDe(raw)
		if err != nil {
			return err
		}
		destino(cfg, d)
		return nil
	}
}

// duracaoPositiva recusa zero e negativo: prazo que vence na hora não protege nada, e a posse com
// prazo negativo nasceria vencida — erro de configuração, dito na subida e não descoberto em uso.
// custoDeTemplate guarda o preço de uma categoria de template, em centavos. A chave é a categoria
// do **contrato** (`marketing`, `utilidade`, `autenticacao`), que é a que o catálogo devolve ao
// front — traduzir de novo na leitura seria duas tabelas para a mesma tradução.
func custoDeTemplate(categoria string) func(*Config, string) error {
	return func(cfg *Config, raw string) error {
		centavos, err := strconv.Atoi(raw)
		if err != nil || centavos <= 0 {
			return fmt.Errorf("%q não é inteiro positivo em centavos", raw)
		}
		if cfg.TemplateCosts == nil {
			cfg.TemplateCosts = map[string]int{}
		}
		cfg.TemplateCosts[categoria] = centavos
		return nil
	}
}

func duracaoPositiva(destino func(*Config, time.Duration)) func(*Config, string) error {
	return func(cfg *Config, raw string) error {
		d, err := duracaoDe(raw)
		if err != nil {
			return err
		}
		if d <= 0 {
			return fmt.Errorf("%q não é duração positiva", raw)
		}
		destino(cfg, d)
		return nil
	}
}

// duracaoDe lê duração do ambiente. Aceita "3000" (milissegundos) ou duração Go ("3s", "30m").
func duracaoDe(raw string) (time.Duration, error) {
	if n, err := strconv.Atoi(raw); err == nil {
		return time.Duration(n) * time.Millisecond, nil
	}
	d, err := time.ParseDuration(raw)
	if err != nil {
		return 0, fmt.Errorf("%q não é duração (ex. 30m) nem número em ms", raw)
	}
	return d, nil
}

func urlValida(raw string, esquemas ...string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return fmt.Errorf("%q não é URL com host", raw)
	}
	for _, esquema := range esquemas {
		if u.Scheme == esquema {
			return nil
		}
	}
	return fmt.Errorf("%q não é URL %s", raw, strings.Join(esquemas, " ou "))
}

func oneOf(value string, accepted ...string) bool {
	for _, item := range accepted {
		if value == item {
			return true
		}
	}
	return false
}

// PrintHelp imprime o contrato de configuração: o que cada variável aceita, o valor de
// desenvolvimento (lido do exemplo) e o valor em uso, mascarado quando for segredo.
// Nunca falha: é diagnóstico, não verificação.
func PrintHelp(w io.Writer, exemploPath string) {
	exemplo := lerArquivo(exemploPath)

	grupos := []string{}
	for _, v := range Spec {
		if len(grupos) == 0 || grupos[len(grupos)-1] != v.Group {
			grupos = append(grupos, v.Group)
		}
	}

	for _, grupo := range grupos {
		fmt.Fprintf(w, "\n%s\n", grupo)
		tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "  Variável\tObrigatória\tAceita\tExemplo (dev)\tAtual")
		for _, v := range Spec {
			if v.Group != grupo {
				continue
			}
			atual := strings.TrimSpace(os.Getenv(v.Name))
			fmt.Fprintf(tw, "  %s\t%s\t%s\t%s\t%s\n", v.Name, v.When, v.Accepts,
				mascarar(v, exemplo[v.Name]), mascarar(v, atual))
		}
		_ = tw.Flush()
	}

	fmt.Fprintf(w, "\nExemplo lido de %s. Segredo aparece como ***.\n", exemploPath)
	fmt.Fprintln(w, "Para validar o ambiente atual: make config-check")
}

func mascarar(v Variable, valor string) string {
	if valor == "" {
		return "(vazio)"
	}
	if v.Secret {
		return "***"
	}
	return valor
}

func lerArquivo(caminho string) map[string]string {
	valores, err := godotenv.Read(caminho)
	if err != nil {
		return map[string]string{}
	}
	return valores
}
