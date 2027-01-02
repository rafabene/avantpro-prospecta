//go:build integration

package store

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
)

// inserirContato cria o dono do funil direto na tabela: a ingestão já tem os testes dela, e o que o
// lead precisa é só o contato existindo.
func inserirContato(t *testing.T, ctx context.Context, db *Postgres, telefone, nome string) string {
	t.Helper()
	id := uuid.Must(uuid.NewV7()).String()
	if _, err := db.Pool.Exec(ctx,
		`insert into contato (id, telefone, nome) values ($1, $2, $3)`, id, telefone, nome); err != nil {
		t.Fatalf("inserir o contato %s: %v", telefone, err)
	}
	return id
}

func inserirAluno(t *testing.T, ctx context.Context, db *Postgres, nome string) string {
	t.Helper()
	id := uuid.Must(uuid.NewV7()).String()
	if _, err := db.Pool.Exec(ctx,
		`insert into aluno (id, nome) values ($1, $2)`, id, nome); err != nil {
		t.Fatalf("inserir o aluno %s: %v", nome, err)
	}
	return id
}

// O que o `boas_vindas` pede e o modelo não guardava: o aluno (nome e idade) e quem escreve. O lead
// nasce `novo`, e o aluno volta na leitura — a cópia (#258) é quem lê o par depois.
func TestCriarLeadGuardaOAlunoEQuemEscreve(t *testing.T) {
	db, ctx := bancoMigrado(t)
	contato := inserirContato(t, ctx, db, "+5511900000011", "Ana")

	criado, err := db.CriarLead(ctx, NovoLead{
		Autor: AutorBot(), ContatoID: contato, AlunoNome: "Ana", AlunoIdade: ptrDe(9), QuemEscreve: ptrDe("responsavel"),
	})
	if err != nil {
		t.Fatalf("criar o lead: %v", err)
	}
	if criado.Etapa != "novo" {
		t.Errorf("o lead nasce `novo`, veio %q", criado.Etapa)
	}
	if criado.Aluno.Nome != "Ana" || criado.Aluno.Idade == nil || *criado.Aluno.Idade != 9 {
		t.Errorf("aluno inesperado: %+v", criado.Aluno)
	}
	if criado.QuemEscreve == nil || *criado.QuemEscreve != "responsavel" {
		t.Errorf("quem escreve inesperado: %v", criado.QuemEscreve)
	}

	lido, err := db.LeadPorID(ctx, criado.ID)
	if err != nil {
		t.Fatalf("ler o lead: %v", err)
	}
	if lido.Aluno.Nome != "Ana" || lido.ID != criado.ID || lido.ContatoID != contato {
		t.Errorf("o lead lido deveria ser o criado: %+v", lido)
	}
}

// Nulo é o estado válido da entrada que ainda não respondeu; a correção do atendente — ou a resposta
// que chega depois — preenche o que faltava sem apagar o resto.
func TestQuemEscreveNuloEAcorrecaoParcial(t *testing.T) {
	db, ctx := bancoMigrado(t)
	contato := inserirContato(t, ctx, db, "+5511900000012", "Ana")

	criado, err := db.CriarLead(ctx, NovoLead{Autor: AutorBot(), ContatoID: contato, AlunoNome: "Ana"})
	if err != nil {
		t.Fatalf("criar o lead: %v", err)
	}
	if criado.QuemEscreve != nil {
		t.Errorf("sem resposta sobre quem escreve, o campo é nulo: %v", *criado.QuemEscreve)
	}
	if criado.Aluno.Idade != nil {
		t.Errorf("idade não perguntada é nula: %v", *criado.Aluno.Idade)
	}

	corrigido, err := db.AtualizarLead(ctx, criado.ID, AlteracaoDeLead{
		QuemEscreve: ptrDe("aluno"), AlunoNome: ptrDe("Ana Maria"),
	})
	if err != nil {
		t.Fatalf("corrigir o lead: %v", err)
	}
	if corrigido.QuemEscreve == nil || *corrigido.QuemEscreve != "aluno" {
		t.Errorf("a correção deveria gravar quem escreve: %v", corrigido.QuemEscreve)
	}
	if corrigido.Aluno.Nome != "Ana Maria" {
		t.Errorf("a correção deveria gravar o nome: %q", corrigido.Aluno.Nome)
	}
	if corrigido.Aluno.Idade != nil {
		t.Errorf("o que a correção não trouxe não muda: %v", *corrigido.Aluno.Idade)
	}

	// A idade que chega depois entra sem apagar o nome que já estava lá.
	comIdade, err := db.AtualizarLead(ctx, criado.ID, AlteracaoDeLead{AlunoIdade: ptrDe(10)})
	if err != nil {
		t.Fatalf("corrigir a idade: %v", err)
	}
	if comIdade.Aluno.Idade == nil || *comIdade.Aluno.Idade != 10 || comIdade.Aluno.Nome != "Ana Maria" {
		t.Errorf("idade e nome inesperados: %+v", comIdade.Aluno)
	}
}

// Um responsável pode falar por dois alunos: são **dois** leads do mesmo contato, cada um com o seu
// aluno — e é por isso que o nome do aluno não pode ser coluna única do contato.
func TestResponsavelComDoisAlunosNaoSeConfunde(t *testing.T) {
	db, ctx := bancoMigrado(t)
	contato := inserirContato(t, ctx, db, "+5511900000013", "Mãe da Ana")

	ana, err := db.CriarLead(ctx, NovoLead{
		Autor: AutorBot(), ContatoID: contato, AlunoNome: "Ana", AlunoIdade: ptrDe(9), QuemEscreve: ptrDe("responsavel"),
	})
	if err != nil {
		t.Fatalf("criar o lead da Ana: %v", err)
	}
	beto, err := db.CriarLead(ctx, NovoLead{
		Autor: AutorBot(), ContatoID: contato, AlunoNome: "Beto", AlunoIdade: ptrDe(5), QuemEscreve: ptrDe("responsavel"),
	})
	if err != nil {
		t.Fatalf("criar o lead do Beto: %v", err)
	}

	if ana.AlunoID == beto.AlunoID {
		t.Fatalf("os dois alunos deveriam ser linhas distintas: %s", ana.AlunoID)
	}
	lida, err := db.LeadPorID(ctx, ana.ID)
	if err != nil {
		t.Fatalf("ler o lead da Ana: %v", err)
	}
	lidoBeto, err := db.LeadPorID(ctx, beto.ID)
	if err != nil {
		t.Fatalf("ler o lead do Beto: %v", err)
	}
	if lida.Aluno.Nome != "Ana" || lidoBeto.Aluno.Nome != "Beto" {
		t.Errorf("os nomes se confundiram: %q e %q", lida.Aluno.Nome, lidoBeto.Aluno.Nome)
	}
	if lida.ContatoID != contato || lidoBeto.ContatoID != contato {
		t.Errorf("os dois leads são do mesmo contato: %s e %s", lida.ContatoID, lidoBeto.ContatoID)
	}
}

// O `retorno_6_meses` cita o aluno **meses depois**, com a conversa encerrada. O nome é do aluno, e não
// da conversa: apagar a conversa não pode levar o nome embora — é o que faz a mensagem existir depois.
func TestNomeDoAlunoSobreviveAoFimDaConversa(t *testing.T) {
	db, ctx := bancoMigrado(t)
	conversa := mensagemDe(t, ctx, db, "wamid.lead.1", "+5511900000014", instanteDoTeste)

	var contato string
	if err := db.Pool.QueryRow(ctx, `select contato_id from conversa where id = $1`, conversa).Scan(&contato); err != nil {
		t.Fatalf("ler o contato da conversa: %v", err)
	}
	criado, err := db.CriarLead(ctx, NovoLead{Autor: AutorBot(), ContatoID: contato, AlunoNome: "Ana", AlunoIdade: ptrDe(4)})
	if err != nil {
		t.Fatalf("criar o lead: %v", err)
	}

	// A conversa acaba — e some: o histórico dela é apagado (o conteúdo), e o lead não é conversa.
	if _, err := db.Pool.Exec(ctx, `delete from conversa where id = $1`, conversa); err != nil {
		t.Fatalf("apagar a conversa: %v", err)
	}
	if total := contar(t, ctx, db, "conversa"); total != 0 {
		t.Fatalf("a conversa deveria ter sumido, sobraram %d", total)
	}

	lido, err := db.LeadPorID(ctx, criado.ID)
	if err != nil {
		t.Fatalf("ler o lead depois do fim da conversa: %v", err)
	}
	if lido.Aluno.Nome != "Ana" || lido.Aluno.Idade == nil || *lido.Aluno.Idade != 4 {
		t.Errorf("o nome do aluno sobrevive à conversa: %+v", lido.Aluno)
	}
}

// Criar lead para contato que não existe é ausência (`ErrNotFound`), e não erro cru de FK.
func TestLeadDeContatoInexistente(t *testing.T) {
	db, ctx := bancoMigrado(t)

	_, err := db.CriarLead(ctx, NovoLead{Autor: AutorBot(), ContatoID: uuid.Must(uuid.NewV7()).String(), AlunoNome: "Ana"})
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("esperava ErrNotFound, veio %v", err)
	}
}

// Corrigir lead que não existe é ausência, e não 500.
func TestCorrigirLeadInexistente(t *testing.T) {
	db, ctx := bancoMigrado(t)

	_, err := db.AtualizarLead(ctx, uuid.Must(uuid.NewV7()).String(), AlteracaoDeLead{QuemEscreve: ptrDe("aluno")})
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("esperava ErrNotFound, veio %v", err)
	}
}

// lerTexto lê um único valor como texto — a resposta curta que a derivação de papel devolve.
func lerTexto(t *testing.T, ctx context.Context, db *Postgres, query string, args ...any) string {
	t.Helper()
	var valor string
	if err := db.Pool.QueryRow(ctx, query, args...).Scan(&valor); err != nil {
		t.Fatalf("consultar: %v", err)
	}
	return valor
}

// A relação contato → lead (1:N) é o que sustenta a derivação de papel da ADR-010: **o papel é do
// contato**, e sai dos leads dele. O irmão é o caso que a própria ADR-010 nomeia — um contato com um
// lead `matriculado` e outro em qualificação responde `aluno`, e por isso a conversa vai para humano e
// o bot não capta o segundo aluno naquele número.
//
// A derivação em si é a F0.5; o que este teste prova é que **o dado a sustenta** — a consulta abaixo é a
// da ADR-010 sobre `lead.contato_id`, e é ela que o índice `idx_lead_contato_id` serve.
func TestOPapelDoContatoSeDerivaDosLeadsDaADR010(t *testing.T) {
	db, ctx := bancoMigrado(t)

	const papel = `
		select case
			when exists (select 1 from lead where contato_id = $1 and etapa = 'matriculado') then 'aluno'
			when exists (select 1 from lead where contato_id = $1 and etapa <> 'perdido')     then 'lead'
			else 'desconhecido'
		end`

	etapa := func(id, valor string) {
		t.Helper()
		if _, err := db.Pool.Exec(ctx, `update lead set etapa = $2 where id = $1`, id, valor); err != nil {
			t.Fatalf("marcar a etapa %s: %v", valor, err)
		}
	}

	// Contato sem lead nenhum: quem escreve é desconhecido — o playbook de captação começa.
	semLead := inserirContato(t, ctx, db, "+5511900000021", "sem funil")
	if veio := lerTexto(t, ctx, db, papel, semLead); veio != "desconhecido" {
		t.Errorf("contato sem lead deveria ser desconhecido, veio %q", veio)
	}

	// Um lead em qualificação: é `lead`, e o playbook continua de onde parou.
	emQualificacao := inserirContato(t, ctx, db, "+5511900000022", "Ana")
	novo, err := db.CriarLead(ctx, NovoLead{Autor: AutorBot(), ContatoID: emQualificacao, AlunoNome: "Ana", AlunoIdade: ptrDe(9)})
	if err != nil {
		t.Fatalf("criar o lead: %v", err)
	}
	if veio := lerTexto(t, ctx, db, papel, emQualificacao); veio != "lead" {
		t.Errorf("contato com lead em qualificação deveria ser lead, veio %q", veio)
	}

	// Perdido não é lead ativo: o funil do contato reinicia se ele voltar.
	etapa(novo.ID, "perdido")
	if veio := lerTexto(t, ctx, db, papel, emQualificacao); veio != "desconhecido" {
		t.Errorf("contato só com lead perdido deveria ser desconhecido, veio %q", veio)
	}

	// O irmão: o primeiro filho matriculou e o segundo está na qualificação. O papel é **um só**, do
	// contato — `aluno` —, e é o que manda a conversa para humano (ADR-010).
	irmaos := inserirContato(t, ctx, db, "+5511900000023", "mãe de dois")
	ana, err := db.CriarLead(ctx, NovoLead{Autor: AutorBot(), ContatoID: irmaos, AlunoNome: "Ana", AlunoIdade: ptrDe(9)})
	if err != nil {
		t.Fatalf("criar o lead da Ana: %v", err)
	}
	beto, err := db.CriarLead(ctx, NovoLead{Autor: AutorBot(), ContatoID: irmaos, AlunoNome: "Beto", AlunoIdade: ptrDe(5)})
	if err != nil {
		t.Fatalf("criar o lead do Beto: %v", err)
	}
	etapa(ana.ID, "matriculado")
	if veio := lerTexto(t, ctx, db, papel, irmaos); veio != "aluno" {
		t.Errorf("irmão de matriculado deveria dar o papel aluno ao contato, veio %q", veio)
	}
	// E os dois funis são independentes: o do Beto segue em qualificação.
	if beto.Etapa != "novo" || beto.Aluno.Nome != "Beto" {
		t.Errorf("o funil do segundo filho é dele: %+v", beto)
	}
}

// A ADR-019 apaga o **conteúdo** e mantém os metadados de funil. O que a rotina de retenção fará com a
// conversa não leva o lead, o aluno nem o `quem_escreve` — é isso que faz a `retorno_6_meses` citar
// quem fez a aula meses depois, e é por isso que o dado mora no funil, e não na conversa.
//
// E o aluno se **esvazia no lugar**: `nome` = ” e `idade` = NULL são estados válidos, e a linha
// continua sendo o que o lead precisa para existir.
func TestOFunilSobreviveAoPurgeDoConteudoDaConversa(t *testing.T) {
	db, ctx := bancoMigrado(t)
	conversa := mensagemDe(t, ctx, db, "wamid.lead.2", "+5511900000024", instanteDoTeste)

	var contato string
	if err := db.Pool.QueryRow(ctx, `select contato_id from conversa where id = $1`, conversa).Scan(&contato); err != nil {
		t.Fatalf("ler o contato da conversa: %v", err)
	}
	criado, err := db.CriarLead(ctx, NovoLead{
		Autor: AutorBot(), ContatoID: contato, AlunoNome: "Ana", AlunoIdade: ptrDe(4), QuemEscreve: ptrDe("responsavel"),
	})
	if err != nil {
		t.Fatalf("criar o lead: %v", err)
	}

	// O purge da ADR-019: o conteúdo da conversa sai (as mensagens), o metadado de funil fica.
	if _, err := db.Pool.Exec(ctx, `delete from mensagem where conversa_id = $1`, conversa); err != nil {
		t.Fatalf("apagar o conteúdo da conversa: %v", err)
	}
	if total := contar(t, ctx, db, "mensagem"); total != 0 {
		t.Fatalf("o conteúdo deveria ter sido apagado, sobraram %d mensagens", total)
	}

	lido, err := db.LeadPorID(ctx, criado.ID)
	if err != nil {
		t.Fatalf("ler o lead depois do purge: %v", err)
	}
	if lido.Aluno.Nome != "Ana" || lido.Aluno.Idade == nil || *lido.Aluno.Idade != 4 {
		t.Errorf("o aluno é metadado de funil e sobrevive ao purge: %+v", lido.Aluno)
	}
	if lido.QuemEscreve == nil || *lido.QuemEscreve != "responsavel" || lido.Etapa != "novo" {
		t.Errorf("a bandeira e a etapa sobrevivem ao purge: %+v", lido)
	}

	// O esvaziamento no lugar: o aluno perde o dado de pessoa e o lead continua de pé, porque a linha do
	// aluno é o que o `aluno_id` (NOT NULL) precisa.
	if _, err := db.Pool.Exec(ctx,
		`update aluno set nome = '', idade = null where id = $1`, lido.AlunoID); err != nil {
		t.Fatalf("esvaziar o aluno: %v", err)
	}
	esvaziado, err := db.LeadPorID(ctx, criado.ID)
	if err != nil {
		t.Fatalf("ler o lead com o aluno esvaziado: %v", err)
	}
	if esvaziado.Aluno.Nome != "" || esvaziado.Aluno.Idade != nil {
		t.Errorf("o aluno deveria estar esvaziado: %+v", esvaziado.Aluno)
	}
}

// O conjunto fechado do `quem_escreve` e o da `etapa` são os **mesmos** do `CHECK`, e é este teste que
// impede os dois de divergirem (padrão de dados e migrações): cada valor da constante é inserido na
// tabela e passa; o que está fora é recusado; e a definição do `CHECK`, lida do banco, tem exatamente
// os mesmos valores. `lista_interesse` **não** está no conjunto — ela é a entidade `interesse`
// (ADR-012), e não um estágio do lead.
func TestLeadAceitaCadaQuemEscreveEEtapaDaConstante(t *testing.T) {
	db, ctx := bancoMigrado(t)
	contato := inserirContato(t, ctx, db, "+5511900000015", "Ana")
	aluno := inserirAluno(t, ctx, db, "Ana")

	inserir := func(etapa, quemEscreve any) error {
		_, err := db.Pool.Exec(ctx, `
			insert into lead (id, contato_id, aluno_id, etapa, quem_escreve)
			values (gen_random_uuid(), $1, $2, coalesce($3::text, 'novo'), $4)`,
			contato, aluno, etapa, quemEscreve)
		return err
	}

	for _, quem := range QuemEscreveValores {
		if err := inserir("novo", quem); err != nil {
			t.Errorf("o `CHECK` recusou o quem_escreve %q, que está na constante do código: %v", quem, err)
		}
	}
	for _, etapa := range EtapasDoFunil {
		if err := inserir(etapa, nil); err != nil {
			t.Errorf("o `CHECK` recusou a etapa %q, que está na constante do código: %v", etapa, err)
		}
	}

	// Nulo passa: é a entrada que ainda não respondeu.
	if err := inserir(nil, nil); err != nil {
		t.Errorf("o quem_escreve nulo é estado válido: %v", err)
	}
	// O que não é do conjunto é recusado — inclusive `lista_interesse`, que é a `interesse` (ADR-012).
	if err := inserir("novo", "diretor"); err == nil {
		t.Error("o `CHECK` do quem_escreve aceitou diretor")
	}
	if err := inserir("lista_interesse", nil); err == nil {
		t.Error("o `CHECK` da etapa aceitou lista_interesse, que é a entidade `interesse` (ADR-012)")
	}
	if err := inserir("sumiu", nil); err == nil {
		t.Error("o `CHECK` da etapa aceitou um valor de fora")
	}

	for _, caso := range []struct {
		constraint string
		doCodigo   []string
	}{
		{"ck_lead_quem_escreve", QuemEscreveValores},
		{"ck_lead_etapa", EtapasDoFunil},
	} {
		doCheck := map[string]bool{}
		for _, valor := range valoresDoCheck(t, ctx, db, caso.constraint) {
			doCheck[valor] = true
		}
		if len(doCheck) != len(caso.doCodigo) {
			t.Fatalf("o `CHECK` %s tem %d valores e a constante tem %d",
				caso.constraint, len(doCheck), len(caso.doCodigo))
		}
		for _, valor := range caso.doCodigo {
			if !doCheck[valor] {
				t.Errorf("o valor %q está na constante e não no `CHECK` %s", valor, caso.constraint)
			}
		}
	}

	// A idade é uma faixa no banco, como no código: 121 não é idade de aluno.
	if _, err := db.Pool.Exec(ctx,
		`update aluno set idade = 121 where id = $1`, aluno); err == nil {
		t.Error("o `CHECK` da idade aceitou 121")
	}
}
