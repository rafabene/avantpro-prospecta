package auth

import (
	"strings"
	"testing"
)

func TestHashPasswordUsesArgon2idAndCurrentParameters(t *testing.T) {
	hash, err := HashPassword("senha-muito-longa-123")
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	if !strings.HasPrefix(hash, "$argon2id$v=19$m=65536,t=3,p=4$") {
		t.Fatalf("unexpected PHC prefix: %q", hash)
	}
	if !VerifyPassword("senha-muito-longa-123", hash) {
		t.Fatal("correct password should verify")
	}
	if VerifyPassword("senha-errada-123456", hash) {
		t.Fatal("wrong password must not verify")
	}
}

func TestHashPasswordUsesRandomSalt(t *testing.T) {
	first, _ := HashPassword("mesma-senha-12345")
	second, _ := HashPassword("mesma-senha-12345")

	if first == second {
		t.Fatal("two calls with the same password must not produce the same hash")
	}
	if !VerifyPassword("mesma-senha-12345", first) || !VerifyPassword("mesma-senha-12345", second) {
		t.Fatal("both hashes should verify")
	}
}

func TestInvalidHashNeverVerifiesNorPanics(t *testing.T) {
	for _, invalid := range []string{
		"",
		"senha",
		"$argon2id$v=19$m=1$salt$hash",
		"$argon2id$v=19$m=0,t=3,p=4$c2FsdHNhbHRzYWx0$a2V5a2V5a2V5a2V5a2V5a2V5a2V5a2V5a2V5",
		"$argon2id$v=19$m=65536,t=0,p=4$c2FsdHNhbHRzYWx0$a2V5a2V5a2V5a2V5a2V5a2V5a2V5a2V5a2V5",
		"$argon2id$v=19$m=65536,t=3,p=0$c2FsdHNhbHRzYWx0$a2V5a2V5a2V5a2V5a2V5a2V5a2V5a2V5a2V5",
		"$bcrypt$x$y$z$w",
	} {
		if VerifyPassword("qualquer-coisa", invalid) {
			t.Fatalf("invalid hash %q must not verify", invalid)
		}
	}
}

func TestPasswordHashNeedsRehash(t *testing.T) {
	current, err := HashPassword("senha-muito-longa-123")
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	if PasswordHashNeedsRehash(current) {
		t.Fatal("current parameters should not need rehash")
	}

	oldParams := strings.Replace(current, "m=65536,t=3,p=4", "m=65536,t=3,p=2", 1)
	if !PasswordHashNeedsRehash(oldParams) {
		t.Fatal("older parallelism should need rehash")
	}
	if !PasswordHashNeedsRehash("invalid") {
		t.Fatal("invalid hash should be reported for rehash")
	}
}

func TestDummyHashIsValidArgon2id(t *testing.T) {
	if !VerifyPassword("prospecta-dummy-password", DummyPasswordHash()) {
		t.Fatal("dummy hash should be a valid hash for its password")
	}
	if PasswordHashNeedsRehash(DummyPasswordHash()) {
		t.Fatal("dummy hash should use current parameters")
	}
}
