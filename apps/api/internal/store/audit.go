package store

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
)

// Ações auditadas. O valor é estável: é por ele que a leitura da auditoria filtra, e ele
// não acompanha o nome da rota.
const (
	ActionUserCreated       = "user_created"
	ActionUserPasswordReset = "user_password_reset"
	// Duas ações, não uma: a troca do primeiro acesso é a prova de que a senha temporária
	// foi substituída — o controle que a ADR-018 exige e que, sem registro, ninguém prova.
	ActionPasswordChanged            = "password_changed"
	ActionFirstAccessPasswordChanged = "first_access_password_changed"
	ActionLoginSucceeded             = "login_succeeded"
	ActionLoginFailed                = "login_failed"
	// A negativa é uma família: o mesmo 403 tem causas diferentes, e a auditoria precisa
	// distinguir "papel sem a ação" de "CSRF inválido" — o código da resposta diz qual.
	ActionForbidden                = "forbidden"
	ActionForbiddenCSRF            = "forbidden_csrf"
	ActionForbiddenOrigin          = "forbidden_origin"
	ActionForbiddenPasswordPending = "forbidden_password_change_pending"
	// A entrega do provedor com assinatura inválida é tentativa de entrar pela porta do canal:
	// o padrão de integração manda auditar falha de assinatura de webhook. Sem ator — quem
	// entrega não é usuário nosso — e o alvo é a origem da conexão.
	ActionWebhookSignatureInvalid = "webhook_signature_invalid"
	// O ciclo de vida da conta do número: a conexão caiu, voltou, ou mudou por um evento que não
	// é de conexão (restrição, verificação). Três ações porque são três leituras diferentes na
	// trilha — e a que não move o estado também interessa a quem opera.
	ActionChannelDisconnected  = "channel_disconnected"
	ActionChannelConnected     = "channel_connected"
	ActionChannelAccountUpdate = "channel_account_update"
	// O que o contato fez com uma mensagem que já estava na thread. Sem conteúdo no registro: a
	// edição guarda que houve, e não o texto corrigido (ADR-019).
	ActionMessageEdited  = "message_edited"
	ActionMessageRevoked = "message_revoked"
	ActionMessageReacted = "message_reacted"
)

// AuditEvent é o que a auditoria guarda: ato, alvo e motivo (ADR-018, ADR-019). Não cabe
// aqui conteúdo de conversa, telefone, nome ou e-mail em claro.
type AuditEvent struct {
	// AtorID é vazio quando não há ator: falha de login.
	AtorID    string
	Acao      string
	Alvo      string
	Motivo    string
	RequestID string
}

// registrarAuditoria usa o executor recebido: em ação privilegiada, a gravação entra na
// mesma transação do ato, para não existir ato sem prova.
func registrarAuditoria(ctx context.Context, q pgxExecutor, e AuditEvent) error {
	id, err := uuid.NewV7()
	if err != nil {
		return fmt.Errorf("gerar id da auditoria: %w", err)
	}

	var ator any
	if e.AtorID != "" {
		ator = e.AtorID
	}

	_, err = q.Exec(ctx, `
		insert into audit_log (id, actor_id, action, target, reason, request_id)
		values ($1, $2, $3, $4, $5, $6)`,
		id.String(), ator, e.Acao, e.Alvo, e.Motivo, e.RequestID)
	if err != nil {
		return fmt.Errorf("registrar auditoria: %w", err)
	}
	return nil
}

// RecordAudit grava um evento isolado — negativa e falha de login, onde o ato já foi
// negado e não há transação a acompanhar.
func (p *Postgres) RecordAudit(ctx context.Context, e AuditEvent) error {
	return registrarAuditoria(ctx, p.Pool, e)
}

// pgxExecutor é o que o pool e a transação têm em comum: o registro de auditoria não
// precisa saber em qual dos dois está.
type pgxExecutor interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}
