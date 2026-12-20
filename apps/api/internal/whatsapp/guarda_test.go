package whatsapp

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// O adaptador é a única parte que conhece o provedor, e nenhum pacote pode importá-lo: é isso
// que faz trocar de canal ser trocar de adaptador, e não mexer em regra de negócio (ADR-017).
// O teste varre o módulo inteiro, então pacote novo já nasce coberto.
func TestNenhumPacoteImportaOAdaptador(t *testing.T) {
	raiz := raizDoModulo(t)

	// Quem pode conhecer o adaptador: a própria porta e os adaptadores, e a **raiz de
	// composição** (`cmd/`), que é quem monta tudo a partir da configuração. Mais ninguém —
	// é isso que faz trocar de canal não mexer em regra de negócio.
	const porta = "internal/whatsapp/"
	const composicao = "cmd/"
	const adaptador = "internal/whatsapp/pilot" // o resto do sistema, não

	var ofensas []string
	err := filepath.WalkDir(raiz, func(caminho string, entrada fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entrada.IsDir() {
			switch entrada.Name() {
			case ".git", "bin", "node_modules", "testdata", "tmp":
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(caminho, ".go") {
			return nil
		}

		relativo, err := filepath.Rel(raiz, caminho)
		if err != nil {
			return err
		}
		relativo = filepath.ToSlash(relativo)
		if strings.HasPrefix(relativo, porta) || strings.HasPrefix(relativo, composicao) {
			return nil
		}

		arquivo, err := parser.ParseFile(token.NewFileSet(), caminho, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, importado := range arquivo.Imports {
			if strings.Contains(importado.Path.Value, adaptador) {
				ofensas = append(ofensas, relativo)
				break
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("varrer o módulo: %v", err)
	}
	if len(ofensas) > 0 {
		t.Fatalf("estes arquivos importam o adaptador do provedor, e não podem:\n  %s",
			strings.Join(ofensas, "\n  "))
	}
}

// raizDoModulo sobe até o go.mod, para o teste funcionar de qualquer diretório de execução.
func raizDoModulo(t *testing.T) string {
	t.Helper()

	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("descobrir o diretório: %v", err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		pai := filepath.Dir(dir)
		if pai == dir {
			t.Fatalf("go.mod não encontrado acima de %s", dir)
		}
		dir = pai
	}
}
