package httpapi

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/rafabene/avantpro-prospecta/apps/api/internal/store"
)

// O cursor da lista de usuários é o e-mail da última linha lida; ele vai e volta, e o que não é
// base64 válido é recusado.
func TestCursorDeUsuarioVaiEVolta(t *testing.T) {
	for _, email := range []string{"ana@escola.test", "a", "com+mais@escola.test"} {
		if achado, ok := lerCursorDeUsuario(escreverCursorDeUsuario(email)); !ok || achado != email {
			t.Fatalf("cursor de %q não voltou: %q %v", email, achado, ok)
		}
	}
	for _, bruto := range []string{"@@@", "", "  "} {
		if _, ok := lerCursorDeUsuario(bruto); ok {
			t.Fatalf("cursor inválido %q deveria ser recusado", bruto)
		}
	}
}

// O cursor da trilha cobre os **dois** campos da ordem — o instante e o id —, e é isso que faz
// dois eventos do mesmo instante não se perderem nem se repetirem entre páginas.
func TestCursorDaTrilhaVaiEVolta(t *testing.T) {
	id := uuid.Must(uuid.NewV7()).String()
	quando := time.Date(2026, 12, 28, 10, 30, 0, 500, time.UTC)
	posicao, ok := lerCursorDaTrilha(escreverCursorDaTrilha(store.PosicaoNaTrilha{CriadoEm: quando, ID: id}))
	if !ok || !posicao.CriadoEm.Equal(quando) || posicao.ID != id {
		t.Fatalf("cursor da trilha não voltou: %+v %v", posicao, ok)
	}
	for _, bruto := range []string{
		"@@@",
		escreverCursorBruto("sem-separador"),
		escreverCursorBruto("ontem|" + id),
		escreverCursorBruto(quando.Format(time.RFC3339Nano) + "|nao-e-uuid"),
	} {
		if _, ok := lerCursorDaTrilha(bruto); ok {
			t.Fatalf("cursor inválido %q deveria ser recusado", bruto)
		}
	}
}
