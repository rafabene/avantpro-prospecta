package store

import "testing"

// O `quem_escreve` é conjunto fechado, e o **nulo** é estado válido: a entrada que ainda não
// respondeu. A lista fecha os dois valores que a resposta pode dar; o teste do banco (integração) prova
// que ela e o `CHECK` são a mesma.
func TestValidarQuemEscreve(t *testing.T) {
	if len(QuemEscreveValores) != 2 {
		t.Fatalf("quem escreve é o aluno ou o responsável, veio %v", QuemEscreveValores)
	}
	for _, valor := range QuemEscreveValores {
		if violacoes := ValidarQuemEscreve(&valor); len(violacoes) > 0 {
			t.Errorf("o valor %q da constante foi recusado: %+v", valor, violacoes)
		}
	}

	// Nulo passa: é a ausência da resposta, e não um valor de fora.
	if violacoes := ValidarQuemEscreve(nil); violacoes != nil {
		t.Errorf("o nulo é estado válido: %+v", violacoes)
	}

	fora := "diretor"
	violacoes := ValidarQuemEscreve(&fora)
	if len(violacoes) != 1 {
		t.Fatalf("um valor de fora deveria gerar uma violação: %+v", violacoes)
	}
	if violacoes[0].Campo != "quem_escreve" || violacoes[0].Codigo != "QUEM_ESCREVE_INVALIDO" {
		t.Errorf("a violação deveria apontar o campo e o código: %+v", violacoes[0])
	}
}

// As etapas do funil são o conjunto do glossário, e a `lista_interesse` **não** está nele: ela é a
// entidade `interesse` (ADR-012), e não um estágio do lead. É a decisão desta fatia, e o teste do banco
// prova que o `CHECK` concorda.
func TestEtapasDoFunilNaoTemListaDeInteresse(t *testing.T) {
	if len(EtapasDoFunil) != 8 {
		t.Fatalf("o glossário fecha a etapa do funil em oito valores, veio %d", len(EtapasDoFunil))
	}
	for _, etapa := range EtapasDoFunil {
		if etapa == "lista_interesse" {
			t.Fatal("lista_interesse é a entidade `interesse` (ADR-012), não uma etapa do lead")
		}
	}
	for _, obrigatoria := range []string{"novo", "qualificado", "matriculado", "perdido"} {
		achou := false
		for _, etapa := range EtapasDoFunil {
			if etapa == obrigatoria {
				achou = true
			}
		}
		if !achou {
			t.Errorf("a etapa %q deveria estar no conjunto", obrigatoria)
		}
	}
}
