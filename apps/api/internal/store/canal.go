package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/rafabene/avantpro-prospecta/apps/api/internal/whatsapp"
)

// EstadoDoCanal é o que a gente sabe da conexão do canal: o estado, o evento que o disse, e o
// porquê quando ele vem.
type EstadoDoCanal struct {
	State       string
	Event       string
	Reason      string
	InitiatedBy string
	OccurredAt  time.Time
}

// estadoDaConta traduz o evento da Meta no estado do canal. O que a doc **não** define como
// conexão (preço, verificação, restrição) devolve `false`: adivinhar a consequência de um evento
// que a doc não define faria o canal aparecer caído — ou esconderia um enforcement real.
//
// `PRIMARY_INACTIVITY` e `ACCOUNT_DISCONNECTED` caem os dois para `disconnected`, e é por isso
// que o motivo é guardado junto: o primeiro volta quando alguém abrir o app, o segundo não volta.
func estadoDaConta(evento string) (string, bool) {
	switch evento {
	case "PARTNER_REMOVED", "ACCOUNT_OFFBOARDED", "ACCOUNT_DELETED":
		return whatsapp.ChannelDisconnected, true
	case "PARTNER_ADDED", "ACCOUNT_RECONNECTED":
		return whatsapp.ChannelConnected, true
	default:
		return "", false
	}
}

// registrarConta grava o aviso de conta na trilha e move o estado do canal — os dois na **mesma
// transação**, porque estado sem a prova dele seria um "desconectado" que ninguém audita.
func registrarConta(ctx context.Context, tx pgx.Tx, aviso whatsapp.AccountUpdate, recebidoEm time.Time) error {
	ocorrido := aviso.When
	if ocorrido.IsZero() {
		ocorrido = recebidoEm
	}

	acao := ActionChannelAccountUpdate
	if estado, muda := estadoDaConta(aviso.Event); muda {
		acao = ActionChannelConnected
		if estado == whatsapp.ChannelDisconnected {
			acao = ActionChannelDisconnected
		}
		if _, err := tx.Exec(ctx, `
			insert into channel (singleton, state, event, reason, initiated_by, occurred_at)
			values (true, $1, $2, $3, $4, $5)
			on conflict (singleton) do update
			set state = excluded.state, event = excluded.event, reason = excluded.reason,
			    initiated_by = excluded.initiated_by, occurred_at = excluded.occurred_at,
			    updated_at = now()`,
			estado, aviso.Event, nulo(aviso.Reason), nulo(aviso.InitiatedBy), ocorrido); err != nil {
			return fmt.Errorf("gravar o estado do canal: %w", err)
		}
	}

	return registrarAuditoria(ctx, tx, AuditEvent{
		Acao:   acao,
		Alvo:   aviso.WABA,
		Motivo: motivoDaConta(aviso),
	})
}

// motivoDaConta monta o motivo do registro: o evento, e o porquê quando ele vem. O telefone do
// número fica de fora: a auditoria não guarda telefone (ADR-019).
func motivoDaConta(aviso whatsapp.AccountUpdate) string {
	motivo := aviso.Event
	if aviso.Reason != "" {
		motivo += " " + aviso.Reason
	}
	if aviso.InitiatedBy != "" {
		motivo += ", iniciado por " + aviso.InitiatedBy
	}
	return motivo
}

// EstadoDoCanal devolve o que a gente sabe da conexão, e `false` quando nunca soubemos: o
// silêncio não é "conectado".
func (p *Postgres) EstadoDoCanal(ctx context.Context) (EstadoDoCanal, bool, error) {
	var estado EstadoDoCanal
	var motivo, iniciadoPor *string

	err := p.Pool.QueryRow(ctx, `
		select state, event, reason, initiated_by, occurred_at
		from channel where singleton`).
		Scan(&estado.State, &estado.Event, &motivo, &iniciadoPor, &estado.OccurredAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return EstadoDoCanal{}, false, nil
	}
	if err != nil {
		return EstadoDoCanal{}, false, fmt.Errorf("ler o estado do canal: %w", err)
	}

	if motivo != nil {
		estado.Reason = *motivo
	}
	if iniciadoPor != nil {
		estado.InitiatedBy = *iniciadoPor
	}
	return estado, true, nil
}
