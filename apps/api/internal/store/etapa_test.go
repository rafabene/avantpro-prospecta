package store

import (
	"errors"
	"slices"
	"testing"
)

// A tabela inteira, escrita à mão a partir do `negocio/processo.md`: todo par que não está aqui precisa
// ser recusado, inclusive repetir a etapa atual.
func TestValidarTransicaoPercorreTodosOsPares(t *testing.T) {
	permitidas := map[[2]string]bool{
		{"novo", "qualificado"}:                 true,
		{"novo", "perdido"}:                     true,
		{"qualificado", "aula_agendada"}:        true,
		{"qualificado", "perdido"}:              true,
		{"aula_agendada", "compareceu"}:         true,
		{"aula_agendada", "qualificado"}:        true,
		{"aula_agendada", "perdido"}:            true,
		{"compareceu", "em_fechamento"}:         true,
		{"compareceu", "aguardando_retorno"}:    true,
		{"em_fechamento", "matriculado"}:        true,
		{"em_fechamento", "perdido"}:            true,
		{"aguardando_retorno", "aula_agendada"}: true,
		{"aguardando_retorno", "matriculado"}:   true,
		{"aguardando_retorno", "perdido"}:       true,
		{"perdido", "novo"}:                     true,
	}

	for _, de := range EtapasDoFunil {
		for _, para := range EtapasDoFunil {
			err := validarTransicao(de, para, AutorUsuario("u1"))
			if permitidas[[2]string{de, para}] {
				if err != nil {
					t.Errorf("%s → %s deveria passar: %v", de, para, err)
				}
				continue
			}
			var invalida *TransicaoInvalida
			if !errors.As(err, &invalida) {
				t.Errorf("%s → %s deveria ser recusada, veio %v", de, para, err)
				continue
			}
			if invalida.De != de || invalida.Para != para {
				t.Errorf("a recusa deveria dizer %s → %s, disse %+v", de, para, invalida)
			}
		}
	}
}

// Toda etapa do conjunto precisa estar na tabela: a que faltasse viraria terminal em silêncio.
func TestTodaEtapaTemTransicaoDeclarada(t *testing.T) {
	if len(transicoesDaEtapa) != len(EtapasDoFunil) {
		t.Errorf("a tabela tem %d etapas e o funil tem %d", len(transicoesDaEtapa), len(EtapasDoFunil))
	}
	for _, etapa := range EtapasDoFunil {
		if _, ok := transicoesDaEtapa[etapa]; !ok {
			t.Errorf("a etapa %q não está na tabela de transições", etapa)
		}
	}
	for de, destinos := range transicoesDaEtapa {
		for _, para := range destinos {
			if !slices.Contains(EtapasDoFunil, para) {
				t.Errorf("%s leva a %q, que não é etapa do funil", de, para)
			}
		}
	}
}

func TestValidarTransicaoExigeHumanoNaMatricula(t *testing.T) {
	for _, de := range []string{"em_fechamento", "aguardando_retorno"} {
		if err := validarTransicao(de, "matriculado", AutorBot()); !errors.Is(err, ErrMatriculaExigeHumano) {
			t.Errorf("o bot não matricula a partir de %s, veio %v", de, err)
		}
	}
	if err := validarTransicao("novo", "qualificado", AutorBot()); err != nil {
		t.Errorf("o bot qualifica: %v", err)
	}
}

func TestValidarTransicaoExigeAutor(t *testing.T) {
	for nome, autor := range map[string]Autor{"zero": {}, "usuário sem id": AutorUsuario("")} {
		if err := validarTransicao("novo", "qualificado", autor); !errors.Is(err, errAutorAusente) {
			t.Errorf("%s: esperava a recusa por falta de autor, veio %v", nome, err)
		}
	}
}
