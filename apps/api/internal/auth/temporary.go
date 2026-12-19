package auth

import (
	"crypto/rand"
	"fmt"
	"math/big"
)

// temporaryPasswordAlphabet evita caracteres que se confundem ao ditar (0 e O, 1, l e I):
// a senha temporaria e repassada por telefone ou papel.
const temporaryPasswordAlphabet = "abcdefghjkmnpqrstuvwxyzABCDEFGHJKMNPQRSTUVWXYZ23456789" //gitleaks:allow (alfabeto, nao e segredo)

// temporaryPasswordLength fica bem acima do minimo do contrato (12) e dentro do teto de 128.
const temporaryPasswordLength = 20

// NewTemporaryPassword devolve uma senha temporaria aleatoria que atende o minimo do
// contrato. O valor em claro so existe aqui e na resposta do admin; nunca vai para log.
func NewTemporaryPassword() (string, error) {
	limite := big.NewInt(int64(len(temporaryPasswordAlphabet)))
	saida := make([]byte, temporaryPasswordLength)
	for i := range saida {
		n, err := rand.Int(rand.Reader, limite)
		if err != nil {
			return "", fmt.Errorf("gerar senha temporaria: %w", err)
		}
		saida[i] = temporaryPasswordAlphabet[n.Int64()]
	}
	return string(saida), nil
}
