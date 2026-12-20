// Comando de bootstrap: cria o primeiro usuário, com senha temporária.
//
// Não é rota, e não vira rota: criar o primeiro usuário é ato deliberado de operação. Uma rota
// que se ativasse com a tabela vazia seria uma porta pública que qualquer um abre antes de nós —
// e "o primeiro que chegar vira admin" é o oposto de autorização default-deny (ADR-018).
package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/google/uuid"
	"github.com/joho/godotenv"

	"github.com/rafabene/avantpro-prospecta/apps/api/internal/auth"
	"github.com/rafabene/avantpro-prospecta/apps/api/internal/config"
	"github.com/rafabene/avantpro-prospecta/apps/api/internal/store"
)

// papeis são os valores do CHECK da tabela: papel é decisão de negócio (ADR-018).
var papeis = map[string]bool{"admin": true, "atendente": true, "professora": true}

// criador é o que o comando precisa do banco. A interface existe para o teste não precisar de
// container: o ato é "gerar senha e gravar usuário", e conexão é encanamento.
type criador interface {
	CreateUser(ctx context.Context, u store.User, passwordHash string, auditoria *store.AuditEvent) error
}

func main() {
	_ = godotenv.Load("../../.env")
	_ = godotenv.Load(".env")

	email := flag.String("email", "", "e-mail do primeiro usuário")
	papel := flag.String("role", "admin", "papel: admin, atendente ou professora")
	flag.Parse()

	if err := executar(*email, *papel); err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		os.Exit(1)
	}
}

func executar(email, papel string) error {
	email = strings.TrimSpace(email)
	if !strings.Contains(email, "@") || strings.HasPrefix(email, "@") || strings.HasSuffix(email, "@") {
		return errors.New("informe um e-mail: make user-create EMAIL=ana@escola.test")
	}
	if !papeis[papel] {
		return fmt.Errorf("papel %q não existe: use admin, atendente ou professora", papel)
	}

	cfg, err := config.Load()
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	db, err := store.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("conectar no banco: %w", err)
	}
	defer db.Close()

	senha, err := primeiroUsuario(ctx, db, email, papel)
	if err != nil {
		return err
	}

	// A senha aparece **aqui e uma vez só**: o banco guarda o hash dela, e nada a registra.
	fmt.Printf("usuário criado: %s (%s)\n", email, papel)
	fmt.Printf("senha temporária (aparece uma vez): %s\n", senha)
	fmt.Println("a troca é obrigatória no primeiro acesso")
	return nil
}

// primeiroUsuario cria o usuário e devolve a senha temporária, que não é gravada em lugar nenhum.
func primeiroUsuario(ctx context.Context, db criador, email, papel string) (string, error) {
	senha, err := senhaTemporaria()
	if err != nil {
		return "", err
	}
	hash, err := auth.HashPassword(senha)
	if err != nil {
		return "", fmt.Errorf("gerar o hash da senha: %w", err)
	}
	id, err := uuid.NewV7()
	if err != nil {
		return "", fmt.Errorf("gerar o id: %w", err)
	}

	usuario := store.User{
		ID: id.String(), Email: email, Role: papel,
		Active: true, MustChangePassword: true,
	}

	// Sem ator: quem cria o primeiro usuário é a operação, e não alguém com sessão. O alvo é o
	// **id**, e não o e-mail — a trilha não guarda e-mail em claro (ADR-019). O motivo diz que
	// este ato não passou pela API, que é o que o distingue de um cadastro comum.
	auditoria := &store.AuditEvent{
		Acao: store.ActionUserCreated, Alvo: usuario.ID, Motivo: "bootstrap",
	}

	if err := db.CreateUser(ctx, usuario, hash, auditoria); err != nil {
		if errors.Is(err, store.ErrEmailInUse) {
			return "", fmt.Errorf("já existe usuário com o e-mail %s", email)
		}
		return "", fmt.Errorf("criar o usuário: %w", err)
	}
	return senha, nil
}

// senhaTemporaria gera 24 bytes de entropia em base64url: nasce forte o bastante para ser
// temporária sem ser adivinhável, e quem a recebe é obrigado a trocá-la.
func senhaTemporaria() (string, error) {
	bruto := make([]byte, 24)
	if _, err := rand.Read(bruto); err != nil {
		return "", fmt.Errorf("gerar a senha temporária: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(bruto), nil
}
