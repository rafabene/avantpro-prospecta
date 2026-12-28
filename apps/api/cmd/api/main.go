package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/joho/godotenv"

	"github.com/rafabene/avantpro-prospecta/apps/api/internal/config"
	"github.com/rafabene/avantpro-prospecta/apps/api/internal/httpapi"
	"github.com/rafabene/avantpro-prospecta/apps/api/internal/logging"
	"github.com/rafabene/avantpro-prospecta/apps/api/internal/store"
	"github.com/rafabene/avantpro-prospecta/apps/api/internal/whatsapp"
	"github.com/rafabene/avantpro-prospecta/apps/api/internal/whatsapp/pilot"
)

func main() {
	helpConfig := flag.Bool("config-help", false, "imprime o contrato das variáveis e sai")
	checkConfig := flag.Bool("config-check", false, "valida a configuração atual e sai")
	flag.Parse()

	// .env é carregado antes de tudo, e só em desenvolvimento.
	_ = godotenv.Load("../../.env")
	_ = godotenv.Load(".env")

	if *helpConfig {
		config.PrintHelp(os.Stdout, caminhoDoExemplo())
		return
	}

	if *checkConfig {
		if err := config.Validate(); err != nil {
			fmt.Fprintf(os.Stderr, "%v\n", err)
			os.Exit(1)
		}
		fmt.Println("configuração válida")
		return
	}

	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		os.Exit(1)
	}
}

// caminhoDoExemplo aceita rodar da raiz do repo ou de apps/api.
func caminhoDoExemplo() string {
	for _, caminho := range []string{"../../.env.example", ".env.example"} {
		if _, err := os.Stat(caminho); err == nil {
			return caminho
		}
	}
	return ".env.example"
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	log := logging.New(cfg.Environment, cfg.LogLevel)
	slog.SetDefault(log)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	db, err := store.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("abrir pool do banco: %w", err)
	}
	defer db.Close()

	// Banco fora do ar na subida não impede o processo de servir: /health/ready responde
	// 503 e volta a 200 sozinho quando o banco responder. Só o DSN inválido derruba.
	pingCtx, cancelPing := context.WithTimeout(ctx, 2*time.Second)
	if err := db.Ping(pingCtx); err != nil {
		log.WarnContext(ctx, "banco indisponível na subida; /health/ready vai reportar", "error", err)
	}
	cancelPing()

	// Canal ligado: o adaptador é montado da configuração validada, e é **aqui**, na raiz de
	// composição, que o provedor é conhecido — nenhum pacote de negócio importa o adaptador.
	// O processador é o banco: a ingestão grava contato, conversa e mensagem na mesma transação,
	// e é o `unique` do `wamid` que faz a entrega repetida não virar segunda mensagem.
	var canal *httpapi.Canal
	if cfg.ChannelProvider != "" {
		adaptador, err := pilot.New(pilot.Config{
			BaseURL:        cfg.ChannelBaseURL,
			Token:          cfg.ChannelToken,
			PhoneNumberID:  cfg.PhoneNumberID,
			WebhookSecrets: cfg.WebhookSecrets,
			MediaMaxBytes:  cfg.MediaMaxBytes,
			Logger:         log,
		})
		if err != nil {
			return fmt.Errorf("montar o adaptador do canal: %w", err)
		}
		canal = &httpapi.Canal{Recebedor: adaptador, Processador: ingeridor{banco: db}, Janela: adaptador, Envio: adaptador, Templates: adaptador}
	}

	avisos := httpapi.NovosAvisos()
	go ouvirEventos(ctx, db, log, avisos.Avisar)
	router := httpapi.NewRouter(cfg, log, db, canal, avisos)

	// A posse sem heartbeat volta à fila por aqui (ADR-005), e a retenção dos eventos de tempo real
	// é aplicada na mesma varredura (#205). Com mais de uma instância, cada uma varre, e o
	// `skip locked` da expiração impede que duas devolvam a mesma conversa.
	go varrerInbox(ctx, db, log, cfg.PosseVarreduraIntervalo, cfg.EventoRetencao, cfg.SchoolTimezone)

	srv := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           router,
		ReadHeaderTimeout: 10 * time.Second,
	}

	srvErr := make(chan error, 1)
	go func() {
		log.Info("api iniciada", "port", cfg.Port, "environment", cfg.Environment, "timezone", cfg.SchoolTimezone.String())
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			srvErr <- err
		}
	}()

	select {
	case err := <-srvErr:
		return err
	case <-ctx.Done():
		log.Info("encerrando", "reason", "sinal")
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return srv.Shutdown(shutdownCtx)
}

// ingeridor liga a ingestão do banco ao contrato que a rota do webhook espera. A raiz de
// composição é o lugar dessa costura: nem o store precisa se chamar como o contrato, nem o
// contrato precisa do vocabulário do store.
type ingeridor struct{ banco *store.Postgres }

func (i ingeridor) Processar(ctx context.Context, evento whatsapp.Evento) error {
	return i.banco.IngerirEvento(ctx, evento)
}

// ouvinte é o que o tempo real precisa do banco para acordar.
type ouvinte interface {
	OuvirEventos(ctx context.Context, avisar func()) error
}

// ouvirEventos mantém o LISTEN dos eventos de tempo real até o processo encerrar, voltando a
// escutar quando a conexão cai. Enquanto não escuta, o SSE ainda confere o banco a cada pulso:
// fica mais lento, e não perde evento.
func ouvirEventos(ctx context.Context, banco ouvinte, log *slog.Logger, avisar func()) {
	espera := time.Second
	for ctx.Err() == nil {
		ini := time.Now()
		err := banco.OuvirEventos(ctx, avisar)
		if ctx.Err() != nil {
			return
		}
		log.ErrorContext(ctx, "falha ao escutar os eventos de tempo real", "error", err)
		if time.Since(ini) > time.Minute {
			espera = time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(espera):
		}
		espera = min(espera*2, 30*time.Second)
	}
}

// varredor é o que a varredura precisa do banco: a posse vencida, o alerta de SLA e a retenção dos
// eventos.
type varredor interface {
	ExpirarPosses(ctx context.Context) (int, error)
	// AlertarSLAs avisa as conversas que cruzaram o SLA de atendimento (F0.7); o relógio entra de
	// fora para o teste controlar o tempo sem sleep.
	AlertarSLAs(ctx context.Context, loc *time.Location, agora time.Time) (int, error)
	LimparEventos(ctx context.Context, retencao time.Duration) (int, error)
}

// intervaloDaLimpezaDeEventos é de quanto em quanto a retenção é aplicada dentro da varredura. Não
// é o intervalo da posse: no e2e ele é 500ms, e apagar a cada tique seria caro à toa — a limpeza é
// manutenção, e uma vez por hora basta. Variável para o teste encurtar.
var intervaloDaLimpezaDeEventos = time.Hour

// varrerInbox devolve à fila, a cada intervalo, as conversas cuja posse venceu, avisa as que
// cruzaram o SLA de atendimento (F0.7) e aplica a retenção dos eventos de tempo real espaçadamente,
// no mesmo laço — sem processo novo. O alerta de SLA pega carona no tique da posse: o SLA é da
// política da escola (#228), tipicamente vinte minutos, e um tique de segundos já o acerta de perto
// — um intervalo próprio seria mais uma configuração para o mesmo trabalho, e a garantia de "um
// evento só" é o `sla_alertado_em`, não a frequência. Falha de uma rodada não para a varredura: a
// próxima tenta de novo.
func varrerInbox(ctx context.Context, banco varredor, log *slog.Logger, posseIntervalo, retencao time.Duration, loc *time.Location) {
	posse := time.NewTicker(posseIntervalo)
	defer posse.Stop()
	limpeza := time.NewTicker(intervaloDaLimpezaDeEventos)
	defer limpeza.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-posse.C:
			expiradas, err := banco.ExpirarPosses(ctx)
			switch {
			case err != nil && ctx.Err() == nil:
				log.ErrorContext(ctx, "falha ao expirar posses de conversa", "error", err)
			case expiradas > 0:
				log.InfoContext(ctx, "posses de conversa expiradas", "quantidade", expiradas)
			}
			alertadas, err := banco.AlertarSLAs(ctx, loc, time.Now())
			switch {
			case err != nil && ctx.Err() == nil:
				log.ErrorContext(ctx, "falha ao alertar o SLA de atendimento", "error", err)
			case alertadas > 0:
				log.InfoContext(ctx, "conversas com o SLA de atendimento estourado", "quantidade", alertadas)
			}
		case <-limpeza.C:
			apagados, err := banco.LimparEventos(ctx, retencao)
			switch {
			case err != nil && ctx.Err() == nil:
				log.ErrorContext(ctx, "falha ao limpar eventos de tempo real", "error", err)
			case apagados > 0:
				log.InfoContext(ctx, "eventos de tempo real apagados pela retenção", "quantidade", apagados)
			}
		}
	}
}
