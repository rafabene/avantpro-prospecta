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

type varredorDeTeste struct {
	expiracoes atomic.Int32
	alertas    atomic.Int32
	limpezas   atomic.Int32
	retencao   atomic.Int64
	err        error
}

func (v *varredorDeTeste) ExpirarPosses(context.Context) (int, error) {
	v.expiracoes.Add(1)
	return 0, v.err
}

func (v *varredorDeTeste) AlertarSLAs(context.Context, *time.Location, time.Time) (int, error) {
	v.alertas.Add(1)
	return 0, v.err
}

func (v *varredorDeTeste) LimparEventos(_ context.Context, retencao time.Duration) (int, error) {
	v.limpezas.Add(1)
	v.retencao.Store(int64(retencao))
	return 0, v.err
}

// A varredura roda a cada intervalo, segue depois de uma rodada que falhou e para quando o
// processo encerra. O alerta de SLA pega carona no tique da posse (F0.7).
func TestVarrerInboxRodaAteOProcessoEncerrar(t *testing.T) {
	banco := &varredorDeTeste{err: errors.New("banco fora")}
	ctx, cancel := context.WithCancel(context.Background())
	terminou := make(chan struct{})
	go func() {
		varrerInbox(ctx, banco, slog.New(slog.NewTextHandler(io.Discard, nil)), time.Millisecond, time.Hour, time.UTC)
		close(terminou)
	}()

	prazo := time.After(2 * time.Second)
	for banco.expiracoes.Load() < 3 || banco.alertas.Load() < 3 {
		select {
		case <-prazo:
			t.Fatalf("a varredura deveria seguir depois da falha: %d expirações, %d alertas",
				banco.expiracoes.Load(), banco.alertas.Load())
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

// A limpeza da retenção cabe no laço da varredura, espaçada do tique da posse: ela roda com a
// retenção configurada, sem depender do intervalo da posse.
func TestVarrerInboxLimpaEventosEspacada(t *testing.T) {
	original := intervaloDaLimpezaDeEventos
	intervaloDaLimpezaDeEventos = time.Millisecond
	t.Cleanup(func() { intervaloDaLimpezaDeEventos = original })

	banco := &varredorDeTeste{}
	ctx, cancel := context.WithCancel(context.Background())
	terminou := make(chan struct{})
	go func() {
		varrerInbox(ctx, banco, slog.New(slog.NewTextHandler(io.Discard, nil)), time.Hour, 24*time.Hour, time.UTC)
		close(terminou)
	}()

	prazo := time.After(2 * time.Second)
	for banco.limpezas.Load() < 3 {
		select {
		case <-prazo:
			t.Fatalf("a limpeza deveria rodar espaçada: %d rodadas", banco.limpezas.Load())
		case <-time.After(time.Millisecond):
		}
	}
	if banco.expiracoes.Load() != 0 {
		t.Fatalf("a posse tem intervalo próprio e não deveria ter rodado: %d", banco.expiracoes.Load())
	}
	if got := time.Duration(banco.retencao.Load()); got != 24*time.Hour {
		t.Fatalf("a limpeza recebe a retenção configurada: %v", got)
	}

	cancel()
	select {
	case <-terminou:
	case <-time.After(2 * time.Second):
		t.Fatal("a varredura deveria parar quando o processo encerra")
	}
}
