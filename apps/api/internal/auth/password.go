package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"golang.org/x/crypto/argon2"
)

// Parâmetros do argon2id pelo padrão de segurança: m=64MiB, t=3, p=4. Cada hash carrega
// seus próprios parâmetros em PHC, então mudar estes valores não invalida hashes antigos.
const (
	argonMemory      uint32 = 64 * 1024 // 64 MiB
	argonIterations  uint32 = 3
	argonParallelism uint8  = 4
	argonSaltBytes          = 16
	argonKeyBytes           = 32
)

// Limites de tamanho do contrato e do padrão de segurança. O teto é em bytes porque o
// Argon2 processa os bytes da entrada e senha gigante vira DoS.
const (
	MinPasswordRunes = 12
	MaxPasswordBytes = 128
)

var ErrInvalidHash = errors.New("invalid password hash")

// dummyHash é um PHC válido com os parâmetros atuais e sal fixo. O login usa quando o
// e-mail não existe para o tempo não revelar a existência da conta.
var dummyHash = func() string {
	salt := []byte("prospecta-dummy!")
	key := argon2.IDKey([]byte("prospecta-dummy-password"), salt,
		argonIterations, argonMemory, argonParallelism, argonKeyBytes)
	return formatHash(salt, key)
}()

// HashPassword devolve um hash argon2id em PHC com sal aleatório por senha.
func HashPassword(password string) (string, error) {
	salt := make([]byte, argonSaltBytes)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("generate password salt: %w", err)
	}
	key := argon2.IDKey([]byte(password), salt,
		argonIterations, argonMemory, argonParallelism, argonKeyBytes)
	return formatHash(salt, key), nil
}

// VerifyPassword compara em tempo constante. Hash inválido nunca autentica nem entra em
// panic.
func VerifyPassword(password, hash string) bool {
	parsed, err := parseHash(hash)
	if err != nil {
		return false
	}
	computed := argon2.IDKey([]byte(password), parsed.salt,
		parsed.iterations, parsed.memory, parsed.parallelism, uint32(len(parsed.key)))
	return subtle.ConstantTimeCompare(computed, parsed.key) == 1
}

// DummyPasswordHash devolve o hash válido fixo usado para igualar o tempo do login quando
// a conta não existe.
func DummyPasswordHash() string {
	return dummyHash
}

// PasswordHashNeedsRehash informa se o hash guardado usa parâmetros antigos.
func PasswordHashNeedsRehash(hash string) bool {
	parsed, err := parseHash(hash)
	if err != nil {
		return true
	}
	return parsed.memory != argonMemory ||
		parsed.iterations != argonIterations ||
		parsed.parallelism != argonParallelism ||
		len(parsed.key) != argonKeyBytes
}

type parsedHash struct {
	memory      uint32
	iterations  uint32
	parallelism uint8
	salt        []byte
	key         []byte
}

func parseHash(hash string) (parsedHash, error) {
	parts := strings.Split(hash, "$")
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" {
		return parsedHash{}, ErrInvalidHash
	}

	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || version != argon2.Version {
		return parsedHash{}, ErrInvalidHash
	}

	params := map[string]uint32{}
	for _, pair := range strings.Split(parts[3], ",") {
		kv := strings.SplitN(pair, "=", 2)
		if len(kv) != 2 {
			return parsedHash{}, ErrInvalidHash
		}
		value, err := strconv.ParseUint(kv[1], 10, 32)
		if err != nil {
			return parsedHash{}, ErrInvalidHash
		}
		params[kv[0]] = uint32(value)
	}

	memory, okMemory := params["m"]
	iterations, okIterations := params["t"]
	parallelism, okParallelism := params["p"]
	// Rejeitar parâmetros irrealistas antes de entregar ao Argon2: linha corrompida no
	// banco não pode alocar memória absurda nem entrar em panic com p=0.
	if !okMemory || !okIterations || !okParallelism ||
		memory == 0 || memory > 1<<20 || iterations == 0 || iterations > 32 ||
		parallelism == 0 || parallelism > 32 {
		return parsedHash{}, ErrInvalidHash
	}

	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil || len(salt) < 8 {
		return parsedHash{}, ErrInvalidHash
	}
	key, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil || len(key) < 16 {
		return parsedHash{}, ErrInvalidHash
	}

	return parsedHash{
		memory:      memory,
		iterations:  iterations,
		parallelism: uint8(parallelism),
		salt:        salt,
		key:         key,
	}, nil
}

func formatHash(salt, key []byte) string {
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, argonMemory, argonIterations, argonParallelism,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(key),
	)
}
