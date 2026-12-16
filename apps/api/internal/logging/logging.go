// Package logging devolve o logger estruturado da aplicação.
package logging

import (
	"log/slog"
	"os"

	"github.com/lmittmann/tint"
)

// Novo cria o logger conforme o ambiente: texto colorido em dev, JSON em produção.
func Novo(ambiente, nivel string) *slog.Logger {
	var n slog.Level
	switch nivel {
	case "debug":
		n = slog.LevelDebug
	case "warn":
		n = slog.LevelWarn
	case "error":
		n = slog.LevelError
	default:
		n = slog.LevelInfo
	}

	opcoes := &slog.HandlerOptions{Level: n}

	var handler slog.Handler
	if ambiente == "development" {
		handler = tint.NewHandler(os.Stdout, &tint.Options{Level: n})
	} else {
		handler = slog.NewJSONHandler(os.Stdout, opcoes)
	}

	return slog.New(handler)
}
