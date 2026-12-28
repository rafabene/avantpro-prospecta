package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// ErrEmailInUse indica e-mail já cadastrado; a unicidade é do banco, não do código.
var ErrEmailInUse = errors.New("email already in use")

// ErrUltimoAdmin indica que a mudança deixaria o sistema sem nenhum admin ativo. É regra,
// não falha: a API responde 409 e a conta fica como estava.
var ErrUltimoAdmin = errors.New("nao resta admin ativo")

// papelAdmin é o valor do CHECK de app_user que a regra do último admin protege.
const papelAdmin = "admin"

// User é a linha de app_user que o login precisa.
type User struct {
	ID                 string
	Email              string
	PasswordHash       string
	Role               string
	Active             bool
	MustChangePassword bool
	// LastLoginAt é nulo enquanto a pessoa nunca entrou. A linha da sessão não serve: ela
	// nasce no login e morre no logout, então não responde "quando entrou pela última vez".
	LastLoginAt *time.Time
}

// UserByEmail devolve ErrNotFound quando o e-mail não existe. Quem chama não distingue
// isso de senha errada na resposta (ADR-018).
func (p *Postgres) UserByEmail(ctx context.Context, email string) (User, error) {
	var u User
	err := p.Pool.QueryRow(ctx, `
		select id, email, password_hash, role, active, must_change_password, last_login_at
		from app_user
		where email = $1`, email).
		Scan(&u.ID, &u.Email, &u.PasswordHash, &u.Role, &u.Active, &u.MustChangePassword, &u.LastLoginAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrNotFound
	}
	if err != nil {
		return User{}, fmt.Errorf("find user: %w", err)
	}
	return u, nil
}

// UserByID é o caminho das ações sobre um usuário já identificado (reset, troca de senha).
func (p *Postgres) UserByID(ctx context.Context, id string) (User, error) {
	var u User
	err := p.Pool.QueryRow(ctx, `
		select id, email, password_hash, role, active, must_change_password, last_login_at
		from app_user
		where id = $1`, id).
		Scan(&u.ID, &u.Email, &u.PasswordHash, &u.Role, &u.Active, &u.MustChangePassword, &u.LastLoginAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrNotFound
	}
	if err != nil {
		return User{}, fmt.Errorf("find user by id: %w", err)
	}
	return u, nil
}

// UserFiltro recorta a lista de usuários. Papel vazio não filtra; `Ativo` nulo não filtra
// — o serviço precisa distinguir "não mandou filtro" de "quer só os desativados".
type UserFiltro struct {
	Role  string
	Ativo *bool
	Limit int
	// Apos é o e-mail da última linha lida: a página começa **depois** dele, e vazio é a
	// primeira. O e-mail é único e estável, e é a ordem — por isso ele é a chave do cursor.
	Apos string
}

// condicoesDeUsuario monta o WHERE em dados: cada filtro presente vira um parâmetro, e o
// valor nunca vira SQL — coluna é sempre nome nosso, valor é sempre parâmetro. O `apos` fica
// de fora daqui: ele recorta a página, não o total, que é do filtro inteiro.
func condicoesDeUsuario(f UserFiltro) (string, []any) {
	onde := "where true"
	var args []any
	if f.Role != "" {
		args = append(args, f.Role)
		onde += fmt.Sprintf(" and role = $%d", len(args))
	}
	if f.Ativo != nil {
		args = append(args, *f.Ativo)
		onde += fmt.Sprintf(" and active = $%d", len(args))
	}
	return onde, args
}

// ListUsers devolve a página, o total do filtro e o cursor da próxima página — nulo na
// última. O total é do filtro, e não do que sobra depois do cursor: a tela mostra "N de M" do
// que ela pediu. A página é por **chave**, e não por deslocamento: o e-mail é único e estável,
// e é a ordem — usuário criado no meio não empurra linha de uma página para a outra.
func (p *Postgres) ListUsers(ctx context.Context, f UserFiltro) ([]User, int, *string, error) {
	onde, args := condicoesDeUsuario(f)

	var total int
	if err := p.Pool.QueryRow(ctx, `select count(*) from app_user `+onde, args...).Scan(&total); err != nil {
		return nil, 0, nil, fmt.Errorf("contar usuários: %w", err)
	}

	// A comparação é a mesma collation do `order by email`, então a chave casa com a ordem
	// exatamente. O `limit` é um a mais que a página: é o que diz se há mais, sem contar de novo.
	var apos *string
	if f.Apos != "" {
		apos = &f.Apos
	}
	limite := f.Limit + 1
	paginaArgs := append(append([]any{}, args...), apos, limite)
	consulta := fmt.Sprintf(`
		select id, email, role, active, last_login_at
		from app_user %s
		  and ($%d::text is null or email > $%d)
		order by email
		limit $%d`, onde, len(args)+1, len(args)+1, len(args)+2)

	rows, err := p.Pool.Query(ctx, consulta, paginaArgs...)
	if err != nil {
		return nil, 0, nil, fmt.Errorf("listar usuários: %w", err)
	}
	defer rows.Close()

	// A lista não lê o hash da senha: o que não se usa não se carrega.
	usuarios := make([]User, 0, limite)
	for rows.Next() {
		var u User
		if err := rows.Scan(&u.ID, &u.Email, &u.Role, &u.Active, &u.LastLoginAt); err != nil {
			return nil, 0, nil, fmt.Errorf("ler usuário: %w", err)
		}
		usuarios = append(usuarios, u)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, nil, fmt.Errorf("listar usuários: %w", err)
	}

	var proximo *string
	if f.Limit > 0 && len(usuarios) > f.Limit {
		usuarios = usuarios[:f.Limit]
		email := usuarios[len(usuarios)-1].Email
		proximo = &email
	}
	return usuarios, total, proximo, nil
}

// AlteracaoDeUsuario é a atualização parcial (ADR-018): campo nulo não muda. Pelo menos um
// chega preenchido — o handler recusa corpo vazio antes de chegar aqui.
type AlteracaoDeUsuario struct {
	Role   *string
	Active *bool
}

// UpdateUser troca papel e (des)ativa em uma transação, com a prova junto. Desativar revoga
// as sessões na hora, e a conta nunca é apagada: o autor precisa continuar resolvível na
// auditoria. A regra do último admin protege o sistema de ficar sem quem o administre.
func (p *Postgres) UpdateUser(ctx context.Context, id string, alt AlteracaoDeUsuario, autor AuditEvent) (User, error) {
	tx, err := p.Pool.Begin(ctx)
	if err != nil {
		return User{}, fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// A linha é travada até o fim: entre ler o papel e gravar, ninguém muda o mesmo usuário.
	var atual User
	err = tx.QueryRow(ctx, `
		select id, email, role, active, last_login_at
		from app_user where id = $1 for update`, id).
		Scan(&atual.ID, &atual.Email, &atual.Role, &atual.Active, &atual.LastLoginAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrNotFound
	}
	if err != nil {
		return User{}, fmt.Errorf("achar usuário para atualizar: %w", err)
	}

	novoPapel := atual.Role
	if alt.Role != nil {
		novoPapel = *alt.Role
	}
	novoAtivo := atual.Active
	if alt.Active != nil {
		novoAtivo = *alt.Active
	}

	// Só a conta que **era** admin ativo e deixa de ser (rebaixada ou desativada) dispara a
	// checagem. Promover não tira admin de ninguém.
	if atual.Role == papelAdmin && atual.Active && (novoPapel != papelAdmin || !novoAtivo) {
		var admins int
		if err := tx.QueryRow(ctx, `select count(*) from app_user where role = $1 and active`, papelAdmin).Scan(&admins); err != nil {
			return User{}, fmt.Errorf("contar admins: %w", err)
		}
		if admins <= 1 {
			return User{}, ErrUltimoAdmin
		}
	}

	if _, err := tx.Exec(ctx, `update app_user set role = $2, active = $3 where id = $1`, id, novoPapel, novoAtivo); err != nil {
		return User{}, fmt.Errorf("atualizar usuário: %w", err)
	}

	// Desativar derruba as sessões de quem foi desativado. A resolução de sessão já recusa
	// conta inativa, mas apagar a linha é a revogação explícita que a tela promete.
	if atual.Active && !novoAtivo {
		if _, err := tx.Exec(ctx, `delete from session where user_id = $1`, id); err != nil {
			return User{}, fmt.Errorf("revogar sessões: %w", err)
		}
	}

	// Um evento por mudança de fato: trocar papel e desativar no mesmo pedido são dois atos.
	if alt.Role != nil && *alt.Role != atual.Role {
		if err := registrarAuditoria(ctx, tx, AuditEvent{
			AtorID: autor.AtorID, Acao: ActionUserRoleChanged, Alvo: id,
			// O detalhe diz **o que** mudou, e não só que mudou: "Papel alterado" sem o de→para
			// deixaria a linha sem a informação que o leitor procura. O formato (`papel → papel`)
			// é o mesmo que a tela lê para trocar cada lado pelo rótulo do papel.
			Motivo:    atual.Role + " → " + *alt.Role,
			RequestID: autor.RequestID,
		}); err != nil {
			return User{}, err
		}
	}
	if alt.Active != nil && *alt.Active != atual.Active {
		acao := ActionUserDeactivated
		if novoAtivo {
			acao = ActionUserReactivated
		}
		if err := registrarAuditoria(ctx, tx, AuditEvent{
			AtorID: autor.AtorID, Acao: acao, Alvo: id, RequestID: autor.RequestID,
		}); err != nil {
			return User{}, err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return User{}, fmt.Errorf("commit: %w", err)
	}

	atual.Role = novoPapel
	atual.Active = novoAtivo
	return atual, nil
}

// UpdateLastLogin marca o acesso. Fica fora da transação da sessão de propósito: o login já
// aconteceu, e falhar aqui não pode desfazer uma sessão válida.
func (p *Postgres) UpdateLastLogin(ctx context.Context, userID string, quando time.Time) error {
	tag, err := p.Pool.Exec(ctx, `update app_user set last_login_at = $2 where id = $1`, userID, quando)
	if err != nil {
		return fmt.Errorf("update last login: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ChangePassword troca a senha, revoga **todas** as sessões do usuário e registra a
// auditoria numa transação só. Senha trocada com sessão viva é a troca que não aconteceu, e
// ato sem prova não existe: falha em qualquer passo desfaz os outros.
func (p *Postgres) ChangePassword(ctx context.Context, userID, passwordHash string, mustChangePassword bool, auditoria *AuditEvent) error {
	tx, err := p.Pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	tag, err := tx.Exec(ctx, `
		update app_user
		set password_hash = $2, must_change_password = $3
		where id = $1`,
		userID, passwordHash, mustChangePassword)
	if err != nil {
		return fmt.Errorf("change password: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}

	if _, err := tx.Exec(ctx, `delete from session where user_id = $1`, userID); err != nil {
		return fmt.Errorf("revoke sessions: %w", err)
	}

	if auditoria != nil {
		if err := registrarAuditoria(ctx, tx, *auditoria); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// CreateUser insere o usuário já com senha temporária e troca obrigatória, e grava a
// auditoria **na mesma transação**: ato sem prova não existe, então auditoria que falha
// desfaz o cadastro. E-mail repetido vem do banco como ErrEmailInUse, para o handler
// responder EMAIL_EM_USO.
func (p *Postgres) CreateUser(ctx context.Context, u User, passwordHash string, auditoria *AuditEvent) error {
	tx, err := p.Pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	_, err = tx.Exec(ctx, `
		insert into app_user (id, email, password_hash, role, active, must_change_password)
		values ($1, $2, $3, $4, true, $5)`,
		u.ID, u.Email, passwordHash, u.Role, u.MustChangePassword)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "uniq_app_user_email" {
		return ErrEmailInUse
	}
	if err != nil {
		return fmt.Errorf("create user: %w", err)
	}

	if auditoria != nil {
		if err := registrarAuditoria(ctx, tx, *auditoria); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// UpdatePassword grava só o hash e a marca de troca obrigatória — é o rehash no login, que
// não muda a senha e por isso não revoga sessão nenhuma.
func (p *Postgres) UpdatePassword(ctx context.Context, userID, passwordHash string, mustChangePassword bool, auditoria *AuditEvent) error {
	tx, err := p.Pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	tag, err := tx.Exec(ctx, `
		update app_user
		set password_hash = $2, must_change_password = $3
		where id = $1`,
		userID, passwordHash, mustChangePassword)
	if err != nil {
		return fmt.Errorf("update password: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}

	if auditoria != nil {
		if err := registrarAuditoria(ctx, tx, *auditoria); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}
