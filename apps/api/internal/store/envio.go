package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/rafabene/avantpro-prospecta/apps/api/internal/whatsapp"
)

// ErrConflitoDeIdempotencia indica a mesma chave de idempotência com outro texto: não é
// repetição, e mandar o texto novo com a chave velha esconderia o erro da tela.
var ErrConflitoDeIdempotencia = errors.New("chave de idempotencia ja usada com outro pedido")

// EnvioDeTexto é o texto livre que o atendente manda pela inbox.
type EnvioDeTexto struct {
	ConversaID string
	AutorID    string
	Texto      string
	// Chave é a `Idempotency-Key` do cliente: a mesma chave na mesma conversa é o mesmo envio.
	Chave string
}

// ChaveNoCanal é a chave de idempotência que vai ao canal: derivada da conversa e da chave do
// cliente, e não do id da linha, porque a linha só existe depois do aceite. Assim a repetição
// depois de um timeout ambíguo leva a mesma chave, e o canal não manda duas vezes.
func (e EnvioDeTexto) ChaveNoCanal() string {
	return uuid.NewSHA1(uuid.MustParse(e.ConversaID), []byte(e.Chave)).String()
}

// Despacho chama o canal para a conversa já conferida: é onde entram a janela e o envio.
type Despacho func(ctx context.Context, conversa Conversa) (whatsapp.Comprovante, error)

// EnviarTexto grava o envio do dono da conversa, chamando `despachar` no meio. Devolve a mensagem
// e se ela é repetição de um envio já aceito.
//
// A trava é da chave, e não da conversa: o segundo pedido com a mesma chave espera o primeiro e
// devolve a mensagem que ele gravou — ou envia de novo, se o primeiro falhou —, sem segurar a
// ingestão e o heartbeat da conversa durante a chamada ao canal. Só o aceite grava a linha: a
// recusa do canal não deixa nada na thread, e a chave fica livre para outra tentativa.
func (p *Postgres) EnviarTexto(ctx context.Context, envio EnvioDeTexto, despachar Despacho) (Mensagem, bool, error) {
	tx, err := p.Pool.Begin(ctx)
	if err != nil {
		return Mensagem{}, false, fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `select pg_advisory_xact_lock(hashtextextended($1, 0))`,
		envio.ConversaID+"|"+envio.Chave); err != nil {
		return Mensagem{}, false, fmt.Errorf("travar a chave: %w", err)
	}

	resumo := sha256.Sum256([]byte(envio.Texto))
	pedido := hex.EncodeToString(resumo[:])
	var existenteID, existentePedido string
	err = tx.QueryRow(ctx, `
		select id, pedido_sha256 from mensagem where conversa_id = $1 and chave_idempotencia = $2`,
		envio.ConversaID, envio.Chave).Scan(&existenteID, &existentePedido)
	switch {
	case err == nil:
		if existentePedido != pedido {
			return Mensagem{}, false, ErrConflitoDeIdempotencia
		}
		m, err := lerMensagem(tx.QueryRow(ctx, consultaDaMensagem+` where m.id = $1`, existenteID))
		if err != nil {
			return Mensagem{}, false, fmt.Errorf("ler o envio repetido: %w", err)
		}
		return m, true, nil
	case !errors.Is(err, pgx.ErrNoRows):
		return Mensagem{}, false, fmt.Errorf("achar o envio pela chave: %w", err)
	}

	conversa, err := conversaPorID(ctx, tx, envio.ConversaID, false)
	if err != nil {
		return Mensagem{}, false, err
	}
	if err := podeEnviar(ctx, tx, conversa, envio.AutorID); err != nil {
		return Mensagem{}, false, err
	}

	comprovante, err := despachar(ctx, conversa)
	if err != nil {
		return Mensagem{}, false, err
	}

	id, err := uuid.NewV7()
	if err != nil {
		return Mensagem{}, false, fmt.Errorf("gerar id da mensagem: %w", err)
	}
	ocorrida := comprovante.AceitoEm
	if ocorrida.IsZero() {
		ocorrida = time.Now()
	}
	if _, err := tx.Exec(ctx, `
		insert into mensagem (id, conversa_id, provedor_id, direcao, origem, autor_id, tipo, corpo,
		                      chave_idempotencia, pedido_sha256, ocorrida_em)
		values ($1, $2, $3, 'saida', $4, $5, 'text', $6, $7, $8, $9)`,
		id, envio.ConversaID, nulo(comprovante.InternalID), whatsapp.OrigemAPI, envio.AutorID,
		envio.Texto, envio.Chave, pedido, ocorrida); err != nil {
		return Mensagem{}, false, fmt.Errorf("gravar o envio: %w", err)
	}
	enviada, err := lerMensagem(tx.QueryRow(ctx, consultaDaMensagem+` where m.id = $1`, id))
	if err != nil {
		return Mensagem{}, false, fmt.Errorf("ler o envio: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return Mensagem{}, false, fmt.Errorf("commit: %w", err)
	}
	return enviada, false, nil
}

// podeEnviar é a regra da posse para o envio (ADR-005): só o dono atual, com a posse em dia. A
// posse vencida que a varredura ainda não recolheu já não é de ninguém.
func podeEnviar(ctx context.Context, q consultor, conversa Conversa, autorID string) error {
	switch {
	case conversa.Estado == estadoEncerrada:
		return ErrConversaEncerrada
	case conversa.Estado == estadoBot:
		return &PosseDeOutro{Bot: true}
	case conversa.DonoID == nil:
		return ErrSemPosse
	case *conversa.DonoID != autorID:
		return posseDeOutro(ctx, q, *conversa.DonoID)
	case conversa.PosseExpiraEm != nil && !conversa.PosseExpiraEm.After(time.Now()):
		return ErrSemPosse
	}
	return nil
}
