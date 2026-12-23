package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"
)

type expiradorDeTeste struct {
	rodadas atomic.Int32
	err     error
}

func (e *expiradorDeTeste) ExpirarPosses(context.Context) (int, error) {
	e.rodadas.Add(1)
	return 0, e.err
}

// A varredura roda a cada intervalo, segue depois de uma rodada que falhou e para quando o
// processo encerra.
func TestVarrerPossesRodaAteOProcessoEncerrar(t *testing.T) {
	banco := &expiradorDeTeste{err: errors.New("banco fora")}
	ctx, cancel := context.WithCancel(context.Background())
	terminou := make(chan struct{})
	go func() {
		varrerPosses(ctx, banco, slog.New(slog.NewTextHandler(io.Discard, nil)), time.Millisecond)
		close(terminou)
	}()

	prazo := time.After(2 * time.Second)
	for banco.rodadas.Load() < 3 {
		select {
		case <-prazo:
			t.Fatalf("a varredura deveria seguir depois da falha: %d rodadas", banco.rodadas.Load())
		case <-time.After(time.Millisecond):
		}
	}

	cancel()
	select {
	case <-terminou:
	case <-time.After(2 * time.Second):
		t.Fatal("a varredura deveria parar quando o processo encerra")
	}
}
