// Comando de migração: `up`, `down` e `status` sobre as migrações embutidas.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/joho/godotenv"

	"github.com/rafabene/avantpro-prospecta/apps/api/internal/config"
	"github.com/rafabene/avantpro-prospecta/apps/api/internal/store"
)

func main() {
	_ = godotenv.Load("../../.env")
	_ = godotenv.Load(".env")

	comando := "up"
	if len(os.Args) > 1 {
		comando = os.Args[1]
	}

	if err := executar(comando); err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		os.Exit(1)
	}
}

func executar(comando string) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	migracoes := store.Migracoes()
	tem, err := store.TemMigracoes(migracoes)
	if err != nil {
		return fmt.Errorf("ler migrações: %w", err)
	}
	if !tem {
		// Diretório vazio não é erro: o projeto começa sem tabela de negócio.
		fmt.Println("nenhuma migração embutida")
		return nil
	}

	return store.Aplicar(ctx, cfg.DatabaseURL, migracoes, comando)
}
