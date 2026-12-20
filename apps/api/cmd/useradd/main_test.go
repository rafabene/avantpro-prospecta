package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/rafabene/avantpro-prospecta/apps/api/internal/store"
)

type bancoFalso struct {
	criado    store.User
	hash      string
	auditoria *store.AuditEvent
	err       error

	// O que o `-reset` usa: o usuário que já existe, o que foi trocado e o que foi revogado.
	existente        store.User
	errDaBusca       error
	trocado          store.User
	hashTrocado      string
	sessoesRevogadas string
}

func (f *bancoFalso) CreateUser(_ context.Context, u store.User, hash string, auditoria *store.AuditEvent) error {
	if f.err != nil {
		return f.err
	}
	f.criado, f.hash, f.auditoria = u, hash, auditoria
	return nil
}

// O ato do bootstrap: senha temporária, troca obrigatória, hash no banco — e a trilha sem o
// e-mail em claro.
func TestPrimeiroUsuario(t *testing.T) {
	banco := &bancoFalso{}

	senha, err := primeiroUsuario(context.Background(), banco, "ana@escola.test", "admin")
	if err != nil {
		t.Fatalf("criar: %v", err)
	}
	if len(senha) < 12 {
		t.Fatalf("a senha temporária precisa ser utilizável: %q", senha)
	}
	if !banco.criado.MustChangePassword || !banco.criado.Active {
		t.Fatalf("nasce ativo e com troca obrigatória: %+v", banco.criado)
	}
	if banco.criado.Role != "admin" || banco.criado.Email != "ana@escola.test" {
		t.Fatalf("usuário: %+v", banco.criado)
	}
	// O banco guarda o hash, nunca a senha.
	if banco.hash == senha || strings.Contains(banco.hash, senha) {
		t.Fatal("o banco guarda o hash, e não a senha")
	}
	// E a trilha aponta o **id**: e-mail em claro não entra (ADR-019).
	if banco.auditoria == nil || banco.auditoria.Alvo != banco.criado.ID {
		t.Fatalf("a trilha aponta o id: %+v", banco.auditoria)
	}
	if strings.Contains(banco.auditoria.Alvo+banco.auditoria.Motivo, "ana@escola.test") {
		t.Fatal("a trilha não guarda e-mail em claro (ADR-019)")
	}
}

func TestSenhaTemporariaNaoSeRepete(t *testing.T) {
	vistas := map[string]bool{}
	for i := 0; i < 20; i++ {
		senha, err := senhaTemporaria()
		if err != nil {
			t.Fatalf("gerar: %v", err)
		}
		if vistas[senha] {
			t.Fatalf("senha repetida: %q", senha)
		}
		vistas[senha] = true
	}
}

// E-mail em uso é recusado com o motivo dito, e não com erro cru: quem opera precisa saber o que
// fazer em seguida.
func TestPrimeiroUsuarioRecusaEmailEmUso(t *testing.T) {
	banco := &bancoFalso{err: store.ErrEmailInUse}

	_, err := primeiroUsuario(context.Background(), banco, "ana@escola.test", "admin")
	if err == nil || !strings.Contains(err.Error(), "já existe usuário") {
		t.Fatalf("esperava a recusa com o motivo, veio %v", err)
	}
	if errors.Is(err, store.ErrEmailInUse) {
		t.Fatal("o erro cru não vai para quem opera: ele não sabe o que fazer com ele")
	}
}

func (f *bancoFalso) UserByEmail(_ context.Context, _ string) (store.User, error) {
	if f.errDaBusca != nil {
		return store.User{}, f.errDaBusca
	}
	return f.existente, nil
}

func (f *bancoFalso) UpdatePassword(_ context.Context, userID, hash string, mustChange bool, auditoria *store.AuditEvent) error {
	f.trocado = store.User{ID: userID, MustChangePassword: mustChange}
	f.hashTrocado, f.auditoria = hash, auditoria
	return nil
}

func (f *bancoFalso) DeleteUserSessions(_ context.Context, userID string) error {
	f.sessoesRevogadas = userID
	return nil
}

// A reemissão: senha nova, troca obrigatória de volta, trilha própria — e as sessões antigas
// revogadas, porque quem perdeu a senha não pode continuar entrando pela aba que ficou aberta.
func TestReemitirSenha(t *testing.T) {
	banco := &bancoFalso{existente: store.User{ID: "0f3b6e5c-0000-4000-8000-000000000001"}}

	senha, err := reemitirSenha(context.Background(), banco, "ana@escola.test")
	if err != nil {
		t.Fatalf("reemitir: %v", err)
	}
	if len(senha) < 12 {
		t.Fatalf("a senha reemitida precisa ser utilizável: %q", senha)
	}
	if !banco.trocado.MustChangePassword {
		t.Fatal("a troca volta a ser obrigatória")
	}
	if banco.hashTrocado == senha || strings.Contains(banco.hashTrocado, senha) {
		t.Fatal("o banco guarda o hash, e não a senha")
	}
	if banco.sessoesRevogadas != banco.existente.ID {
		t.Fatalf("as sessões antigas precisam cair: %q", banco.sessoesRevogadas)
	}
	if banco.auditoria == nil || banco.auditoria.Acao != store.ActionUserPasswordReset {
		t.Fatalf("a trilha registra a reemissão: %+v", banco.auditoria)
	}
	if strings.Contains(banco.auditoria.Alvo+banco.auditoria.Motivo, "ana@escola.test") {
		t.Fatal("a trilha não guarda e-mail em claro (ADR-019)")
	}
}

// E quem não existe é recusado dizendo o caminho.
func TestReemitirSenhaRecusaQuemNaoExiste(t *testing.T) {
	banco := &bancoFalso{errDaBusca: store.ErrNotFound}

	_, err := reemitirSenha(context.Background(), banco, "ninguem@escola.test")
	if err == nil || !strings.Contains(err.Error(), "não existe usuário") {
		t.Fatalf("esperava a recusa com o caminho, veio %v", err)
	}
	if !strings.Contains(err.Error(), "make user-create") {
		t.Fatalf("a recusa diz o que fazer em seguida: %v", err)
	}
}
