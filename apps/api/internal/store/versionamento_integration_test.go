//go:build integration

package store

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
)

// publicadorDeTeste cria um app_user para ser o autor da publicação. A auditoria guarda id de
// usuário com FK `RESTRICT` para `app_user`, e é o ator que prova "quem publicou"; sem a linha, a
// publicação nem acontece (ato e prova são a mesma transação, ADR-018).
func publicadorDeTeste(t *testing.T, ctx context.Context, db *Postgres, email string) string {
	t.Helper()

	id, err := uuid.NewV7()
	if err != nil {
		t.Fatalf("gerar id do publicador: %v", err)
	}
	if _, err := db.Pool.Exec(ctx, `
		insert into app_user (id, email, password_hash, role, active)
		values ($1, $2, 'hash-de-teste', 'admin', true)`, id.String(), email); err != nil {
		t.Fatalf("inserir o publicador: %v", err)
	}
	return id.String()
}

// A coluna existe no esquema? A leitura é pelo information_schema: o que o teste prova é o estado
// que a migração deixou, e não uma tabela de negócio a mais.
func existeColuna(ctx context.Context, db *Postgres, tabela, coluna string) bool {
	var existe bool
	err := db.Pool.QueryRow(ctx, `
		select exists (
			select 1 from information_schema.columns
			where table_name = $1 and column_name = $2)`, tabela, coluna).Scan(&existe)
	return err == nil && existe
}

// A coluna aceita nulo? É o que separa o rascunho (versão nula) da versão publicada (versão cheia).
func colunaAceitaNulo(ctx context.Context, db *Postgres, tabela, coluna string) bool {
	var nulavel string
	err := db.Pool.QueryRow(ctx, `
		select is_nullable from information_schema.columns
		where table_name = $1 and column_name = $2`, tabela, coluna).Scan(&nulavel)
	return err == nil && nulavel == "YES"
}

// Critério de aceite: **publicação grava quem publicou**. Publicar materializa a versão a partir do
// rascunho e, na mesma transação, registra a linha da trilha com o ator e o número recém-criado
// (ADR-008, regra 2; ADR-018). Publicar sem rascunho não é ato.
func TestPublicarGravaQuemPublicou(t *testing.T) {
	db, ctx := bancoMigrado(t)

	publicador := publicadorDeTeste(t, ctx, db, "quem-publica@escola.test")

	if _, err := db.CriarRascunho(ctx, playbookDeTeste()); err != nil {
		t.Fatalf("criar o rascunho: %v", err)
	}

	publicado, err := db.PublicarPlaybook(ctx, AuditEvent{AtorID: publicador, RequestID: "req-96"})
	if err != nil {
		t.Fatalf("publicar: %v", err)
	}
	if publicado.Version != 1 {
		t.Fatalf("a primeira publicação é a versão 1, veio %d", publicado.Version)
	}

	// A trilha guarda o ato, o alvo (a versão) e o motivo (o número), e **não** o conteúdo do
	// roteiro (ADR-019).
	var ator *string
	var alvo, motivo string
	if err := db.Pool.QueryRow(ctx, `
		select actor_id, target, reason from audit_log where action = $1`,
		ActionPlaybookPublicado).Scan(&ator, &alvo, &motivo); err != nil {
		t.Fatalf("ler a auditoria da publicação: %v", err)
	}
	if ator == nil || *ator != publicador {
		t.Errorf("quem publicou: veio %v, esperava %s", ator, publicador)
	}
	if alvo != publicado.ID {
		t.Errorf("o alvo da trilha é a versão publicada: veio %q, esperava %q", alvo, publicado.ID)
	}
	if motivo != "versão 1" {
		t.Errorf("o motivo diz a versão publicada: veio %q", motivo)
	}

	// Sem rascunho não há versão nova a materializar — e não há ato a auditar.
	if _, err := db.PublicarPlaybook(ctx, AuditEvent{AtorID: publicador}); err != ErrSemRascunho {
		t.Fatalf("publicar sem rascunho: esperava ErrSemRascunho, veio %v", err)
	}
}

// Critério de aceite: **a conversa iniciada na v1 continua na v1 depois de publicar a v2**. O
// vínculo é gravado no começo da conversa e não se move: publicar uma versão nova cria outro
// instantâneo, e a versão anterior permanece, intacta, para quem começou nela (ADR-008, regra 2).
func TestConversaPresaAVersaoNaoMudaAoPublicarOutra(t *testing.T) {
	db, ctx := bancoMigrado(t)

	publicador := publicadorDeTeste(t, ctx, db, "publica-v1-v2@escola.test")

	// A v1 nasce do rascunho e ganha número na publicação.
	pb1 := playbookDeTeste()
	if _, err := db.CriarRascunho(ctx, pb1); err != nil {
		t.Fatalf("criar o rascunho da v1: %v", err)
	}
	v1, err := db.PublicarPlaybook(ctx, AuditEvent{AtorID: publicador})
	if err != nil {
		t.Fatalf("publicar a v1: %v", err)
	}

	// A conversa nasce pelo caminho do produto — a ingestão abre a conversa — e **já vem presa** à
	// versão publicada no momento da abertura (a v1), sem `UPDATE` de fixture: gravar o vínculo é o
	// que a #96 entrega no caminho real.
	conversa := mensagemDe(t, ctx, db, "wamid.da.v1", "+5511911111111", instanteDoTeste)
	inicial, err := db.PlaybookDaConversa(ctx, conversa)
	if err != nil {
		t.Fatalf("a conversa deveria nascer presa à v1: %v", err)
	}
	if inicial.ID != v1.ID {
		t.Fatalf("a conversa deveria começar na v1: veio id %s", inicial.ID)
	}

	// Editar cria um rascunho novo — a v2 em elaboração —, e publicar incrementa o número.
	pb2 := playbookDeTeste()
	pb2.Perguntas[0].Texto = "Pergunta que mudou na v2"
	if _, err := db.CriarRascunho(ctx, pb2); err != nil {
		t.Fatalf("criar o rascunho da v2: %v", err)
	}
	v2, err := db.PublicarPlaybook(ctx, AuditEvent{AtorID: publicador})
	if err != nil {
		t.Fatalf("publicar a v2: %v", err)
	}
	if v2.Version != 2 {
		t.Fatalf("publicar de novo incrementa para a v2, veio %d", v2.Version)
	}
	if v2.ID == v1.ID {
		t.Fatal("a v2 é outro instantâneo, com id próprio")
	}

	// A conversa continua na v1, com o conteúdo da v1 — o vínculo não se moveu.
	lido, err := db.PlaybookDaConversa(ctx, conversa)
	if err != nil {
		t.Fatalf("ler o playbook da conversa: %v", err)
	}
	if lido.ID != v1.ID || lido.Version != 1 {
		t.Errorf("a conversa deveria continuar na v1: veio id %s, versão %d", lido.ID, lido.Version)
	}
	if lido.Perguntas[0].Texto != pb1.Perguntas[0].Texto {
		t.Errorf("a conversa deveria ler o texto da v1: veio %q", lido.Perguntas[0].Texto)
	}

	// E a v1 continua publicada: as versões permanecem, imutáveis.
	antiga, err := db.LerPlaybook(ctx, v1.ID)
	if err != nil {
		t.Fatalf("reler a v1: %v", err)
	}
	if antiga.Version != 1 || antiga.Perguntas[0].Texto != pb1.Perguntas[0].Texto {
		t.Errorf("a v1 deveria permanecer intacta: veio versão %d, texto %q", antiga.Version, antiga.Perguntas[0].Texto)
	}

	// A v2 é outro instantâneo, com o texto novo.
	if v2.Perguntas[0].Texto != pb2.Perguntas[0].Texto {
		t.Errorf("a v2 deveria ter o texto novo: veio %q", v2.Perguntas[0].Texto)
	}
}

// A conversa sem vínculo — histórica, ou de quem não passa pelo roteiro — é ausência, não falha.
func TestConversaSemPlaybookEhAusencia(t *testing.T) {
	db, ctx := bancoMigrado(t)

	conversa := mensagemDe(t, ctx, db, "wamid.sem.playbook", "+5511922222222", instanteDoTeste)

	if _, err := db.PlaybookDaConversa(ctx, conversa); err != ErrNotFound {
		t.Fatalf("esperava ErrNotFound, veio %v", err)
	}
	if _, err := db.PlaybookDaConversa(ctx, "00000000-0000-0000-0000-000000000000"); err != ErrNotFound {
		t.Fatalf("conversa inexistente: esperava ErrNotFound, veio %v", err)
	}
}

// A 0010 aplica, reaplica e reverte: o vínculo entra, `version` deixa de ser obrigatória (o
// rascunho é a versão sem número), e o `down` — que descarta o rascunho para `version` voltar a
// ser obrigatória — roda e reaplica.
func TestVersionamentoMigracaoSobeReaplicaEDesce(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	dsn := startPostgres(t)

	if err := Aplicar(ctx, dsn, Migracoes(), "up"); err != nil {
		t.Fatalf("up: %v", err)
	}

	db, err := Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("conectar: %v", err)
	}
	defer db.Close()

	if !existeColuna(ctx, db, "conversa", "playbook_id") {
		t.Fatal("o up deveria criar conversa.playbook_id")
	}
	if !colunaAceitaNulo(ctx, db, "playbook", "version") {
		t.Fatal("o up deveria tornar playbook.version nula-ável")
	}

	// Um rascunho entra sem número; o segundo é recusado pelo índice único parcial — só existe um.
	if _, err := db.CriarRascunho(ctx, playbookDeTeste()); err != nil {
		t.Fatalf("criar o rascunho: %v", err)
	}
	if _, err := db.Pool.Exec(ctx, `
		insert into playbook (id, version, avaliacao_idade_min, avaliacao_idade_max, retorno_meses)
		values (gen_random_uuid(), null, 3, 5, 6)`); err == nil {
		t.Fatal("o banco deveria recusar um segundo rascunho")
	}

	// `down` reverte a 0010: o rascunho é descartado e `version` volta a ser obrigatória.
	if err := Aplicar(ctx, dsn, Migracoes(), "down"); err != nil {
		t.Fatalf("down: %v", err)
	}
	if existeColuna(ctx, db, "conversa", "playbook_id") {
		t.Fatal("o down deveria derrubar conversa.playbook_id")
	}
	if colunaAceitaNulo(ctx, db, "playbook", "version") {
		t.Fatal("o down deveria voltar playbook.version a NOT NULL")
	}

	// Reaplicar: o ciclo precisa fechar.
	if err := Aplicar(ctx, dsn, Migracoes(), "up"); err != nil {
		t.Fatalf("reaplicar: %v", err)
	}
	if !existeColuna(ctx, db, "conversa", "playbook_id") {
		t.Fatal("o up deveria recriar conversa.playbook_id")
	}
}
