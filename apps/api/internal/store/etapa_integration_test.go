//go:build integration

package store

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
)

func leadNovo(t *testing.T, ctx context.Context, db *Postgres, telefone string) Lead {
	t.Helper()
	contato := inserirContato(t, ctx, db, telefone, "Ana")
	lead, err := db.CriarLead(ctx, NovoLead{Autor: AutorBot(), ContatoID: contato, AlunoNome: "Ana"})
	if err != nil {
		t.Fatalf("criar o lead: %v", err)
	}
	return lead
}

func TestMudarEtapaGravaOHistoricoComAutor(t *testing.T) {
	db, ctx := bancoMigrado(t)
	atendente := inserirUsuario(t, db, "atendente@escola.test", "atendente", true)
	lead := leadNovo(t, ctx, db, "+5511900000051")

	mudancas := []struct {
		para  string
		autor Autor
	}{
		{"qualificado", AutorBot()},
		{"aula_agendada", AutorBot()},
		{"compareceu", AutorUsuario(atendente)},
		{"em_fechamento", AutorUsuario(atendente)},
		{"matriculado", AutorUsuario(atendente)},
	}
	for _, m := range mudancas {
		mudado, err := db.MudarEtapa(ctx, lead.ID, m.para, m.autor)
		if err != nil {
			t.Fatalf("mudar para %s: %v", m.para, err)
		}
		if mudado.Etapa != m.para {
			t.Errorf("o lead deveria estar em %s, está em %s", m.para, mudado.Etapa)
		}
	}

	historico, err := db.HistoricoDeEtapas(ctx, lead.ID)
	if err != nil {
		t.Fatalf("ler o histórico: %v", err)
	}
	if len(historico) != len(mudancas)+1 {
		t.Fatalf("esperava a criação e %d mudanças, veio %+v", len(mudancas), historico)
	}
	if criacao := historico[0]; criacao.De != "" || criacao.Para != "novo" || criacao.Autor != AutorBot() {
		t.Errorf("a primeira linha deveria ser a criação pelo bot: %+v", criacao)
	}
	anterior := "novo"
	for i, m := range mudancas {
		linha := historico[i+1]
		if linha.De != anterior || linha.Para != m.para || linha.Autor != m.autor {
			t.Errorf("linha %d inesperada: %+v", i+1, linha)
		}
		if time.Since(linha.Em).Abs() > time.Minute {
			t.Errorf("linha %d sem horário plausível: %s", i+1, linha.Em)
		}
		anterior = m.para
	}
}

// A recusa não deixa rastro: nem a etapa muda, nem o histórico ganha linha.
func TestMudarEtapaRecusadaNaoMudaNada(t *testing.T) {
	db, ctx := bancoMigrado(t)
	lead := leadNovo(t, ctx, db, "+5511900000052")

	_, err := db.MudarEtapa(ctx, lead.ID, "matriculado", AutorBot())
	var invalida *TransicaoInvalida
	if !errors.As(err, &invalida) {
		t.Fatalf("esperava TransicaoInvalida, veio %v", err)
	}
	lido, err := db.LeadPorID(ctx, lead.ID)
	if err != nil {
		t.Fatalf("ler o lead: %v", err)
	}
	if lido.Etapa != "novo" {
		t.Errorf("a etapa não deveria mudar, veio %s", lido.Etapa)
	}
	if total := contar(t, ctx, db, "lead_etapa"); total != 1 {
		t.Errorf("só a criação deveria estar no histórico, veio %d", total)
	}
}

func TestMudarEtapaDeLeadInexistente(t *testing.T) {
	db, ctx := bancoMigrado(t)
	_, err := db.MudarEtapa(ctx, uuid.Must(uuid.NewV7()).String(), "qualificado", AutorBot())
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("esperava ErrNotFound, veio %v", err)
	}
}

// A mesma mudança pedida ao mesmo tempo acontece uma vez só: quem espera a trava é validado contra a
// etapa nova, e é recusado.
func TestMudarEtapaAoMesmoTempoAconteceUmaVez(t *testing.T) {
	db, ctx := bancoMigrado(t)
	lead := leadNovo(t, ctx, db, "+5511900000053")

	const pedidos = 8
	erros := make([]error, pedidos)
	var wg sync.WaitGroup
	for i := range pedidos {
		wg.Go(func() { _, erros[i] = db.MudarEtapa(ctx, lead.ID, "qualificado", AutorBot()) })
	}
	wg.Wait()

	passaram := 0
	for _, err := range erros {
		var invalida *TransicaoInvalida
		switch {
		case err == nil:
			passaram++
		case !errors.As(err, &invalida):
			t.Errorf("a recusa deveria ser TransicaoInvalida, veio %v", err)
		}
	}
	if passaram != 1 {
		t.Errorf("uma mudança deveria passar, passaram %d", passaram)
	}
	if total := contar(t, ctx, db, "lead_etapa"); total != 2 {
		t.Errorf("esperava a criação e uma mudança, veio %d", total)
	}
}

// Os `CHECK` do histórico e a origem aceitam o mesmo conjunto das constantes, e o banco recusa sozinho
// a matrícula sem humano e o usuário sem id.
func TestOsConjuntosDaEtapaEDaOrigemSaoOsDoCodigo(t *testing.T) {
	db, ctx := bancoMigrado(t)
	lead := leadNovo(t, ctx, db, "+5511900000054")

	for constraint, doCodigo := range map[string][]string{
		"ck_lead_etapa_de":   EtapasDoFunil,
		"ck_lead_etapa_para": EtapasDoFunil,
		"ck_lead_origem":     OrigensDoLead,
	} {
		doCheck := map[string]bool{}
		for _, valor := range valoresDoCheck(t, ctx, db, constraint) {
			doCheck[valor] = true
		}
		if len(doCheck) != len(doCodigo) {
			t.Errorf("o `CHECK` %s tem %d valores e a constante tem %d", constraint, len(doCheck), len(doCodigo))
		}
		for _, valor := range doCodigo {
			if !doCheck[valor] {
				t.Errorf("o valor %q está na constante e não no `CHECK` %s", valor, constraint)
			}
		}
	}

	for nome, valores := range map[string]string{
		"matrícula pelo bot": `'em_fechamento', 'matriculado', 'bot'`,
		"usuário sem id":     `'novo', 'qualificado', 'usuario'`,
		"autor de fora":      `'novo', 'qualificado', 'sistema'`,
	} {
		if _, err := db.Pool.Exec(ctx, `
			insert into lead_etapa (id, lead_id, de, para, autor)
			values (gen_random_uuid(), $1, `+valores+`)`, lead.ID); err == nil {
			t.Errorf("o banco aceitou %s", nome)
		}
	}
}

func TestCriarLeadGuardaOrigemECampanhaEExigeAutor(t *testing.T) {
	db, ctx := bancoMigrado(t)
	contato := inserirContato(t, ctx, db, "+5511900000055", "Ana")

	lead, err := db.CriarLead(ctx, NovoLead{
		Autor: AutorBot(), ContatoID: contato, AlunoNome: "Ana",
		Origem: ptrDe("anuncio"), Campanha: ptrDe("volta-as-aulas"),
	})
	if err != nil {
		t.Fatalf("criar o lead: %v", err)
	}
	if lead.Origem == nil || *lead.Origem != "anuncio" || lead.Campanha == nil || *lead.Campanha != "volta-as-aulas" {
		t.Errorf("origem e campanha inesperadas: %v, %v", lead.Origem, lead.Campanha)
	}
	if lead.DonoID != nil {
		t.Errorf("o lead nasce sem dono, veio %s", *lead.DonoID)
	}

	if _, err := db.CriarLead(ctx, NovoLead{ContatoID: contato, AlunoNome: "Beto"}); !errors.Is(err, errAutorAusente) {
		t.Errorf("criar sem autor deveria ser recusado, veio %v", err)
	}
	if total := contar(t, ctx, db, "lead"); total != 1 {
		t.Errorf("a recusa não deveria gravar lead, há %d", total)
	}
}

func TestDonoDoLeadEhAlguemAtivoQueAtende(t *testing.T) {
	db, ctx := bancoMigrado(t)
	lead := leadNovo(t, ctx, db, "+5511900000056")
	atendente := inserirUsuario(t, db, "atendente@escola.test", "atendente", true)
	admin := inserirUsuario(t, db, "admin@escola.test", "admin", true)

	for _, dono := range []string{atendente, admin} {
		corrigido, err := db.AtualizarLead(ctx, lead.ID, AlteracaoDeLead{DonoID: &dono})
		if err != nil {
			t.Fatalf("atribuir o dono: %v", err)
		}
		if corrigido.DonoID == nil || *corrigido.DonoID != dono {
			t.Errorf("o dono deveria ser %s, veio %v", dono, corrigido.DonoID)
		}
	}

	for nome, dono := range map[string]string{
		"professora":  inserirUsuario(t, db, "professora@escola.test", "professora", true),
		"desativado":  inserirUsuario(t, db, "saiu@escola.test", "atendente", false),
		"inexistente": uuid.Must(uuid.NewV7()).String(),
	} {
		_, err := db.AtualizarLead(ctx, lead.ID, AlteracaoDeLead{DonoID: &dono, AlunoNome: ptrDe("Outro")})
		var invalido *LeadInvalido
		if !errors.As(err, &invalido) || invalido.Violacoes[0].Codigo != "DONO_INVALIDO" {
			t.Errorf("%s: esperava DONO_INVALIDO, veio %v", nome, err)
		}
	}
	// A recusa desfaz a correção inteira, e o dono válido continua.
	lido, err := db.LeadPorID(ctx, lead.ID)
	if err != nil {
		t.Fatalf("ler o lead: %v", err)
	}
	if lido.Aluno.Nome != "Ana" || lido.DonoID == nil || *lido.DonoID != admin {
		t.Errorf("a recusa não deveria mudar o lead: %+v", lido)
	}
}

func TestMigracao0005SobeDesceEReaplica(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	dsn := startPostgres(t)
	base := Migracoes()

	afirmar := func(etapa string, quero bool) {
		t.Helper()
		if tem := existsTable(t, ctx, dsn, "lead_etapa"); tem != quero {
			t.Fatalf("%s: a tabela lead_etapa deveria existir=%v", etapa, quero)
		}
		for _, coluna := range []string{"origem", "campanha", "dono_id"} {
			if tem := existsColumn(t, ctx, dsn, "lead", coluna); tem != quero {
				t.Fatalf("%s: a coluna %s deveria existir=%v", etapa, coluna, quero)
			}
		}
	}

	if err := Aplicar(ctx, dsn, base, "up"); err != nil {
		t.Fatalf("up: %v", err)
	}
	afirmar("o up", true)
	descerAte(t, ctx, dsn, base, func() bool { return !existsTable(t, ctx, dsn, "lead_etapa") })
	afirmar("o down", false)
	if !existsTable(t, ctx, dsn, "lead") {
		t.Error("o down não deveria levar o lead")
	}
	if err := Aplicar(ctx, dsn, base, "up"); err != nil {
		t.Fatalf("reaplicar: %v", err)
	}
	afirmar("o up depois do down", true)
}
