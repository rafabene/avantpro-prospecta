package store

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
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

// registrarAuditoria grava na transação do ato: em ação privilegiada, a linha entra na mesma
// transação, para não existir ato sem prova. Cada linha da trilha também vira um evento de tempo
// real (#209) — é o que mantém a tela do admin viva —, e o evento sai **na mesma transação**: a
// linha e o aviso nascem juntos, ou nenhum dos dois.
func registrarAuditoria(ctx context.Context, tx pgx.Tx, e AuditEvent) error {
	id, err := uuid.NewV7()
	if err != nil {
		return fmt.Errorf("gerar id da auditoria: %w", err)
	}

	var ator any
	if e.AtorID != "" {
		ator = e.AtorID
	}

	_, err = tx.Exec(ctx, `
		insert into audit_log (id, actor_id, action, target, reason, request_id)
		values ($1, $2, $3, $4, $5, $6)`,
		id.String(), ator, e.Acao, e.Alvo, e.Motivo, e.RequestID)
	if err != nil {
		return fmt.Errorf("registrar auditoria: %w", err)
	}
	return registrarEvento(ctx, tx, EventoAuditoriaRegistro, "")
}

// RecordAudit grava um ato isolado — negativa e falha de login, onde o ato já foi negado e não há
// transação a acompanhar. A transação aqui é só desta gravação: a linha da trilha e o evento saem
// juntos, e o lock de ordem dos eventos é tomado sob ela (com o pool, cada `Exec` seria uma
// transação própria, e o lock não valeria nada).
func (p *Postgres) RecordAudit(ctx context.Context, e AuditEvent) error {
	tx, err := p.Pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("abrir a transação da auditoria: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if err := registrarAuditoria(ctx, tx, e); err != nil {
		return err
	}
	return tx.Commit(ctx)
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
	// ConversaID é a conversa da mensagem **resolvida na leitura** do wamid que está em `Alvo`, e
	// é conveniência de navegação: a trilha grava o wamid, e a tela precisa do id da conversa para
	// linkar. Nulo quando a linha não é de mensagem — ou quando a mensagem não está entre as nossas.
	ConversaID *string
	Motivo     string
	CriadoEm   time.Time
}

// PosicaoNaTrilha é a chave da ordem da trilha: o instante do registro e o id, que desempata os
// do mesmo instante. O cursor cobre os dois porque `created_at` é o `now()` da transação — dois
// escritores simultâneos podem ter instantes fora da ordem do id, e um cursor só por id pularia
// ou repetiria linha.
type PosicaoNaTrilha struct {
	CriadoEm time.Time
	ID       string
}

// AuditFiltro recorta a leitura. Campo vazio não filtra. `Apos` é o cursor da página: a
// página começa depois dele, do mais recente para o mais antigo.
type AuditFiltro struct {
	AtorID string
	Acao   string
	Limit  int
	Apos   *PosicaoNaTrilha
}

// ListAudit devolve a página, o total do filtro e o cursor da próxima página — nulo na última,
// do mais recente ao mais antigo. A leitura é da trilha inteira: não há filtro por ator que
// esconda a falha de login sem ator. A página é por **chave**, e não por deslocamento: a trilha
// cresce o tempo todo, e uma chave nova no meio não empurra linha de uma página para a outra.
func (p *Postgres) ListAudit(ctx context.Context, f AuditFiltro) ([]AuditEntry, int, *PosicaoNaTrilha, error) {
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
		return nil, 0, nil, fmt.Errorf("contar auditoria: %w", err)
	}

	// O id desempata: dois eventos no mesmo instante mantêm ordem estável entre páginas. O alvo
	// pode ser um id de usuário (criar, desativar, reativar, trocar papel) ou um valor técnico
	// (caminho, número, wamid); o join resolve o primeiro caso e deixa o resto nulo. O motivo
	// segue a mesma regra: na expiração da posse, é o id de quem a tinha.
	//
	// Nas ações de mensagem o alvo é o wamid, e a mensagem sabe a conversa: mais um join a
	// resolve, para a tela levar a linha até lá. O join é restrito às ações de mensagem — nas
	// demais o alvo nunca é um wamid —, e a lista sai das constantes para a leitura acompanhar a
	// gravação.
	args = append(args, ActionMessageEdited, ActionMessageRevoked, ActionMessageReacted)
	var aposEm *time.Time
	var aposID *string
	if f.Apos != nil {
		aposEm, aposID = &f.Apos.CriadoEm, &f.Apos.ID
	}
	// O `limit` é um a mais que a página: é o que diz se há mais, sem contar de novo. A chave do
	// cursor é o par (instante, id), na mesma ordem do `order by`.
	limite := f.Limit + 1
	paginaArgs := append(append([]any{}, args...), aposEm, aposID, limite)
	consulta := fmt.Sprintf(`
		select a.id, a.actor_id, u.email, alvo.email, motivo.email, a.action, a.target, a.reason, a.created_at, m.conversa_id
		from audit_log a
		left join app_user u on u.id = a.actor_id
		left join app_user alvo on alvo.id::text = a.target
		left join app_user motivo on motivo.id::text = a.reason
		left join mensagem m on m.wamid = a.target and a.action in ($%d, $%d, $%d)
		%s
		  and ($%d::timestamptz is null or (a.created_at, a.id) < ($%d, $%d::uuid))
		order by a.created_at desc, a.id desc
		limit $%d`, len(args)-2, len(args)-1, len(args), onde, len(args)+1, len(args)+1, len(args)+2, len(args)+3)

	rows, err := p.Pool.Query(ctx, consulta, paginaArgs...)
	if err != nil {
		return nil, 0, nil, fmt.Errorf("listar auditoria: %w", err)
	}
	defer rows.Close()

	eventos := make([]AuditEntry, 0, limite)
	for rows.Next() {
		var e AuditEntry
		if err := rows.Scan(&e.ID, &e.AtorID, &e.AtorEmail, &e.AlvoEmail, &e.MotivoEmail, &e.Acao, &e.Alvo, &e.Motivo, &e.CriadoEm, &e.ConversaID); err != nil {
			return nil, 0, nil, fmt.Errorf("ler auditoria: %w", err)
		}
		eventos = append(eventos, e)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, nil, fmt.Errorf("listar auditoria: %w", err)
	}

	var proximo *PosicaoNaTrilha
	if f.Limit > 0 && len(eventos) > f.Limit {
		eventos = eventos[:f.Limit]
		ultimo := eventos[len(eventos)-1]
		proximo = &PosicaoNaTrilha{CriadoEm: ultimo.CriadoEm, ID: ultimo.ID}
	}
	return eventos, total, proximo, nil
}
