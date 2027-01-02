//go:build integration

package main

import (
	"context"
	"io"
	"log/slog"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/testcontainers/testcontainers-go"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"

	"github.com/rafabene/avantpro-prospecta/apps/api/internal/config"
	"github.com/rafabene/avantpro-prospecta/apps/api/internal/httpapi"
	"github.com/rafabene/avantpro-prospecta/apps/api/internal/store"
	"github.com/rafabene/avantpro-prospecta/apps/api/internal/whatsapp"
	"github.com/rafabene/avantpro-prospecta/apps/api/internal/whatsapp/pilot"
)

type ingeridor struct{ banco *store.Postgres }

func (i ingeridor) Processar(ctx context.Context, evento whatsapp.Evento) error {
	return i.banco.IngerirEvento(ctx, evento)
}

// retrato é o que a entrega deixou no banco, numa linha por mensagem e uma para o canal. Banco
// intocado é retrato vazio.
const retrato = `
	select coalesce(string_agg(linha, E'\n' order by linha), '') from (
	  select concat_ws(' | ', m.wamid, m.direcao, m.origem, m.tipo, m.corpo, m.escolha_id, m.midia_id,
	                   m.midia_legenda, m.status, r.emoji,
	                   case when m.edited_at is not null then 'editada' end,
	                   case when m.deleted_at is not null then 'excluida' end,
	                   c.estado) as linha
	  from mensagem m
	  join conversa c on c.id = m.conversa_id
	  left join reaction r on r.mensagem_id = m.id
	  union all
	  select concat_ws(' | ', 'canal', state, event, reason) from channel
	) linhas`

// As fixtures de status, edição, exclusão e reação falam de uma mensagem que já existe: ela é semeada
// antes, com o `wamid` que a fixture cita.
var (
	mensagemOriginal = whatsapp.Evento{Mensagens: []whatsapp.MensagemRecebida{{
		ID: "wamid.ORIGINAL", De: whatsapp.Contato{Telefone: "+5511999999999"}, Tipo: "text", Texto: "antes",
	}}}
	mensagemNossa = whatsapp.Evento{Ecos: []whatsapp.Eco{{
		ID: "wamid.NOSSA_MENSAGEM", Para: whatsapp.Contato{Telefone: "+5511999999999"}, Tipo: "text", Texto: "nossa",
	}}}
)

func TestCadaFixtureChegaAoBanco(t *testing.T) {
	banco, destino := subirAPI(t)
	s := simulador{destino: destino, segredo: segredoDoTeste, exata: true, agora: time.Now}

	const eco = "wamid.NOSSO_ENVIO | saida | app | text | Oi, Ana! Sexta temos vaga. | humano"
	casos := map[string]struct {
		antes whatsapp.Evento
		quer  string
	}{
		"account_update_desconectado":     {quer: "canal | disconnected | PARTNER_REMOVED | PRIMARY_INACTIVITY"},
		"account_update_reconectado":      {quer: "canal | connected | ACCOUNT_RECONNECTED"},
		"campo_nao_tratado":               {quer: ""},
		"eco_em_messages":                 {quer: eco},
		"eco_message_echoes":              {quer: eco},
		"eco_no_campo_smb_message_echoes": {quer: eco},
		"entrega_mista":                   {quer: "wamid.MISTA | entrada | text | Oi! | aguardando_humano"},
		"mensagem_botao":                  {quer: "wamid.BOTAO | entrada | interactive | Terça, 18h | horario:terca-18h | aguardando_humano"},
		"mensagem_editada":                {mensagemOriginal, "wamid.ORIGINAL | entrada | image | 1234567890 | Legenda corrigida | editada | aguardando_humano"},
		"mensagem_excluida":               {mensagemOriginal, "wamid.ORIGINAL | entrada | text | excluida | aguardando_humano"},
		"mensagem_lista":                  {quer: "wamid.LISTA | entrada | interactive | Plano mensal | plano:mensal | aguardando_humano"},
		"mensagem_midia":                  {quer: "wamid.MIDIA | entrada | image |  | media_do_provedor | É a foto da certidão | aguardando_humano"},
		"mensagem_nao_suportada":          {quer: "wamid.NAO_SUPORTADA | entrada | unsupported |  | aguardando_humano"},
		"mensagem_reacao":                 {mensagemNossa, "wamid.NOSSA_MENSAGEM | saida | app | text | nossa | 👍 | humano"},
		"mensagem_texto":                  {quer: "wamid.TEXTO | entrada | text | Boa tarde! Ainda tem vaga na turma de terça? | aguardando_humano"},
		"mensagem_tipo_desconhecido":      {quer: "wamid.LOCAL | entrada | location |  | aguardando_humano"},
		"status_entregue":                 {mensagemNossa, "wamid.NOSSA_MENSAGEM | saida | app | text | nossa | delivered | humano"},
		"status_falhou":                   {mensagemNossa, "wamid.NOSSA_MENSAGEM | saida | app | text | nossa | failed | humano"},
	}

	arquivos, err := escolherFixtures(fixturesDoTeste, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, arquivo := range arquivos {
		t.Run(nomeDaFixture(arquivo), func(t *testing.T) {
			caso, tem := casos[nomeDaFixture(arquivo)]
			if !tem {
				t.Fatal("fixture sem expectativa: declare em `casos` o que ela deixa no banco")
			}
			esvaziar(t, banco)
			if err := banco.IngerirEvento(t.Context(), caso.antes); err != nil {
				t.Fatalf("semear: %v", err)
			}
			if err := s.entregarArquivo(t.Context(), arquivo); err != nil {
				t.Fatalf("entregar: %v", err)
			}
			if veio := ler(t, banco, retrato); veio != caso.quer {
				t.Fatalf("no banco:\n  %s\nqueria:\n  %s", veio, caso.quer)
			}
		})
	}
}

// O envio repetido é o uso comum: no modo padrão cada um é mensagem nova, e no exato a dedupe da
// ingestão engole o segundo.
func TestEnvioRepetido(t *testing.T) {
	banco, destino := subirAPI(t)
	arquivo := filepath.Join(fixturesDoTeste, "mensagem_texto.json")

	for _, c := range []struct {
		nome  string
		exata bool
		quer  string
	}{{"padrão", false, "2"}, {"exata", true, "1"}} {
		t.Run(c.nome, func(t *testing.T) {
			esvaziar(t, banco)
			s := simulador{destino: destino, segredo: segredoDoTeste, exata: c.exata, agora: time.Now}
			for range 2 {
				if err := s.entregarArquivo(t.Context(), arquivo); err != nil {
					t.Fatalf("entregar: %v", err)
				}
			}
			if veio := ler(t, banco, `select count(*)::text from mensagem`); veio != c.quer {
				t.Fatalf("queria %s mensagem(ns), veio %s", c.quer, veio)
			}
		})
	}
}

// subirAPI monta a rota de verdade sobre um Postgres descartável, e devolve o destino do simulador.
func subirAPI(t *testing.T) (*store.Postgres, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	container, err := tcpostgres.Run(ctx, "postgres:17-alpine",
		tcpostgres.WithDatabase("prospecta"),
		tcpostgres.WithUsername("prospecta"),
		tcpostgres.WithPassword("prospecta"),
		tcpostgres.BasicWaitStrategies(),
	)
	testcontainers.CleanupContainer(t, container)
	if err != nil {
		t.Fatalf("subir o container do banco: %v", err)
	}
	dsn, err := container.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		t.Fatalf("montar a string de conexão: %v", err)
	}
	if err := store.Aplicar(ctx, dsn, store.Migracoes(), "up"); err != nil {
		t.Fatalf("migrar: %v", err)
	}
	banco, err := store.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("conectar: %v", err)
	}
	t.Cleanup(banco.Close)

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	adaptador, err := pilot.New(pilot.Config{
		BaseURL: "http://localhost", Token: "token", PhoneNumberID: "123456789012345",
		WebhookSecrets: []string{segredoDoTeste}, Logger: log,
	})
	if err != nil {
		t.Fatalf("montar o adaptador: %v", err)
	}
	cfg := &config.Config{Environment: "development", SchoolTimezone: time.UTC}
	canal := &httpapi.Canal{Recebedor: adaptador, Processador: ingeridor{banco: banco}}
	servidor := httptest.NewServer(httpapi.NewRouter(cfg, log, banco, canal, nil))
	t.Cleanup(servidor.Close)

	destino, err := destinoPermitido(servidor.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	return banco, destino
}

func esvaziar(t *testing.T, banco *store.Postgres) {
	t.Helper()
	if _, err := banco.Pool.Exec(t.Context(), `truncate contato, channel cascade`); err != nil {
		t.Fatalf("esvaziar: %v", err)
	}
}

func ler(t *testing.T, banco *store.Postgres, consulta string) string {
	t.Helper()
	var valor string
	if err := banco.Pool.QueryRow(t.Context(), consulta).Scan(&valor); err != nil {
		t.Fatalf("ler o banco: %v", err)
	}
	return valor
}
