// Package logging devolve o logger estruturado da aplicação.
package logging

import (
	"log/slog"
	"os"

	"github.com/lmittmann/tint"
)

// New cria o logger conforme o ambiente: texto colorido em dev, JSON em produção.
func New(environment, level string) *slog.Logger {
	var n slog.Level
	switch level {
	case "debug":
		n = slog.LevelDebug
	case "warn":
		n = slog.LevelWarn
	case "error":
		n = slog.LevelError
	default:
		n = slog.LevelInfo
	}

	options := &slog.HandlerOptions{Level: n}

	var handler slog.Handler
	if environment == "development" {
		handler = tint.NewTextHandler(os.Stdout, &tint.Options{Level: n})
	} else {
		handler = slog.NewJSONHandler(os.Stdout, options)
	}

	return slog.New(handler)
}
