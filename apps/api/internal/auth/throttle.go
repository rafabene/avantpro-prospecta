package auth

import (
	"crypto/sha256"
	"encoding/base64"
	"math"
	"strings"
	"sync"
	"time"
)

// LoginPolicy descreve o limite de tentativas de login (standards/seguranca.md):
// backoff exponencial por conta e teto por IP, sem lockout duro.
type LoginPolicy struct {
	// AccountThreshold é o número de falhas da conta que passa a impor espera.
	AccountThreshold int
	// IPThreshold é o teto de falhas por IP dentro da janela.
	IPThreshold int
	// IPWindow é a janela do teto por IP.
	IPWindow time.Duration
	// BaseBackoff é a espera base do backoff exponencial da conta.
	BaseBackoff time.Duration
	// MaxBackoff limita a espera da conta.
	MaxBackoff time.Duration
}

// DefaultLoginPolicy devolve valores razoáveis para a operação da escola.
func DefaultLoginPolicy() LoginPolicy {
	return LoginPolicy{
		AccountThreshold: 5,
		IPThreshold:      20,
		IPWindow:         15 * time.Minute,
		BaseBackoff:      5 * time.Second,
		MaxBackoff:       15 * time.Minute,
	}
}

// LoginThrottle aplica backoff por conta e teto por IP. Não existe lockout duro: a espera
// expira sozinha (auto-desbloqueio), e o estado vive em memória — uma instância. Vários
// processos exigem store compartilhado, decisão para quando a API escalar.
type LoginThrottle struct {
	mu       sync.Mutex
	now      func() time.Time
	policy   LoginPolicy
	accounts map[string]*accountState
	failures map[string][]time.Time
}

type accountState struct {
	failures int
	lastAt   time.Time
}

// NewLoginThrottle recebe o relógio de fora: o teste avança o tempo sem sleep.
func NewLoginThrottle(policy LoginPolicy, now func() time.Time) *LoginThrottle {
	if now == nil {
		now = time.Now
	}
	return &LoginThrottle{
		now:      now,
		policy:   policy,
		accounts: map[string]*accountState{},
		failures: map[string][]time.Time{},
	}
}

// RetryAfter devolve a espera restante; zero significa "pode tentar".
func (t *LoginThrottle) RetryAfter(email, ip string) time.Duration {
	t.mu.Lock()
	defer t.mu.Unlock()

	now := t.now()
	var espera time.Duration

	if state, ok := t.accounts[email]; ok && state.failures >= t.policy.AccountThreshold {
		if d := state.lastAt.Add(t.backoff(state.failures)).Sub(now); d > espera {
			espera = d
		}
	}

	recentes := t.recentFailures(ip, now)
	if len(recentes) >= t.policy.IPThreshold {
		if d := recentes[0].Add(t.policy.IPWindow).Sub(now); d > espera {
			espera = d
		}
	}

	if espera < 0 {
		return 0
	}
	return espera
}

// RegisterFailure conta a falha na conta e no IP e devolve o total de falhas da conta,
// para o chamador decidir se emite o alerta ao admin.
func (t *LoginThrottle) RegisterFailure(email, ip string) int {
	t.mu.Lock()
	defer t.mu.Unlock()

	now := t.now()
	state := t.accounts[email]
	if state == nil {
		state = &accountState{}
		t.accounts[email] = state
	}
	state.failures++
	state.lastAt = now

	t.pruneAccounts(now)
	t.failures[ip] = append(t.recentFailures(ip, now), now)
	return state.failures
}

// Reset limpa a conta depois de um login bem-sucedido.
func (t *LoginThrottle) Reset(email string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.accounts, email)
}

// Policy expõe a política para o chamador saber quando cruzar o limite da conta.
func (t *LoginThrottle) Policy() LoginPolicy { return t.policy }

// EmailHash devolve um identificador estável do e-mail para o log, sem expor o endereço:
// o padrão de segurança proíbe logar e-mail completo.
func EmailHash(email string) string {
	soma := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(email))))
	return base64.RawURLEncoding.EncodeToString(soma[:])[:16]
}

// backoff cresce em dobro a cada falha acima do limite e é limitado por MaxBackoff.
func (t *LoginThrottle) backoff(failures int) time.Duration {
	extra := failures - t.policy.AccountThreshold
	if extra < 0 {
		extra = 0
	}
	if extra > 20 {
		extra = 20
	}
	d := time.Duration(float64(t.policy.BaseBackoff) * math.Pow(2, float64(extra)))
	if d > t.policy.MaxBackoff {
		return t.policy.MaxBackoff
	}
	return d
}

// recentFailures devolve as falhas do IP dentro da janela e descarta as antigas.
func (t *LoginThrottle) recentFailures(ip string, now time.Time) []time.Time {
	corte := now.Add(-t.policy.IPWindow)
	todas := t.failures[ip]
	recentes := todas[:0]
	for _, at := range todas {
		if at.After(corte) {
			recentes = append(recentes, at)
		}
	}
	if len(recentes) == 0 {
		delete(t.failures, ip)
		return nil
	}
	t.failures[ip] = recentes
	return recentes
}

// pruneAccounts descarta contas sem falha recente para o mapa não crescer sem limite.
func (t *LoginThrottle) pruneAccounts(now time.Time) {
	corte := now.Add(-t.policy.MaxBackoff)
	for email, state := range t.accounts {
		if state.lastAt.Before(corte) {
			delete(t.accounts, email)
		}
	}
}
