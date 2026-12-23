package store

import (
	"context"
	"fmt"
	"time"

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
	// Mudar o papel e (des)ativar uma conta são atos de administração distintos: o rebaixamento
	// tira poder sem tirar o acesso, a desativação tira o acesso. A reativação fecha o ciclo, e
	// sem ela a trilha contaria metade da história.
	ActionUserRoleChanged = "user_role_changed"
	ActionUserDeactivated = "user_deactivated"
	ActionUserReactivated = "user_reactivated"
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

// AuditEntry é uma linha da trilha na leitura da administração. Ator e alvo vêm resolvidos
// para o e-mail quando são usuários — a trilha guarda o id, e quem lê precisa saber de quem
// se trata; não há PII de contato aqui.
type AuditEntry struct {
	ID        string
	AtorID    *string
	AtorEmail *string
	AlvoEmail *string
	// MotivoEmail resolve o motivo que é id de usuário: a expiração da posse não tem ator, e é
	// o motivo que diz de quem a conversa saiu.
	MotivoEmail *string
	Acao        string
	Alvo        string
	Motivo      string
	CriadoEm    time.Time
}

// AuditFiltro recorta a leitura. Campo vazio não filtra.
type AuditFiltro struct {
	AtorID string
	Acao   string
	Limit  int
	Offset int
}

// ListAudit devolve a página e o total do filtro, do mais recente ao mais antigo. A leitura
// é da trilha inteira: não há filtro por ator que esconda a falha de login sem ator.
func (p *Postgres) ListAudit(ctx context.Context, f AuditFiltro) ([]AuditEntry, int, error) {
	onde := "where true"
	var args []any
	if f.AtorID != "" {
		args = append(args, f.AtorID)
		onde += fmt.Sprintf(" and a.actor_id = $%d", len(args))
	}
	if f.Acao != "" {
		args = append(args, f.Acao)
		onde += fmt.Sprintf(" and a.action = $%d", len(args))
	}

	var total int
	if err := p.Pool.QueryRow(ctx, `select count(*) from audit_log a `+onde, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("contar auditoria: %w", err)
	}

	// O id desempata: dois eventos no mesmo milissegundo mantêm ordem estável entre páginas.
	// O alvo pode ser um id de usuário (criar, desativar, reativar, trocar papel) ou um valor
	// técnico (caminho, número, wamid); o join resolve o primeiro caso e deixa o resto nulo. O
	// motivo segue a mesma regra: na expiração da posse, é o id de quem a tinha.
	consulta := fmt.Sprintf(`
		select a.id, a.actor_id, u.email, alvo.email, motivo.email, a.action, a.target, a.reason, a.created_at
		from audit_log a
		left join app_user u on u.id = a.actor_id
		left join app_user alvo on alvo.id::text = a.target
		left join app_user motivo on motivo.id::text = a.reason
		%s
		order by a.created_at desc, a.id desc
		limit $%d offset $%d`, onde, len(args)+1, len(args)+2)
	args = append(args, f.Limit, f.Offset)

	rows, err := p.Pool.Query(ctx, consulta, args...)
	if err != nil {
		return nil, 0, fmt.Errorf("listar auditoria: %w", err)
	}
	defer rows.Close()

	eventos := make([]AuditEntry, 0, f.Limit)
	for rows.Next() {
		var e AuditEntry
		if err := rows.Scan(&e.ID, &e.AtorID, &e.AtorEmail, &e.AlvoEmail, &e.MotivoEmail, &e.Acao, &e.Alvo, &e.Motivo, &e.CriadoEm); err != nil {
			return nil, 0, fmt.Errorf("ler auditoria: %w", err)
		}
		eventos = append(eventos, e)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("listar auditoria: %w", err)
	}
	return eventos, total, nil
}

// pgxExecutor é o que o pool e a transação têm em comum: o registro de auditoria não
// precisa saber em qual dos dois está.
type pgxExecutor interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}
