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

	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		os.Exit(1)
	}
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

	router := httpapi.NewRouter(cfg, log, db)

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
