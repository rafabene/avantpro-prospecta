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

	email := flag.String("email", "", "e-mail do usuário")
	papel := flag.String("role", "admin", "papel: admin, atendente ou professora")
	reset := flag.Bool("reset", false, "reenvia a senha temporária de quem já existe")
	flag.Parse()

	if err := executar(*email, *papel, *reset); err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		os.Exit(1)
	}
}

func executar(email, papel string, reset bool) error {
	email = strings.TrimSpace(email)
	if !strings.Contains(email, "@") || strings.HasPrefix(email, "@") || strings.HasSuffix(email, "@") {
		return errors.New("informe um e-mail: make user-create EMAIL=ana@escola.test")
	}
	// O papel só importa para quem está sendo criado: reemitir senha não muda papel.
	if !reset && !papeis[papel] {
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
		return fmt.Errorf("não foi possível montar a conexão com o banco: %w", err)
	}
	defer db.Close()

	// O pool é **preguiçoso**: sem este `Ping` o banco fora do ar só apareceria no meio do
	// `insert`, com erro de driver falando de porta e protocolo — e o alvo precisa dizer **o que
	// falta** quando depende de Docker ou banco (padrão de Makefile).
	if err := db.Ping(ctx); err != nil {
		return fmt.Errorf("não foi possível falar com o banco — ele está de pé? rode `make db-up`: %w", err)
	}

	if reset {
		senha, err := reemitirSenha(ctx, db, email)
		if err != nil {
			return err
		}
		// A senha aparece **aqui e uma vez só**: o banco guarda o hash dela, e nada a registra.
		fmt.Printf("senha reemitida para: %s\n", email)
		fmt.Printf("senha temporária (aparece uma vez): %s\n", senha)
		fmt.Println("a troca é obrigatória no próximo acesso, e as sessões antigas foram revogadas")
		return nil
	}

	senha, err := primeiroUsuario(ctx, db, email, papel)
	if err != nil {
		return err
	}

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

// reemissor é o que o `-reset` precisa do banco.
type reemissor interface {
	UserByEmail(ctx context.Context, email string) (store.User, error)
	UpdatePassword(ctx context.Context, userID, passwordHash string, mustChangePassword bool, auditoria *store.AuditEvent) error
	DeleteUserSessions(ctx context.Context, userID string) error
}

// reemitirSenha gera uma senha temporária nova para quem **já existe**, obriga a troca no próximo
// acesso e **revoga as sessões**: quem perdeu a senha não pode continuar entrando com a antiga
// numa aba aberta.
func reemitirSenha(ctx context.Context, db reemissor, email string) (string, error) {
	usuario, err := db.UserByEmail(ctx, email)
	if errors.Is(err, store.ErrNotFound) {
		return "", fmt.Errorf("não existe usuário com o e-mail %s — para criar, use `make user-create`", email)
	}
	if err != nil {
		return "", fmt.Errorf("procurar o usuário: %w", err)
	}

	senha, err := senhaTemporaria()
	if err != nil {
		return "", err
	}
	hash, err := auth.HashPassword(senha)
	if err != nil {
		return "", fmt.Errorf("gerar o hash da senha: %w", err)
	}

	auditoria := &store.AuditEvent{
		Acao: store.ActionUserPasswordReset, Alvo: usuario.ID, Motivo: "operacao",
	}
	if err := db.UpdatePassword(ctx, usuario.ID, hash, true, auditoria); err != nil {
		return "", fmt.Errorf("trocar a senha: %w", err)
	}
	if err := db.DeleteUserSessions(ctx, usuario.ID); err != nil {
		return "", fmt.Errorf("revogar as sessões antigas: %w", err)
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
