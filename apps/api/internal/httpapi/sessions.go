package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"net/mail"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/labstack/echo/v4"

	"github.com/rafabene/avantpro-prospecta/apps/api/internal/api"
	"github.com/rafabene/avantpro-prospecta/apps/api/internal/auth"
	"github.com/rafabene/avantpro-prospecta/apps/api/internal/store"
)

// maxEmailBytes é o teto prático de um endereço (RFC 5321).
const maxEmailBytes = 254

// sessionCookieName uses the __Host- prefix: Secure, Path=/ and no Domain, so a
// subdomain cannot overwrite the session cookie.
const sessionCookieName = "__Host-session"

// sessionContextKey carrega a sessão resolvida no contexto da requisição.
const sessionContextKey = "session"

// csrfHeaderName é onde o front reenvia o token de CSRF; csrfCookieName é de onde ele lê.
// O cookie repete o `__Host-` da sessão, mas **não** é HttpOnly: o front precisa lê-lo.
const (
	csrfHeaderName = "X-CSRF-Token"
	csrfCookieName = "__Host-csrf"
)

// Users é o que a API precisa do banco para login, senha e cadastro. A auditoria entra na
// mesma chamada de quem muda estado privilegiado: assim não existe ato sem prova.
type Users interface {
	UserByEmail(ctx context.Context, email string) (store.User, error)
	UserByID(ctx context.Context, id string) (store.User, error)
	CreateUser(ctx context.Context, u store.User, passwordHash string, auditoria *store.AuditEvent) error
	UpdatePassword(ctx context.Context, userID, passwordHash string, mustChangePassword bool, auditoria *store.AuditEvent) error
	ChangePassword(ctx context.Context, userID, passwordHash string, mustChangePassword bool, auditoria *store.AuditEvent) error
	UpdateLastLogin(ctx context.Context, userID string, quando time.Time) error
	ListUsers(ctx context.Context, filtro store.UserFiltro) ([]store.User, int, *string, error)
	UpdateUser(ctx context.Context, id string, alt store.AlteracaoDeUsuario, autor store.AuditEvent) (store.User, error)
}

// Auditoria é o que a API grava para prova — ato, alvo e motivo, sem PII — e o que lê na
// tela da administração.
type Auditoria interface {
	RecordAudit(ctx context.Context, e store.AuditEvent) error
	ListAudit(ctx context.Context, filtro store.AuditFiltro) ([]store.AuditEntry, int, *store.PosicaoNaTrilha, error)
}

type authenticator struct {
	users    Users
	sessions *auth.SessionService
	audit    Auditoria
	// conversas é a posse da conversa na inbox (ADR-005).
	conversas Conversas
	// politica é a política da escola (#228): o horário e o SLA, lidos a cada requisição.
	politica Politica
	// playbook é o roteiro da escola como dado (ADR-024): a leitura única e o `PUT` do conjunto.
	playbook Playbook
	// leads é a qualificação (#265): o aluno, o funil do contato e quem escreve.
	leads Leads
	// janela é a consulta ao canal; nula sem canal ligado, e aí vale a regra local.
	janela ConsultaDeJanela
	// envio é a porta de envio do canal; nula sem canal ligado, e aí o envio responde `503`.
	envio EnvioDoCanal
	// templates é o catálogo do canal; nulo sem canal ligado, e aí o catálogo responde `503`.
	templates CatalogoDoCanal
	// custosDoTemplate é o preço estimado por categoria, em centavos, vindo da configuração
	// (ADR-001); categoria fora do mapa não tem preço conhecido.
	custosDoTemplate map[string]int
	// eventos é o que o SSE lê; avisos acorda os streams (nil: o stream confere só no pulso).
	eventos  Eventos
	avisos   *Avisos
	throttle *auth.LoginThrottle
	duration time.Duration
	// ttlDaPosse é quanto a posse da conversa vale sem heartbeat (ADR-005), vindo da configuração:
	// o valor de produção vive no `.env`, e o e2e o encurta para provar a expiração.
	ttlDaPosse time.Duration
	logger     *slog.Logger
	// origemPermitida é a allowlist de um valor só: a origem do front (ADR-018).
	origemPermitida string
	// fuso é o `SCHOOL_TIMEZONE`: o relógio da escola que mede a espera útil e o "está aberto?"
	// (ADR-005). A lista da inbox o usa para derivar o SLA estourado, e as pendências derivadas
	// para contar a espera (F0.7).
	fuso *time.Location
}

// auditar grava e, falhando, grita no log. Para negativa e falha de login o ato já foi
// recusado: derrubar a resposta não desfaz nada e esconde a causa real. Para ação
// privilegiada a gravação vai na transação do ato, e não por aqui.
func (a *authenticator) auditar(ctx context.Context, c echo.Context, e store.AuditEvent) {
	e = eventoComContexto(c, e)
	if err := a.audit.RecordAudit(ctx, e); err != nil {
		a.logger.ErrorContext(ctx, "falha ao registrar auditoria", "error", err, "action", e.Acao)
	}
}

// eventoComContexto completa o evento com o request_id: é ele que cruza a auditoria com o
// log da requisição.
func eventoComContexto(c echo.Context, e store.AuditEvent) store.AuditEvent {
	e.RequestID = c.Response().Header().Get(echo.HeaderXRequestID)
	return e
}

// atorDaSessao devolve o id de quem pediu, para a auditoria não depender do corpo.
func atorDaSessao(c echo.Context) string {
	if sessao, ok := sessaoDoContexto(c); ok {
		return sessao.UserID
	}
	return ""
}

// createSession atende POST /api/v1/login.
func (a *authenticator) createSession(c echo.Context) error {
	var body api.CreateSessionJSONBody
	if err := c.Bind(&body); err != nil {
		return problem(c, http.StatusBadRequest, "VALIDATION_FAILED", "Não foi possível ler os dados enviados.")
	}

	email := strings.TrimSpace(body.Email)
	if !validEmail(email) || !validPassword(body.Password) {
		return problem(c, http.StatusBadRequest, "VALIDATION_FAILED", "Confira o e-mail e a senha (a senha tem no mínimo 12 caracteres).")
	}

	ctx := c.Request().Context()
	ip := c.RealIP()

	// Barra antes do Argon2: gastar hash numa conta já em espera é DoS de graça.
	if espera := a.throttle.RetryAfter(email, ip); espera > 0 {
		c.Response().Header().Set("Retry-After", strconv.Itoa(segundosParaEspera(espera)))
		return problem(c, http.StatusTooManyRequests, "TOO_MANY_ATTEMPTS", "Muitas tentativas. Espere um pouco e tente de novo.")
	}

	usuario, err := a.users.UserByEmail(ctx, email)
	if errors.Is(err, store.ErrNotFound) {
		// Hash de um valor falso para e-mail inexistente custar o mesmo que senha errada.
		auth.VerifyPassword(body.Password, auth.DummyPasswordHash())
		a.falhaDeLogin(ctx, c, email, ip)
		return problem(c, http.StatusUnauthorized, "UNAUTHENTICATED", "E-mail ou senha inválidos.")
	}
	if err != nil {
		a.logger.ErrorContext(ctx, "falha ao buscar usuário no login", "error", err)
		return problem(c, http.StatusInternalServerError, "INTERNAL", "Não foi possível iniciar a sessão.")
	}

	if !auth.VerifyPassword(body.Password, usuario.PasswordHash) || !usuario.Active {
		a.falhaDeLogin(ctx, c, email, ip)
		return problem(c, http.StatusUnauthorized, "UNAUTHENTICATED", "E-mail ou senha inválidos.")
	}

	if auth.PasswordHashNeedsRehash(usuario.PasswordHash) {
		novoHash, err := auth.HashPassword(body.Password)
		if err == nil {
			// Rehash não é ação privilegiada: não entra auditoria.
			err = a.users.UpdatePassword(ctx, usuario.ID, novoHash, usuario.MustChangePassword, nil)
		}
		if err != nil {
			a.logger.ErrorContext(ctx, "falha ao rehash da senha no login", "error", err)
			return problem(c, http.StatusInternalServerError, "INTERNAL", "Não foi possível iniciar a sessão.")
		}
	}

	// Login com sessão existente é rotação: o token anterior para de funcionar e o
	// navegador recebe cookie novo.
	if previous := sessionTokenFromCookie(c); previous != "" {
		if err := a.sessions.Revoke(ctx, previous); err != nil && !errors.Is(err, auth.ErrInvalidSession) {
			a.logger.ErrorContext(ctx, "falha ao revogar sessão anterior no login", "error", err)
			return problem(c, http.StatusInternalServerError, "INTERNAL", "Não foi possível iniciar a sessão.")
		}
	}

	token, csrf, err := a.sessions.Create(ctx, usuario.ID, usuario.Role, usuario.MustChangePassword)
	if err != nil {
		a.logger.ErrorContext(ctx, "falha ao criar sessão", "error", err)
		return problem(c, http.StatusInternalServerError, "INTERNAL", "Não foi possível iniciar a sessão.")
	}

	a.throttle.Reset(email)
	a.setSessionCookie(c, token)
	a.setCSRFCookie(c, csrf)

	// O acesso vira linha do tempo — a linha da sessão não serve, porque é apagada no
	// logout. Falhar aqui não desfaz o login que já aconteceu.
	a.auditar(ctx, c, store.AuditEvent{AtorID: usuario.ID, Acao: store.ActionLoginSucceeded})
	if err := a.users.UpdateLastLogin(ctx, usuario.ID, time.Now()); err != nil {
		a.logger.ErrorContext(ctx, "falha ao marcar o último login", "error", err)
	}

	return c.NoContent(http.StatusCreated)
}

// falhaDeLogin conta a tentativa, alerta o admin ao cruzar o limite e audita.
//
// O log guarda o **hash** do e-mail; a auditoria guarda o endereço **alegado**, em claro.
// Não é incoerência: o log tem leitura ampla e 90 dias, a auditoria tem leitura restrita e
// cinco anos, e ela registra o que foi *afirmado* — é o endereço que responde "que conta
// está sendo sondada". O dado já vive em `app_user` pelo mesmo período.
func (a *authenticator) falhaDeLogin(ctx context.Context, c echo.Context, email, ip string) {
	total := a.throttle.RegisterFailure(email, ip)
	if total == a.throttle.Policy().AccountThreshold {
		a.logger.WarnContext(ctx, "conta bloqueada por tentativas de login",
			"email_hash", auth.EmailHash(email), "ip", ip)
	}
	// Sem ator: quem falhou não chegou a ser ninguém.
	a.auditar(ctx, c, store.AuditEvent{
		Acao: store.ActionLoginFailed,
		Alvo: email,
	})
}

// endSession atende DELETE /api/v1/logout.
func (a *authenticator) endSession(c echo.Context) error {
	token := sessionTokenFromCookie(c)
	if token == "" {
		return problem(c, http.StatusUnauthorized, "UNAUTHENTICATED", "Sua sessão expirou. Entre de novo.")
	}

	ctx := c.Request().Context()

	// Logout exige sessão válida: token expirado responde 401, não 204.
	if _, err := a.sessions.Resolve(ctx, token); err != nil {
		if errors.Is(err, auth.ErrInvalidSession) || errors.Is(err, auth.ErrExpiredSession) {
			a.clearCookies(c)
			return problem(c, http.StatusUnauthorized, "UNAUTHENTICATED", "Sua sessão expirou. Entre de novo.")
		}
		a.logger.ErrorContext(ctx, "falha ao resolver sessão no logout", "error", err)
		return problem(c, http.StatusInternalServerError, "INTERNAL", "Não foi possível encerrar a sessão.")
	}

	if err := a.sessions.Revoke(ctx, token); err != nil {
		if errors.Is(err, auth.ErrInvalidSession) {
			a.clearCookies(c)
			return problem(c, http.StatusUnauthorized, "UNAUTHENTICATED", "Sua sessão expirou. Entre de novo.")
		}
		a.logger.ErrorContext(ctx, "falha ao revogar sessão no logout", "error", err)
		return problem(c, http.StatusInternalServerError, "INTERNAL", "Não foi possível encerrar a sessão.")
	}

	a.clearCookies(c)
	return c.NoContent(http.StatusNoContent)
}

// changePassword atende PUT /api/v1/users/me/password. É a única rota liberada enquanto a
// senha temporária não for trocada.
func (a *authenticator) changePassword(c echo.Context) error {
	sessao, ok := sessaoDoContexto(c)
	if !ok {
		return problem(c, http.StatusUnauthorized, "UNAUTHENTICATED", "Sua sessão expirou. Entre de novo.")
	}

	var body api.ChangePasswordBody
	if err := c.Bind(&body); err != nil {
		return problem(c, http.StatusBadRequest, "VALIDATION_FAILED", "Não foi possível ler os dados enviados.")
	}
	if body.CurrentPassword == "" || !validPassword(body.Password) {
		return problem(c, http.StatusBadRequest, "VALIDATION_FAILED", "Confira a senha atual e escolha uma nova com 12 caracteres ou mais.")
	}

	ctx := c.Request().Context()
	usuario, err := a.users.UserByID(ctx, sessao.UserID)
	if errors.Is(err, store.ErrNotFound) {
		return problem(c, http.StatusUnauthorized, "UNAUTHENTICATED", "Sua sessão expirou. Entre de novo.")
	}
	if err != nil {
		a.logger.ErrorContext(ctx, "falha ao buscar usuário na troca de senha", "error", err)
		return problem(c, http.StatusInternalServerError, "INTERNAL", "Não foi possível trocar a senha.")
	}

	if !auth.VerifyPassword(body.CurrentPassword, usuario.PasswordHash) {
		// Código **próprio**: com `UNAUTHENTICATED` aqui, o front não distingue "a senha atual
		// não confere" de "a sessão caiu" — e a tela mandava entrar de novo por uma senha
		// digitada errada.
		return problem(c, http.StatusUnauthorized, "INVALID_PASSWORD", "A senha atual não confere.")
	}
	// Repetir a senha não cumpriria a troca obrigatória do primeiro acesso.
	if auth.VerifyPassword(body.Password, usuario.PasswordHash) {
		return problem(c, http.StatusBadRequest, "VALIDATION_FAILED", "A nova senha precisa ser diferente da atual.")
	}

	novoHash, err := auth.HashPassword(body.Password)
	if err != nil {
		a.logger.ErrorContext(ctx, "falha ao gerar hash da nova senha", "error", err)
		return problem(c, http.StatusInternalServerError, "INTERNAL", "Não foi possível trocar a senha.")
	}
	// Troca forçada e troca comum são ações distintas: só a primeira prova que a senha
	// temporária foi substituída — o controle que a ADR-018 exige.
	acao := store.ActionPasswordChanged
	if sessao.MustChangePassword {
		acao = store.ActionFirstAccessPasswordChanged
	}
	evento := eventoComContexto(c, store.AuditEvent{
		AtorID: usuario.ID,
		Acao:   acao,
		Alvo:   usuario.ID,
	})

	// Gravar a senha, revogar todas as sessões (inclusive esta) e registrar a prova são uma
	// transação: senha trocada com sessão viva é a troca que não aconteceu.
	if err := a.users.ChangePassword(ctx, usuario.ID, novoHash, false, &evento); err != nil {
		a.logger.ErrorContext(ctx, "falha ao trocar a senha", "error", err)
		return problem(c, http.StatusInternalServerError, "INTERNAL", "Não foi possível trocar a senha.")
	}

	// A troca **rotaciona a sessão de quem trocou** e derruba as outras: quem acabou de provar
	// quem é continua dentro, e quem tinha a senha antiga aberta em outra aba não. Antes todas
	// caíam — e a pessoa era mandada ao login logo depois de trocar a própria senha.
	if err := a.sessions.RevokeAllForUser(ctx, usuario.ID); err != nil {
		a.logger.ErrorContext(ctx, "falha ao revogar as sessões antigas", "error", err)
		return problem(c, http.StatusInternalServerError, "INTERNAL", "Não foi possível trocar a senha.")
	}
	token, csrf, err := a.sessions.Create(ctx, usuario.ID, usuario.Role, false)
	if err != nil {
		a.logger.ErrorContext(ctx, "falha ao rotacionar a sessão", "error", err)
		return problem(c, http.StatusInternalServerError, "INTERNAL", "Não foi possível trocar a senha.")
	}
	a.setSessionCookie(c, token)
	a.setCSRFCookie(c, csrf)
	return c.NoContent(http.StatusNoContent)
}

// withSession resolve o cookie em sessão e a coloca no contexto; 401 se não houver.
func (a *authenticator) withSession(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c echo.Context) error {
		token := sessionTokenFromCookie(c)
		if token == "" {
			return problem(c, http.StatusUnauthorized, "UNAUTHENTICATED", "Sua sessão expirou. Entre de novo.")
		}

		ctx := c.Request().Context()
		sessao, err := a.sessions.Resolve(ctx, token)
		if err != nil {
			if errors.Is(err, auth.ErrInvalidSession) || errors.Is(err, auth.ErrExpiredSession) {
				a.clearCookies(c)
				return problem(c, http.StatusUnauthorized, "UNAUTHENTICATED", "Sua sessão expirou. Entre de novo.")
			}
			a.logger.ErrorContext(ctx, "falha ao resolver sessão", "error", err)
			return problem(c, http.StatusInternalServerError, "INTERNAL", "Não foi possível validar a sessão.")
		}

		c.Set(sessionContextKey, sessao)
		return next(c)
	}
}

func sessaoDoContexto(c echo.Context) (auth.Session, bool) {
	sessao, ok := c.Get(sessionContextKey).(auth.Session)
	return sessao, ok
}

func (a *authenticator) setSessionCookie(c echo.Context, token string) {
	c.SetCookie(&http.Cookie{
		Name:     sessionCookieName,
		Value:    token,
		Path:     "/",
		MaxAge:   int(a.duration.Seconds()),
		Secure:   true,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
}

// setCSRFCookie entrega o token ao front. Não é HttpOnly de propósito: o front precisa
// lê-lo para reenviar no cabeçalho. O valor que vale é o do servidor, ligado à sessão.
func (a *authenticator) setCSRFCookie(c echo.Context, token string) {
	c.SetCookie(&http.Cookie{
		Name:     csrfCookieName,
		Value:    token,
		Path:     "/",
		MaxAge:   int(a.duration.Seconds()),
		Secure:   true,
		HttpOnly: false,
		SameSite: http.SameSiteLaxMode,
	})
}

// clearCookies derruba os dois: sem sessão, o token de CSRF não serve para nada.
func (a *authenticator) clearCookies(c echo.Context) {
	a.clearSessionCookie(c)
	c.SetCookie(&http.Cookie{
		Name:     csrfCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		Secure:   true,
		HttpOnly: false,
		SameSite: http.SameSiteLaxMode,
	})
}

func (a *authenticator) clearSessionCookie(c echo.Context) {
	c.SetCookie(&http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		Secure:   true,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
}

func sessionTokenFromCookie(c echo.Context) string {
	cookie, err := c.Cookie(sessionCookieName)
	if err != nil {
		return ""
	}
	return cookie.Value
}

// validEmail exige forma de e-mail e teto de tamanho. O teto importa mais que a forma: o
// endereço alegado vai para a auditoria, então cliente anônimo não escreve textão na prova.
func validEmail(value string) bool {
	if value == "" || len(value) > maxEmailBytes || strings.ContainsAny(value, " \t\r\n") {
		return false
	}
	addr, err := mail.ParseAddress(value)
	return err == nil && addr.Address == value && strings.Contains(value, "@")
}

func validPassword(password string) bool {
	return utf8.RuneCountInString(password) >= auth.MinPasswordRunes &&
		len(password) <= auth.MaxPasswordBytes
}

func segundosParaEspera(espera time.Duration) int {
	segundos := int(math.Ceil(espera.Seconds()))
	if segundos < 1 {
		return 1
	}
	return segundos
}
