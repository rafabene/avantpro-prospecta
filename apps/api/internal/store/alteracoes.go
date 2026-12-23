package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/rafabene/avantpro-prospecta/apps/api/internal/whatsapp"
)

// ingerirAlteracao aplica uma operação sobre a mensagem que **já está** na thread: edição,
// exclusão ou reação. Ela não insere linha — lida como mensagem nova, viraria uma linha vazia no
// lugar do que o usuário corrigiu (ADR-016).
func ingerirAlteracao(ctx context.Context, tx pgx.Tx, alteracao whatsapp.AlteracaoDeMensagem, recebidoEm time.Time, avisos *eventos) error {
	switch alteracao.Tipo {
	case whatsapp.MensagemEditada:
		return editarMensagem(ctx, tx, alteracao, avisos)
	case whatsapp.MensagemExcluida:
		return excluirMensagem(ctx, tx, alteracao, avisos)
	case whatsapp.MensagemReagida:
		return reagirMensagem(ctx, tx, alteracao, recebidoEm, avisos)
	default:
		return nil
	}
}

// editarMensagem troca o conteúdo pelo corrigido. A versão anterior **não** fica guardada: a
// thread mostra o que o usuário escreveu por último, e o texto que ele corrigiu deixa de ser dado
// nosso (ADR-019). O que fica é o registro de que houve edição.
func editarMensagem(ctx context.Context, tx pgx.Tx, alteracao whatsapp.AlteracaoDeMensagem, avisos *eventos) error {
	var midiaID, midiaTipo, midiaNome, midiaLegenda, midiaSha string
	if alteracao.Midia != nil {
		midiaID = alteracao.Midia.ID
		midiaTipo = string(alteracao.Midia.Tipo)
		midiaNome = alteracao.Midia.Nome
		midiaLegenda = alteracao.Midia.Legenda
		midiaSha = alteracao.Midia.Sha256
	}

	var conversaID string
	err := tx.QueryRow(ctx, `
		update mensagem
		set tipo = $2, corpo = $3, midia_id = $4, midia_tipo = $5, midia_nome = $6,
		    midia_legenda = $7, midia_sha256 = $8, edited_at = now()
		where wamid = $1 and deleted_at is null
		returning conversa_id`,
		alteracao.Alvo, alteracao.TipoDoConteudo, nulo(alteracao.Texto), nulo(midiaID),
		nulo(midiaTipo), nulo(midiaNome), nulo(midiaLegenda), nulo(midiaSha)).Scan(&conversaID)
	if errors.Is(err, pgx.ErrNoRows) {
		// Não temos essa mensagem — anterior ao nosso registro, ou já excluída. Não há o que
		// corrigir, e criar a linha seria inventar mensagem que ninguém viu.
		return nil
	}
	if err != nil {
		return fmt.Errorf("editar a mensagem: %w", err)
	}
	avisos.add(EventoConversaMensagem, conversaID)
	return registrarAuditoria(ctx, tx, AuditEvent{Acao: ActionMessageEdited, Alvo: alteracao.Alvo})
}

// excluirMensagem tira o conteúdo e **deixa a linha**: o histórico mostra que houve mensagem ali,
// e nunca o texto que o usuário apagou. A escolha fica: ela é a chave do fluxo, e não conteúdo.
func excluirMensagem(ctx context.Context, tx pgx.Tx, alteracao whatsapp.AlteracaoDeMensagem, avisos *eventos) error {
	var conversaID string
	err := tx.QueryRow(ctx, `
		update mensagem
		set corpo = null, midia_id = null, midia_tipo = null, midia_nome = null,
		    midia_legenda = null, midia_sha256 = null, deleted_at = now()
		where wamid = $1 and deleted_at is null
		returning conversa_id`, alteracao.Alvo).Scan(&conversaID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("excluir a mensagem: %w", err)
	}
	avisos.add(EventoConversaMensagem, conversaID)
	return registrarAuditoria(ctx, tx, AuditEvent{Acao: ActionMessageRevoked, Alvo: alteracao.Alvo})
}

// reagirMensagem grava a reação sobre a mensagem reagida. A remoção chega como o mesmo objeto
// **sem** `emoji`, e é isso que fica: a linha existe e o emoji é vazio, porque remover também é
// sinal.
func reagirMensagem(ctx context.Context, tx pgx.Tx, alteracao whatsapp.AlteracaoDeMensagem, recebidoEm time.Time, avisos *eventos) error {
	ocorrido := alteracao.Quando
	if ocorrido.IsZero() {
		ocorrido = recebidoEm
	}

	var mensagemID, conversaID string
	err := tx.QueryRow(ctx, `select id, conversa_id from mensagem where wamid = $1`, alteracao.Alvo).Scan(&mensagemID, &conversaID)
	if errors.Is(err, pgx.ErrNoRows) {
		// Reação a mensagem que não temos — anterior ao nosso registro. Não há onde pendurar o
		// sinal, e criar a mensagem aqui seria inventar uma que ninguém viu.
		return nil
	}
	if err != nil {
		return fmt.Errorf("achar a mensagem reagida: %w", err)
	}

	id, err := uuid.NewV7()
	if err != nil {
		return fmt.Errorf("gerar id da reação: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		insert into reaction (id, mensagem_id, emoji, reacted_at)
		values ($1, $2, $3, $4)
		on conflict (mensagem_id) do update
		set emoji = excluded.emoji, reacted_at = excluded.reacted_at`,
		id.String(), mensagemID, nulo(alteracao.Emoji), ocorrido); err != nil {
		return fmt.Errorf("gravar a reação: %w", err)
	}
	avisos.add(EventoConversaMensagem, conversaID)

	// O emoji não entra no registro: é sinal do usuário, e a trilha não guarda conteúdo (ADR-019).
	motivo := "reaction"
	if alteracao.Emoji == "" {
		motivo = "reaction_removed"
	}
	return registrarAuditoria(ctx, tx, AuditEvent{
		Acao: ActionMessageReacted, Alvo: alteracao.Alvo, Motivo: motivo,
	})
}
