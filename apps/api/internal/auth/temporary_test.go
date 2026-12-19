package auth

import (
	"strings"
	"testing"
	"time"
)

func politicaDeTeste() LoginPolicy {
	return LoginPolicy{
		AccountThreshold: 3,
		IPThreshold:      5,
		IPWindow:         time.Hour,
		BaseBackoff:      time.Minute,
		MaxBackoff:       15 * time.Minute,
	}
}

func TestThrottleLiberaAteOLimiteEDepoisAplicaBackoff(t *testing.T) {
	agora := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	throttle := NewLoginThrottle(politicaDeTeste(), func() time.Time { return agora })

	for i := 0; i < 2; i++ {
		if espera := throttle.RetryAfter("dona@escola.test", "10.0.0.1"); espera != 0 {
			t.Fatalf("antes do limite não deveria bloquear: %v", espera)
		}
		throttle.RegisterFailure("dona@escola.test", "10.0.0.1")
	}
	if espera := throttle.RetryAfter("dona@escola.test", "10.0.0.1"); espera != 0 {
		t.Fatalf("duas falhas com limite três não bloqueia: %v", espera)
	}

	// Terceira falha cruza o limite.
	throttle.RegisterFailure("dona@escola.test", "10.0.0.1")
	if espera := throttle.RetryAfter("dona@escola.test", "10.0.0.1"); espera != time.Minute {
		t.Fatalf("esperava 1 min de espera, veio %v", espera)
	}

	// Quarta falha dobra o backoff.
	throttle.RegisterFailure("dona@escola.test", "10.0.0.1")
	if espera := throttle.RetryAfter("dona@escola.test", "10.0.0.1"); espera != 2*time.Minute {
		t.Fatalf("esperava 2 min de espera, veio %v", espera)
	}
}

func TestThrottleLiberaSozinhoSemLockoutDuro(t *testing.T) {
	agora := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	throttle := NewLoginThrottle(politicaDeTeste(), func() time.Time { return agora })

	for i := 0; i < 3; i++ {
		throttle.RegisterFailure("dona@escola.test", "10.0.0.1")
	}

	agora = agora.Add(time.Minute)
	if espera := throttle.RetryAfter("dona@escola.test", "10.0.0.1"); espera != 0 {
		t.Fatalf("a espera deveria ter expirado sozinha: %v", espera)
	}
}

func TestThrottleLimitaPorIPSomandoContasDiferentes(t *testing.T) {
	agora := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	throttle := NewLoginThrottle(politicaDeTeste(), func() time.Time { return agora })

	for i := 0; i < 5; i++ {
		throttle.RegisterFailure([]string{"a@escola.test", "b@escola.test"}[i%2], "10.0.0.1")
	}

	// A conta nova, limpa, ainda é barrada pelo teto do IP.
	if espera := throttle.RetryAfter("c@escola.test", "10.0.0.1"); espera <= 0 {
		t.Fatalf("o teto por IP deveria bloquear, veio %v", espera)
	}
	if espera := throttle.RetryAfter("c@escola.test", "10.0.0.2"); espera != 0 {
		t.Fatalf("outro IP não deve ser afetado: %v", espera)
	}
}

func TestThrottleResetLimpaAConta(t *testing.T) {
	agora := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	throttle := NewLoginThrottle(politicaDeTeste(), func() time.Time { return agora })

	for i := 0; i < 3; i++ {
		throttle.RegisterFailure("dona@escola.test", "10.0.0.1")
	}
	throttle.Reset("dona@escola.test")

	if espera := throttle.RetryAfter("dona@escola.test", "10.0.0.1"); espera != 0 {
		t.Fatalf("após o reset a conta libera: %v", espera)
	}
}

func TestRegisterFailureDevolveOTotalDaConta(t *testing.T) {
	agora := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	throttle := NewLoginThrottle(politicaDeTeste(), func() time.Time { return agora })

	for esperado := 1; esperado <= 3; esperado++ {
		if total := throttle.RegisterFailure("dona@escola.test", "10.0.0.1"); total != esperado {
			t.Fatalf("esperava total %d, veio %d", esperado, total)
		}
	}
}

func TestEmailHashEscondaOEndereco(t *testing.T) {
	hash := EmailHash("dona@escola.test")
	if strings.Contains(hash, "@") || strings.Contains(hash, "escola") {
		t.Fatalf("o hash não pode conter o endereço: %q", hash)
	}
	if hash != EmailHash("  DONA@Escola.Test ") {
		t.Fatal("o hash deve ser estável apesar de caixa e espaços")
	}
}

func TestNewTemporaryPasswordAttendeContratoEEhUnica(t *testing.T) {
	vistas := map[string]bool{}
	for i := 0; i < 200; i++ {
		senha, err := NewTemporaryPassword()
		if err != nil {
			t.Fatalf("gerar temporária: %v", err)
		}
		if len(senha) < MinPasswordRunes || len(senha) > MaxPasswordBytes {
			t.Fatalf("temporária fora do tamanho do contrato: %d", len(senha))
		}
		for _, c := range senha {
			if !strings.ContainsRune(temporaryPasswordAlphabet, c) {
				t.Fatalf("caractere fora do alfabeto: %q", c)
			}
		}
		if vistas[senha] {
			t.Fatal("a temporária não pode repetir")
		}
		vistas[senha] = true
	}
}

func TestTemporaryPasswordVerificaNoHash(t *testing.T) {
	senha, err := NewTemporaryPassword()
	if err != nil {
		t.Fatal(err)
	}
	hash, err := HashPassword(senha)
	if err != nil {
		t.Fatal(err)
	}
	if !VerifyPassword(senha, hash) {
		t.Fatal("a senha temporária deveria conferir no hash gerado")
	}
}
