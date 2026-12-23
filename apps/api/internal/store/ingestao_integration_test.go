//go:build integration

package store

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/rafabene/avantpro-prospecta/apps/api/internal/whatsapp"
)

var instanteDoTeste = time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

// O store recebe o evento **já interpretado**: quem conhece o envelope do provedor é o
// adaptador, e a fronteira é a porta (ADR-017). Por isso o teste monta o evento à mão em vez de
// ler uma fixture de payload — e não é só estilo: a guarda de import recusa até o `_test.go`
// que importar o adaptador, e é bom que recuse.
func eventoDeTexto(wamid, telefone, texto string) whatsapp.Evento {
	return whatsapp.Evento{
		RecebidoEm: instanteDoTeste,
		Mensagens: []whatsapp.MensagemRecebida{{
			ID:         wamid,
			De:         whatsapp.Contato{Telefone: telefone, Nome: "Ana"},
			RecebidaEm: instanteDoTeste,
			Tipo:       "text",
			Texto:      texto,
		}},
	}
}

func bancoMigrado(t *testing.T) (*Postgres, context.Context) {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	t.Cleanup(cancel)

	dsn := startPostgres(t)
	if err := Aplicar(ctx, dsn, Migracoes(), "up"); err != nil {
		t.Fatalf("aplicar migrações: %v", err)
	}
	db, err := Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("conectar: %v", err)
	}
	t.Cleanup(db.Close)
	return db, ctx
}

func contar(t *testing.T, ctx context.Context, db *Postgres, tabela string) int {
	t.Helper()
	var total int
	if err := db.Pool.QueryRow(ctx, "select count(*) from "+tabela).Scan(&total); err != nil {
		t.Fatalf("contar %s: %v", tabela, err)
	}
	return total
}

func TestIngestaoGravaContatoConversaEMensagem(t *testing.T) {
	db, ctx := bancoMigrado(t)

	if err := db.IngerirEvento(ctx, eventoDeTexto("wamid.1", "+5511999999999", "Boa tarde!")); err != nil {
		t.Fatalf("ingerir: %v", err)
	}

	for tabela, quero := range map[string]int{"contato": 1, "conversa": 1, "mensagem": 1} {
		if veio := contar(t, ctx, db, tabela); veio != quero {
			t.Fatalf("%s: esperava %d, veio %d", tabela, quero, veio)
		}
	}

	var corpo, direcao, tipo, telefone string
	if err := db.Pool.QueryRow(ctx, `
		select m.corpo, m.direcao, m.tipo, c.telefone
		from mensagem m join conversa v on v.id = m.conversa_id join contato c on c.id = v.contato_id
		where m.wamid = 'wamid.1'`).Scan(&corpo, &direcao, &tipo, &telefone); err != nil {
		t.Fatalf("ler a mensagem: %v", err)
	}
	if corpo != "Boa tarde!" || direcao != "entrada" || tipo != "text" {
		t.Fatalf("mensagem: %q / %q / %q", corpo, direcao, tipo)
	}
	if telefone != "+5511999999999" {
		t.Fatalf("telefone tem de ficar em E.164: %q", telefone)
	}

	// A conversa guarda o instante da última mensagem recebida: é o que responde a janela de 24h
	// quando o provedor não responde (ADR-017, regra 5).
	var ultima *time.Time
	if err := db.Pool.QueryRow(ctx, `select ultima_mensagem_recebida_em from conversa`).Scan(&ultima); err != nil {
		t.Fatalf("ler a conversa: %v", err)
	}
	if ultima == nil || !ultima.UTC().Equal(instanteDoTeste) {
		t.Fatalf("última mensagem recebida: %v", ultima)
	}
}

// O critério da issue: a entrega é "ao menos uma vez", e repetir não pode virar segunda
// mensagem. Três entregas do mesmo evento, uma mensagem.
func TestEntregaRepetidaNaoCriaSegundaMensagem(t *testing.T) {
	db, ctx := bancoMigrado(t)
	evento := eventoDeTexto("wamid.repetida", "+5511999999999", "oi")

	for entrega := 1; entrega <= 3; entrega++ {
		if err := db.IngerirEvento(ctx, evento); err != nil {
			t.Fatalf("entrega %d: %v", entrega, err)
		}
	}

	for tabela, quero := range map[string]int{"contato": 1, "conversa": 1, "mensagem": 1} {
		if veio := contar(t, ctx, db, tabela); veio != quero {
			t.Fatalf("%s: três entregas do mesmo evento não podem criar %d", tabela, veio)
		}
	}

	// E a última mensagem recebida não anda para trás numa entrega atrasada.
	atrasada := eventoDeTexto("wamid.antiga", "+5511999999999", "antes")
	atrasada.Mensagens[0].RecebidaEm = instanteDoTeste.Add(-2 * time.Hour)
	if err := db.IngerirEvento(ctx, atrasada); err != nil {
		t.Fatalf("entrega atrasada: %v", err)
	}
	var ultima *time.Time
	if err := db.Pool.QueryRow(ctx, `select ultima_mensagem_recebida_em from conversa`).Scan(&ultima); err != nil {
		t.Fatalf("ler a conversa: %v", err)
	}
	if ultima == nil || !ultima.UTC().Equal(instanteDoTeste) {
		t.Fatalf("entrega atrasada não pode recuar o relógio da conversa: %v", ultima)
	}
}

func TestContatoSemTelefoneEntraPeloBSUID(t *testing.T) {
	db, ctx := bancoMigrado(t)

	comBSUID := func(wamid, bsuid string) whatsapp.Evento {
		return whatsapp.Evento{
			RecebidoEm: instanteDoTeste,
			Mensagens: []whatsapp.MensagemRecebida{{
				ID: wamid, De: whatsapp.Contato{BSUID: bsuid}, RecebidaEm: instanteDoTeste,
				Tipo: "text", Texto: "oi",
			}},
		}
	}

	if err := db.IngerirEvento(ctx, comBSUID("wamid.b1", "BR.134912086")); err != nil {
		t.Fatalf("ingerir: %v", err)
	}
	// Um segundo contato sem telefone não pode colidir com o primeiro: é o NULL no índice único
	// (e não a string vazia) que garante isso.
	if err := db.IngerirEvento(ctx, comBSUID("wamid.b2", "BR.999999999")); err != nil {
		t.Fatalf("segundo contato sem telefone: %v", err)
	}

	if veio := contar(t, ctx, db, "contato"); veio != 2 {
		t.Fatalf("esperava dois contatos, veio %d", veio)
	}
	var bsuid string
	var telefone *string
	if err := db.Pool.QueryRow(ctx, `select bsuid, telefone from contato order by bsuid limit 1`).Scan(&bsuid, &telefone); err != nil {
		t.Fatalf("ler o contato: %v", err)
	}
	if bsuid != "BR.134912086" || telefone != nil {
		t.Fatalf("contato por BSUID: %q / %v", bsuid, telefone)
	}
}

// Pessoa que troca de número vira contato novo: a ADR-002 assume o histórico dividido como
// dívida, em vez de a ingestão tentar adivinhar a fusão.
func TestTelefoneNovoNaoFundeContato(t *testing.T) {
	db, ctx := bancoMigrado(t)

	if err := db.IngerirEvento(ctx, eventoDeTexto("wamid.n1", "+5511999999999", "oi")); err != nil {
		t.Fatalf("primeiro: %v", err)
	}
	if err := db.IngerirEvento(ctx, eventoDeTexto("wamid.n2", "+5511988888888", "oi de novo")); err != nil {
		t.Fatalf("segundo: %v", err)
	}

	if veio := contar(t, ctx, db, "contato"); veio != 2 {
		t.Fatalf("número novo é contato novo: veio %d contato(s)", veio)
	}
}

// ecoDeTexto é a mensagem que o atendente mandou pelo WhatsApp Business app e voltou pelo
// webhook: saída, e não mensagem do contato.
func ecoDeTexto(wamid, telefone, texto string) whatsapp.Evento {
	return whatsapp.Evento{
		RecebidoEm: instanteDoTeste,
		Ecos: []whatsapp.Eco{{
			ID:        wamid,
			Para:      whatsapp.Contato{Telefone: telefone, Nome: "Ana"},
			EnviadaEm: instanteDoTeste,
			Tipo:      "text",
			Texto:     texto,
		}},
	}
}

// O atendente respondeu no celular: a mensagem entra na thread como saída, e a conversa passa a
// posse humana (ADR-005) — o estado que o bot e a cadência vão consultar para se calar.
func TestEcoDoAppEntraComoSaidaHumana(t *testing.T) {
	db, ctx := bancoMigrado(t)

	if err := db.IngerirEvento(ctx, ecoDeTexto("wamid.eco1", "+5511999999999", "Oi, Ana! Sexta temos vaga.")); err != nil {
		t.Fatalf("ingerir o eco: %v", err)
	}

	var direcao, origem, corpo string
	if err := db.Pool.QueryRow(ctx, `
		select direcao, origem, corpo from mensagem where wamid = 'wamid.eco1'`).Scan(&direcao, &origem, &corpo); err != nil {
		t.Fatalf("ler a mensagem: %v", err)
	}
	if direcao != "saida" || origem != "app" {
		t.Fatalf("o eco é saída humana: %q / %q", direcao, origem)
	}
	if corpo != "Oi, Ana! Sexta temos vaga." {
		t.Fatalf("corpo: %q", corpo)
	}

	var estado string
	var ultima, aguardando *time.Time
	if err := db.Pool.QueryRow(ctx, `select estado, ultima_mensagem_recebida_em, aguardando_desde from conversa`).Scan(&estado, &ultima, &aguardando); err != nil {
		t.Fatalf("ler a conversa: %v", err)
	}
	if estado != "humano" {
		t.Fatalf("o eco põe a conversa sob posse humana: %q", estado)
	}
	// Quem abriu a conversa foi o atendente, pelo app: ela não passou pela fila.
	if aguardando != nil {
		t.Fatalf("conversa aberta pelo app não espera humano: %v", aguardando)
	}
	// Resposta pelo app **não** abre nem estende a janela de 24h (ADR-016): quem respondeu fomos
	// nós, e o relógio da janela é a mensagem que chegou do contato.
	if ultima != nil {
		t.Fatalf("o eco não pode mexer na janela: %v", ultima)
	}

	// E a posse não se perde porque o contato voltou a falar.
	if err := db.IngerirEvento(ctx, eventoDeTexto("wamid.depois", "+5511999999999", "combinado")); err != nil {
		t.Fatalf("ingerir a entrada: %v", err)
	}
	if err := db.Pool.QueryRow(ctx, `select estado, ultima_mensagem_recebida_em from conversa`).Scan(&estado, &ultima); err != nil {
		t.Fatalf("ler a conversa: %v", err)
	}
	if estado != "humano" {
		t.Fatalf("a conversa continua humana: %q", estado)
	}
	if ultima == nil || !ultima.UTC().Equal(instanteDoTeste) {
		t.Fatalf("a entrada move a janela: %v", ultima)
	}
}

// A entrega é "ao menos uma vez": o eco repetido não vira segunda mensagem.
func TestEcoRepetidoNaoDuplica(t *testing.T) {
	db, ctx := bancoMigrado(t)
	eco := ecoDeTexto("wamid.eco.repetido", "+5511999999999", "oi")

	for entrega := 1; entrega <= 3; entrega++ {
		if err := db.IngerirEvento(ctx, eco); err != nil {
			t.Fatalf("entrega %d: %v", entrega, err)
		}
	}

	if veio := contar(t, ctx, db, "mensagem"); veio != 1 {
		t.Fatalf("três entregas do mesmo eco não podem criar %d mensagem(ns)", veio)
	}
}

// O eco do **nosso** próprio envio chega pelo mesmo caminho, mas já está gravado com
// `origem = api`. É a origem que separa "o atendente respondeu" de "nós respondemos": este não
// pode marcar posse humana.
func TestEcoDoNossoEnvioNaoMudaDono(t *testing.T) {
	db, ctx := bancoMigrado(t)

	if err := db.IngerirEvento(ctx, eventoDeTexto("wamid.entrada", "+5511999999999", "oi")); err != nil {
		t.Fatalf("ingerir a entrada: %v", err)
	}
	// A mensagem que a nossa porta de envio vai gravar (F0.4): aqui ela entra direto.
	nossa, _ := uuid.NewV7()
	if _, err := db.Pool.Exec(ctx, `
		insert into mensagem (id, conversa_id, wamid, direcao, origem, tipo, ocorrida_em)
		select $1, id, 'wamid.nossa', 'saida', 'api', 'text', $2 from conversa limit 1`,
		nossa.String(), instanteDoTeste); err != nil {
		t.Fatalf("gravar a mensagem nossa: %v", err)
	}

	if err := db.IngerirEvento(ctx, ecoDeTexto("wamid.nossa", "+5511999999999", "texto do nosso envio")); err != nil {
		t.Fatalf("ingerir o eco: %v", err)
	}

	var estado string
	if err := db.Pool.QueryRow(ctx, `select estado from conversa`).Scan(&estado); err != nil {
		t.Fatalf("ler a conversa: %v", err)
	}
	if estado != "aguardando_humano" {
		t.Fatalf("eco do nosso envio não muda dono: %q", estado)
	}
	if veio := contar(t, ctx, db, "mensagem"); veio != 2 {
		t.Fatalf("o eco não pode criar linha nova: %d mensagem(ns)", veio)
	}
}

// Contato que esconde o número entra pelo BSUID também na saída do app (ADR-002), como na
// entrada — e dois contatos sem telefone não podem colidir.
func TestEcoSemTelefoneEntraPeloBSUID(t *testing.T) {
	db, ctx := bancoMigrado(t)

	comBSUID := func(wamid, bsuid string) whatsapp.Evento {
		return whatsapp.Evento{
			RecebidoEm: instanteDoTeste,
			Ecos: []whatsapp.Eco{{
				ID: wamid, Para: whatsapp.Contato{BSUID: bsuid},
				EnviadaEm: instanteDoTeste, Tipo: "text", Texto: "oi",
			}},
		}
	}

	if err := db.IngerirEvento(ctx, comBSUID("wamid.ecob1", "BR.13491208655302741918")); err != nil {
		t.Fatalf("primeiro eco: %v", err)
	}
	if err := db.IngerirEvento(ctx, comBSUID("wamid.ecob2", "BR.99999999999999999999")); err != nil {
		t.Fatalf("segundo eco: %v", err)
	}

	if veio := contar(t, ctx, db, "contato"); veio != 2 {
		t.Fatalf("esperava dois contatos, veio %d", veio)
	}
	var bsuid string
	var telefone *string
	if err := db.Pool.QueryRow(ctx, `select bsuid, telefone from contato order by bsuid limit 1`).Scan(&bsuid, &telefone); err != nil {
		t.Fatalf("ler o contato: %v", err)
	}
	if bsuid != "BR.13491208655302741918" || telefone != nil {
		t.Fatalf("contato por BSUID: %q / %v", bsuid, telefone)
	}
}

// Conversa encerrada é histórico: a próxima mensagem abre outra, e o índice parcial garante que
// só existe uma aberta por contato.
func TestConversaEncerradaAbreOutra(t *testing.T) {
	db, ctx := bancoMigrado(t)

	if err := db.IngerirEvento(ctx, eventoDeTexto("wamid.c1", "+5511999999999", "primeira")); err != nil {
		t.Fatalf("primeira: %v", err)
	}
	if _, err := db.Pool.Exec(ctx, `update conversa set estado = 'encerrada' where estado <> 'encerrada'`); err != nil {
		t.Fatalf("encerrar: %v", err)
	}
	if err := db.IngerirEvento(ctx, eventoDeTexto("wamid.c2", "+5511999999999", "de novo")); err != nil {
		t.Fatalf("segunda: %v", err)
	}

	if veio := contar(t, ctx, db, "conversa"); veio != 2 {
		t.Fatalf("esperava duas conversas, veio %d", veio)
	}
	if veio := contar(t, ctx, db, "contato"); veio != 1 {
		t.Fatalf("o contato é o mesmo: veio %d", veio)
	}
}

// estadoDaConversa lê a única conversa do banco: estado e início da espera.
func estadoDaConversa(t *testing.T, ctx context.Context, db *Postgres) (string, *time.Time) {
	t.Helper()
	var estado string
	var aguardando *time.Time
	if err := db.Pool.QueryRow(ctx, `select estado, aguardando_desde from conversa`).Scan(&estado, &aguardando); err != nil {
		t.Fatalf("ler a conversa: %v", err)
	}
	return estado, aguardando
}

// Sem bot na v0.1, o contato novo cai direto na fila (ADR-005), esperando desde que escreveu.
func TestContatoNovoNasceAguardandoHumano(t *testing.T) {
	db, ctx := bancoMigrado(t)

	if err := db.IngerirEvento(ctx, eventoDeTexto("wamid.novo", "+5511999999999", "Quero agendar")); err != nil {
		t.Fatalf("ingerir: %v", err)
	}

	estado, aguardando := estadoDaConversa(t, ctx, db)
	if estado != "aguardando_humano" {
		t.Fatalf("a conversa nova nasce na fila: %q", estado)
	}
	if aguardando == nil || !aguardando.UTC().Equal(instanteDoTeste) {
		t.Fatalf("a espera começa quando o contato escreveu: %v", aguardando)
	}
}

// A fila é por tempo de espera: o lead que insiste não volta para o fim dela, e a entrega
// atrasada de uma mensagem antiga também não mexe no início.
func TestInicioDaEsperaNaoMudaComNovasMensagens(t *testing.T) {
	db, ctx := bancoMigrado(t)

	if err := db.IngerirEvento(ctx, eventoDeTexto("wamid.e1", "+5511999999999", "oi")); err != nil {
		t.Fatalf("primeira: %v", err)
	}
	for wamid, instante := range map[string]time.Time{
		"wamid.e2": instanteDoTeste.Add(5 * time.Minute),
		"wamid.e0": instanteDoTeste.Add(-5 * time.Minute),
	} {
		evento := eventoDeTexto(wamid, "+5511999999999", "alguém aí?")
		evento.Mensagens[0].RecebidaEm = instante
		if err := db.IngerirEvento(ctx, evento); err != nil {
			t.Fatalf("%s: %v", wamid, err)
		}
	}

	estado, aguardando := estadoDaConversa(t, ctx, db)
	if estado != "aguardando_humano" {
		t.Fatalf("a conversa continua na fila: %q", estado)
	}
	if aguardando == nil || !aguardando.UTC().Equal(instanteDoTeste) {
		t.Fatalf("o início da espera não muda com novas mensagens: %v", aguardando)
	}
	if veio := contar(t, ctx, db, "conversa"); veio != 1 {
		t.Fatalf("as mensagens do mesmo lead são a mesma conversa: %d", veio)
	}
}

// O atendente respondeu pelo app a quem estava na fila: a conversa sai dela e passa a ser dele.
func TestEcoTiraAConversaDaFila(t *testing.T) {
	db, ctx := bancoMigrado(t)

	if err := db.IngerirEvento(ctx, eventoDeTexto("wamid.fila", "+5511999999999", "oi")); err != nil {
		t.Fatalf("ingerir a entrada: %v", err)
	}
	if estado, _ := estadoDaConversa(t, ctx, db); estado != "aguardando_humano" {
		t.Fatalf("antes do eco, a conversa está na fila: %q", estado)
	}

	if err := db.IngerirEvento(ctx, ecoDeTexto("wamid.resposta", "+5511999999999", "Oi! Já te atendo.")); err != nil {
		t.Fatalf("ingerir o eco: %v", err)
	}
	if estado, _ := estadoDaConversa(t, ctx, db); estado != "humano" {
		t.Fatalf("o eco põe a conversa sob posse humana: %q", estado)
	}
}

// O banco recusa conversa na fila sem início de espera: ela ficaria fora da ordem e do SLA.
func TestConversaNaFilaExigeInicioDaEspera(t *testing.T) {
	db, ctx := bancoMigrado(t)

	if err := db.IngerirEvento(ctx, eventoDeTexto("wamid.r", "+5511999999999", "oi")); err != nil {
		t.Fatalf("ingerir: %v", err)
	}
	if _, err := db.Pool.Exec(ctx, `update conversa set aguardando_desde = null`); err == nil {
		t.Fatal("conversa em aguardando_humano sem aguardando_desde deveria ser recusada")
	}
}

// Antes desta mudança, toda conversa nascia em `bot`, e nenhum bot vai atendê-las: a migração as
// leva para a fila, esperando desde a primeira mensagem do contato.
func TestMigracaoLevaAsConversasDoBotParaAFila(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	dsn := startPostgres(t)
	base := Migracoes()
	if err := Aplicar(ctx, dsn, base, "up"); err != nil {
		t.Fatalf("up: %v", err)
	}
	// Volta ao esquema de antes da coluna, sem contar migrações — o que faz o teste sobreviver à
	// próxima.
	for passo := 0; existsColumn(t, ctx, dsn, "conversa", "aguardando_desde"); passo++ {
		if passo > 10 {
			t.Fatal("o `down` não chegou ao esquema sem aguardando_desde")
		}
		if err := Aplicar(ctx, dsn, base, "down"); err != nil {
			t.Fatalf("down %d: %v", passo+1, err)
		}
	}

	db, err := Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("conectar: %v", err)
	}
	defer db.Close()

	// Uma conversa como as de antes: nasceu em `bot` pelo default, com duas mensagens do contato.
	contato, _ := uuid.NewV7()
	conversa, _ := uuid.NewV7()
	if _, err := db.Pool.Exec(ctx, `insert into contato (id, telefone) values ($1, '+5511999999999')`, contato.String()); err != nil {
		t.Fatalf("contato: %v", err)
	}
	if _, err := db.Pool.Exec(ctx, `insert into conversa (id, contato_id) values ($1, $2)`, conversa.String(), contato.String()); err != nil {
		t.Fatalf("conversa: %v", err)
	}
	for wamid, instante := range map[string]time.Time{
		"wamid.antiga2": instanteDoTeste.Add(time.Minute),
		"wamid.antiga1": instanteDoTeste,
	} {
		id, _ := uuid.NewV7()
		if _, err := db.Pool.Exec(ctx, `
			insert into mensagem (id, conversa_id, wamid, direcao, tipo, ocorrida_em)
			values ($1, $2, $3, 'entrada', 'text', $4)`, id.String(), conversa.String(), wamid, instante); err != nil {
			t.Fatalf("mensagem %s: %v", wamid, err)
		}
	}

	if err := Aplicar(ctx, dsn, base, "up"); err != nil {
		t.Fatalf("reaplicar: %v", err)
	}
	estado, aguardando := estadoDaConversa(t, ctx, db)
	if estado != "aguardando_humano" {
		t.Fatalf("a conversa do bot vai para a fila: %q", estado)
	}
	if aguardando == nil || !aguardando.UTC().Equal(instanteDoTeste) {
		t.Fatalf("a espera começa na primeira mensagem do contato: %v", aguardando)
	}
}

// O status de entrega chega fora de ordem: ele só caminha para frente.
func TestStatusCaminhaSoParaFrente(t *testing.T) {
	db, ctx := bancoMigrado(t)

	if err := db.IngerirEvento(ctx, eventoDeTexto("wamid.entrada", "+5511999999999", "oi")); err != nil {
		t.Fatalf("ingerir: %v", err)
	}
	// Uma mensagem nossa, que a porta de envio vai gravar quando existir (F0.4) — aqui ela entra
	// direto, com `origem = api`, porque o que este teste olha é o caminho do status.
	nossa, _ := uuid.NewV7()
	if _, err := db.Pool.Exec(ctx, `
		insert into mensagem (id, conversa_id, wamid, direcao, origem, tipo, ocorrida_em)
		select $1, id, 'wamid.nossa', 'saida', 'api', 'text', $2 from conversa limit 1`,
		nossa.String(), instanteDoTeste); err != nil {
		t.Fatalf("gravar a mensagem nossa: %v", err)
	}

	status := func(estado string) whatsapp.Evento {
		return whatsapp.Evento{
			RecebidoEm: instanteDoTeste,
			Statuses:   []whatsapp.StatusDeEnvio{{ID: "wamid.nossa", Status: estado, Quando: instanteDoTeste}},
		}
	}
	lerStatus := func() string {
		t.Helper()
		var atual *string
		if err := db.Pool.QueryRow(ctx, `select status from mensagem where wamid = 'wamid.nossa'`).Scan(&atual); err != nil {
			t.Fatalf("ler o status: %v", err)
		}
		if atual == nil {
			return ""
		}
		return *atual
	}

	for _, caso := range []struct {
		estado string
		quero  string
	}{
		{"sent", "sent"},
		{"delivered", "delivered"},
		{"sent", "delivered"}, // fora de ordem: não volta
		{"read", "read"},
		{"delivered", "read"}, // fora de ordem: não volta
	} {
		if err := db.IngerirEvento(ctx, status(caso.estado)); err != nil {
			t.Fatalf("status %q: %v", caso.estado, err)
		}
		if veio := lerStatus(); veio != caso.quero {
			t.Fatalf("status %q deveria deixar %q, deixou %q", caso.estado, caso.quero, veio)
		}
	}
}

// As migrações do canal aplicam, revertem **uma a uma** e reaplicam: o `down` não pode deixar o
// schema pela metade nem derrubar o que veio antes.
func TestMigracaoDoCanalAplicaReverteEReaplica(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	dsn := startPostgres(t)
	base := Migracoes()

	if err := Aplicar(ctx, dsn, base, "up"); err != nil {
		t.Fatalf("up: %v", err)
	}
	for _, tabela := range []string{"contato", "conversa", "mensagem", "channel"} {
		if !existsTable(t, ctx, dsn, tabela) {
			t.Fatalf("o `up` deveria criar %s", tabela)
		}
	}
	if !existsColumn(t, ctx, dsn, "mensagem", "origem") {
		t.Fatal("o `up` deveria criar a coluna mensagem.origem")
	}

	// `down` reverte **uma** migração — e nenhuma das que vieram depois das tabelas do canal as
	// derruba. Este teste não diz qual é a última, que é o que o faz sobreviver à próxima.
	if err := Aplicar(ctx, dsn, base, "down"); err != nil {
		t.Fatalf("um passo de down: %v", err)
	}
	if !existsTable(t, ctx, dsn, "mensagem") || !existsColumn(t, ctx, dsn, "mensagem", "origem") {
		t.Fatal("reverter a última migração não pode derrubar o que veio antes")
	}

	// Segue revertendo uma a uma até as tabelas do canal sumirem — sem contar quantas são, que é
	// o que faz este teste sobreviver à próxima migração. A cada passo, o que veio **antes** do
	// canal tem de continuar de pé.
	for passo := 0; existsTable(t, ctx, dsn, "mensagem"); passo++ {
		if passo > 10 {
			t.Fatal("o `down` não chegou às tabelas do canal")
		}
		if err := Aplicar(ctx, dsn, base, "down"); err != nil {
			t.Fatalf("down %d: %v", passo+1, err)
		}
		if !existsTable(t, ctx, dsn, "app_user") {
			t.Fatal("reverter as migrações do canal não pode derrubar app_user")
		}
	}
	if existsColumn(t, ctx, dsn, "mensagem", "origem") {
		t.Fatal("o `down` deveria levar a coluna junto com a tabela")
	}

	if err := Aplicar(ctx, dsn, base, "up"); err != nil {
		t.Fatalf("reaplicar: %v", err)
	}
	if !existsTable(t, ctx, dsn, "channel") || !existsColumn(t, ctx, dsn, "mensagem", "origem") {
		t.Fatal("reaplicar deveria recriar o canal inteiro")
	}
}

// O `account_update` move o estado do canal e vira registro na trilha — os dois na mesma
// transação, porque estado sem a prova dele seria um "desconectado" que ninguém audita.
func TestAccountUpdateMoveOEstadoDoCanal(t *testing.T) {
	db, ctx := bancoMigrado(t)

	aviso := func(evento, motivo, iniciado string) whatsapp.Evento {
		return whatsapp.Evento{
			RecebidoEm: instanteDoTeste,
			AccountUpdates: []whatsapp.AccountUpdate{{
				Event: evento, Reason: motivo, InitiatedBy: iniciado,
				WABA: "980198427658004", When: instanteDoTeste,
			}},
		}
	}

	// O silêncio não é "conectado".
	if _, conhecido, err := db.EstadoDoCanal(ctx); err != nil || conhecido {
		t.Fatalf("sem aviso nenhum: conhecido=%v err=%v", conhecido, err)
	}

	if err := db.IngerirEvento(ctx, aviso("PARTNER_REMOVED", "PRIMARY_INACTIVITY", "SYSTEM")); err != nil {
		t.Fatalf("desconexão: %v", err)
	}
	estado, conhecido, err := db.EstadoDoCanal(ctx)
	if err != nil || !conhecido {
		t.Fatalf("ler o estado: conhecido=%v err=%v", conhecido, err)
	}
	// O motivo é o que separa o que volta do que acabou: sem ele, PRIMARY_INACTIVITY e
	// ACCOUNT_DISCONNECTED ficariam iguais.
	if estado.State != whatsapp.ChannelDisconnected || estado.Reason != "PRIMARY_INACTIVITY" ||
		estado.InitiatedBy != "SYSTEM" || estado.Event != "PARTNER_REMOVED" {
		t.Fatalf("estado do canal: %+v", estado)
	}

	// Evento que a doc não define como conexão **não** move o estado — mas fica registrado.
	if err := db.IngerirEvento(ctx, aviso("ACCOUNT_RESTRICTION", "", "")); err != nil {
		t.Fatalf("restrição: %v", err)
	}
	if estado, _, _ := db.EstadoDoCanal(ctx); estado.State != whatsapp.ChannelDisconnected {
		t.Fatalf("evento que não é de conexão moveu o estado: %+v", estado)
	}

	// E a volta.
	if err := db.IngerirEvento(ctx, aviso("ACCOUNT_RECONNECTED", "", "")); err != nil {
		t.Fatalf("reconexão: %v", err)
	}
	if estado, _, _ := db.EstadoDoCanal(ctx); estado.State != whatsapp.ChannelConnected {
		t.Fatalf("o canal voltou: %+v", estado)
	}

	// A trilha: um registro por aviso, com o evento no motivo e o **waba** como alvo — a
	// auditoria não guarda telefone (ADR-019).
	linhas, err := db.Pool.Query(ctx, `
		select action, target, reason from audit_log
		where action in ('channel_disconnected', 'channel_connected', 'channel_account_update')
		order by id`)
	if err != nil {
		t.Fatalf("ler a trilha: %v", err)
	}
	defer linhas.Close()

	quero := []struct{ acao, motivo string }{
		{"channel_disconnected", "PARTNER_REMOVED PRIMARY_INACTIVITY, iniciado por SYSTEM"},
		{"channel_account_update", "ACCOUNT_RESTRICTION"},
		{"channel_connected", "ACCOUNT_RECONNECTED"},
	}
	vistos := 0
	for linhas.Next() {
		var acao, alvo, motivo string
		if err := linhas.Scan(&acao, &alvo, &motivo); err != nil {
			t.Fatalf("ler a linha: %v", err)
		}
		if vistos >= len(quero) {
			t.Fatalf("registro a mais na trilha: %q", acao)
		}
		if acao != quero[vistos].acao || motivo != quero[vistos].motivo {
			t.Fatalf("registro %d: veio %q / %q", vistos, acao, motivo)
		}
		if alvo != "980198427658004" {
			t.Fatalf("o alvo é o waba, e não o telefone: %q", alvo)
		}
		vistos++
	}
	if vistos != len(quero) {
		t.Fatalf("esperava %d registros, veio %d", len(quero), vistos)
	}
}

// Edição, exclusão e reação agem sobre a mensagem que **já está** na thread: nenhuma delas cria
// linha nova, que é o estrago de lê-las como mensagem (ADR-016).
func TestAlteracoesDaMensagem(t *testing.T) {
	db, ctx := bancoMigrado(t)

	if err := db.IngerirEvento(ctx, eventoDeTexto("wamid.alvo", "+5511999999999", "sexta as 18h?")); err != nil {
		t.Fatalf("ingerir: %v", err)
	}

	alterar := func(t *testing.T, alteracao whatsapp.AlteracaoDeMensagem) {
		t.Helper()
		if err := db.IngerirEvento(ctx, whatsapp.Evento{
			RecebidoEm: instanteDoTeste,
			Alteracoes: []whatsapp.AlteracaoDeMensagem{alteracao},
		}); err != nil {
			t.Fatalf("alterar: %v", err)
		}
	}

	// A edição troca o corpo pelo corrigido — e não cria mensagem.
	alterar(t, whatsapp.AlteracaoDeMensagem{
		Alvo: "wamid.alvo", Tipo: whatsapp.MensagemEditada, TipoDoConteudo: "text",
		Texto: "sexta as 19h?", Quando: instanteDoTeste,
	})
	if veio := contar(t, ctx, db, "mensagem"); veio != 1 {
		t.Fatalf("edição não cria mensagem: veio %d", veio)
	}
	var corpo string
	var editadaEm *time.Time
	if err := db.Pool.QueryRow(ctx, `
		select corpo, edited_at from mensagem where wamid = 'wamid.alvo'`).Scan(&corpo, &editadaEm); err != nil {
		t.Fatalf("ler a mensagem: %v", err)
	}
	if corpo != "sexta as 19h?" || editadaEm == nil {
		t.Fatalf("a thread mostra o corrigido: %q / %v", corpo, editadaEm)
	}

	// A reação entra como sinal — e a remoção também: o emoji é que fica vazio.
	alterar(t, whatsapp.AlteracaoDeMensagem{
		Alvo: "wamid.alvo", Tipo: whatsapp.MensagemReagida, Emoji: "\U0001F44D", Quando: instanteDoTeste,
	})
	var emoji *string
	if err := db.Pool.QueryRow(ctx, `select emoji from reaction`).Scan(&emoji); err != nil {
		t.Fatalf("ler a reação: %v", err)
	}
	if emoji == nil || *emoji != "\U0001F44D" {
		t.Fatalf("reação: %v", emoji)
	}
	alterar(t, whatsapp.AlteracaoDeMensagem{
		Alvo: "wamid.alvo", Tipo: whatsapp.MensagemReagida, Quando: instanteDoTeste,
	})
	if err := db.Pool.QueryRow(ctx, `select emoji from reaction`).Scan(&emoji); err != nil {
		t.Fatalf("ler a reação: %v", err)
	}
	if emoji != nil {
		t.Fatalf("reação removida deixa o emoji vazio: %v", *emoji)
	}
	if veio := contar(t, ctx, db, "reaction"); veio != 1 {
		t.Fatalf("uma reação por mensagem: veio %d", veio)
	}

	// A exclusão tira o conteúdo e **deixa a linha**: o histórico mostra que houve.
	alterar(t, whatsapp.AlteracaoDeMensagem{
		Alvo: "wamid.alvo", Tipo: whatsapp.MensagemExcluida, Quando: instanteDoTeste,
	})
	var corpoApagado *string
	var apagadaEm *time.Time
	if err := db.Pool.QueryRow(ctx, `
		select corpo, deleted_at from mensagem where wamid = 'wamid.alvo'`).Scan(&corpoApagado, &apagadaEm); err != nil {
		t.Fatalf("ler a mensagem: %v", err)
	}
	if corpoApagado != nil || apagadaEm == nil {
		t.Fatalf("exclusão tira o conteúdo e marca: %v / %v", corpoApagado, apagadaEm)
	}
	if veio := contar(t, ctx, db, "mensagem"); veio != 1 {
		t.Fatalf("a linha fica: veio %d", veio)
	}

	// Alteração de mensagem que **não temos** não é erro: o provedor não pode repetir para sempre
	// uma edição de mensagem que nunca vimos.
	alterar(t, whatsapp.AlteracaoDeMensagem{
		Alvo: "wamid.inexistente", Tipo: whatsapp.MensagemEditada, TipoDoConteudo: "text",
		Texto: "x", Quando: instanteDoTeste,
	})

	// A trilha registra as três, sem conteúdo nenhum.
	linhas, err := db.Pool.Query(ctx, `
		select action, motivo from (
			select action, reason as motivo from audit_log
			where action in ('message_edited', 'message_revoked', 'message_reacted')
		) t order by action, motivo`)
	if err != nil {
		t.Fatalf("ler a trilha: %v", err)
	}
	defer linhas.Close()

	vistas := map[string]int{}
	for linhas.Next() {
		var acao, motivo string
		if err := linhas.Scan(&acao, &motivo); err != nil {
			t.Fatalf("ler a linha: %v", err)
		}
		if motivo == "sexta as 19h?" || motivo == "sexta as 18h?" {
			t.Fatalf("a trilha não guarda conteúdo: %q", motivo)
		}
		vistas[acao+"/"+motivo]++
	}
	quero := []string{"message_edited/", "message_reacted/reaction", "message_reacted/reaction_removed", "message_revoked/"}
	for _, chave := range quero {
		if vistas[chave] != 1 {
			t.Fatalf("trilha: esperava um registro %q, veio %d (vistas: %v)", chave, vistas[chave], vistas)
		}
	}
}
