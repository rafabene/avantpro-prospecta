package httpapi

import (
	"encoding/base64"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/rafabene/avantpro-prospecta/apps/api/internal/store"
)

// O cursor é opaco para a tela: a posição codificada, que o servidor lê de volta. Nunca é
// segredo — quem o lê acha o que já viu: um instante e um id, ou um e-mail.
//
// Há duas famílias, por causa da direção: a thread anda para trás (`antes` → `anterior`), e a
// lista de usuários e a trilha andam para frente (`apos` → `proximo`). A chave de cada uma é o
// que o `order by` usa, e cobre **todos** os campos dele — um cursor que largasse o desempate
// pularia ou repetiria linha.

// codificarCursor monta o cursor de uma chave (instante, id): o par da thread e da trilha.
func codificarCursor(instante time.Time, id string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(instante.UTC().Format(time.RFC3339Nano) + "|" + id))
}

// decodificarCursor inverte codificarCursor. `false` é cursor inválido, e o handler responde 400.
func decodificarCursor(bruto string) (time.Time, string, bool) {
	decodificado, err := base64.RawURLEncoding.DecodeString(bruto)
	if err != nil {
		return time.Time{}, "", false
	}
	instante, id, ok := strings.Cut(string(decodificado), "|")
	if !ok {
		return time.Time{}, "", false
	}
	quando, err := time.Parse(time.RFC3339Nano, instante)
	if err != nil {
		return time.Time{}, "", false
	}
	if _, err := uuid.Parse(id); err != nil {
		return time.Time{}, "", false
	}
	return quando, id, true
}

// escreverCursor é o cursor da thread, do fim para trás: a posição da mensagem mais antiga da
// página lida.
func escreverCursor(p store.PosicaoNaThread) string {
	return codificarCursor(p.OcorridaEm, p.ID)
}

func lerCursor(bruto string) (store.PosicaoNaThread, bool) {
	quando, id, ok := decodificarCursor(bruto)
	if !ok {
		return store.PosicaoNaThread{}, false
	}
	return store.PosicaoNaThread{OcorridaEm: quando, ID: id}, true
}

// escreverCursorDaTrilha é o cursor da trilha, do mais recente para o mais antigo: a posição do
// último evento da página lida, com o instante e o id que desempata os do mesmo instante.
func escreverCursorDaTrilha(p store.PosicaoNaTrilha) string {
	return codificarCursor(p.CriadoEm, p.ID)
}

func lerCursorDaTrilha(bruto string) (store.PosicaoNaTrilha, bool) {
	quando, id, ok := decodificarCursor(bruto)
	if !ok {
		return store.PosicaoNaTrilha{}, false
	}
	return store.PosicaoNaTrilha{CriadoEm: quando, ID: id}, true
}

// escreverCursorDeUsuario é o cursor da lista de usuários: o e-mail da última linha lida, que é
// a própria chave (único, estável e a ordem). Sem separador — o e-mail é um valor só.
func escreverCursorDeUsuario(email string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(email))
}

func lerCursorDeUsuario(bruto string) (string, bool) {
	decodificado, err := base64.RawURLEncoding.DecodeString(bruto)
	if err != nil || len(decodificado) == 0 {
		return "", false
	}
	return string(decodificado), true
}
