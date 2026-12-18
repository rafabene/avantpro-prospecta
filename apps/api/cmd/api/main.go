package main

import (
	"context"
	"errors"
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
)

func main() {
	// .env é carregado antes de tudo, e só em desenvolvimento.
	_ = godotenv.Load("../../.env")
	_ = godotenv.Load(".env")

	if err := executar(); err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		os.Exit(1)
	}
}

func executar() error {
	cfg, err := config.Carregar()
	if err != nil {
		return err
	}

	log := logging.Novo(cfg.Environment, cfg.LogLevel)
	slog.SetDefault(log)

	ctx, parar := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer parar()

	banco, err := store.Conectar(ctx, cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("abrir pool do banco: %w", err)
	}
	defer banco.Fechar()

	// Banco fora do ar na subida não impede o processo de servir: /health/ready responde
	// 503 e volta a 200 sozinho quando o banco responder. Só o DSN inválido derruba.
	ctxProntidao, cancelarProntidao := context.WithTimeout(ctx, 2*time.Second)
	if err := banco.Ping(ctxProntidao); err != nil {
		log.WarnContext(ctx, "banco indisponível na subida; /health/ready vai reportar", "erro", err)
	}
	cancelarProntidao()

	roteador := httpapi.NovoRoteador(cfg, log, banco)

	srv := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           roteador,
		ReadHeaderTimeout: 10 * time.Second,
	}

	erros := make(chan error, 1)
	go func() {
		log.Info("api iniciada", "porta", cfg.Port, "ambiente", cfg.Environment, "fuso", cfg.FusoEscola.String())
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			erros <- err
		}
	}()

	select {
	case err := <-erros:
		return err
	case <-ctx.Done():
		log.Info("encerrando", "motivo", "sinal")
	}

	ctxSaida, cancelar := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancelar()
	return srv.Shutdown(ctxSaida)
}
