// Comando de desenvolvimento: popula o banco local com conversas de exemplo, para olhar as telas
// da inbox e da conversa com dado dentro.
//
// Não é rota, e não vira rota: é dado de tela. E **não** é SQL copiado do esquema — o dado entra
// pelo caminho de escrita do produto (a ingestão e o envio, com canal falso), então o que ele grava
// é o que o produto gravaria, e uma migração que quebre o caminho quebra aqui também, na
// compilação, em vez de envelhecer em silêncio.
//
// O seed é **idempotente**: ele limpa os próprios telefones antes de semear de novo, e não encosta
// em nada mais. Só o ambiente de desenvolvimento pode rodá-lo.
package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/joho/godotenv"

	"github.com/rafabene/avantpro-prospecta/apps/api/internal/config"
	"github.com/rafabene/avantpro-prospecta/apps/api/internal/store"
	"github.com/rafabene/avantpro-prospecta/apps/api/internal/whatsapp"
)

// Os telefones são fictícios e **fixos**: é por eles que o seed limpa, antes de semear de novo, o
// que ele mesmo criou. Número de pessoa real não entra aqui (padrão de dados de teste).
const (
	telefoneDaMarina = "+5511900000001"
	telefoneDoPaulo  = "+5511900000002"
	telefoneDaRenata = "+5511900000003"
	telefoneDoTiago  = "+5511900000004"
	telefoneDaSofia  = "+5511900000005"
	telefoneDoBruno  = "+5511900000006"
)

var telefonesDoSeed = []string{
	telefoneDaMarina, telefoneDoPaulo, telefoneDaRenata,
	telefoneDoTiago, telefoneDaSofia, telefoneDoBruno,
}

// posseLonga é a posse que o seed deixa nas conversas em atendimento. A varredura da API devolve à
// fila o que vence, e conversa de exemplo não pode sumir enquanto se olha a tela — o TTL de
// produção é de minutos (ADR-005).
const posseLonga = 24 * time.Hour

func main() {
	_ = godotenv.Load("../../.env")
	_ = godotenv.Load(".env")

	if err := executar(); err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		os.Exit(1)
	}
}

func executar() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	// O seed diz para que ambiente ele serve **antes** de encostar no banco: dado de exemplo em
	// ambiente que não é o local é acidente, e não conveniência.
	if cfg.Environment != "development" {
		return fmt.Errorf("o seed é do ambiente de desenvolvimento, e este é %q", cfg.Environment)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	db, err := store.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("não foi possível montar a conexão com o banco: %w", err)
	}
	defer db.Close()
	if err := db.Ping(ctx); err != nil {
		return fmt.Errorf("não foi possível falar com o banco — ele está de pé? rode `make db-up`: %w", err)
	}

	atendente, err := atendenteAtivo(ctx, db)
	if err != nil {
		return err
	}
	if err := limpar(ctx, db); err != nil {
		return err
	}
	if err := semear(ctx, db, atendente); err != nil {
		return err
	}

	// A janela das conversas do seed que ficam fora dela fecha no provedor falso: são elas que
	// abrem o compositor no modo template, e é o único jeito de ver essa tela com o canal ligado.
	// A escolha é de conversas que o seed **já cria** — nada de contato à parte —, e sem o
	// provedor de pé o seed segue: o que faltaria na tela seria só o catálogo.
	foraDaJanela := []string{telefoneDaMarina, telefoneDoPaulo}
	janelas := fechaJanelasNoProvedorFalso(ctx, cfg, foraDaJanela)

	conversas, err := resumo(ctx, db)
	if err != nil {
		return err
	}
	fmt.Printf("seed pronto: %d conversas com %s\n", len(conversas), atendente.Email)
	for _, c := range conversas {
		marca := ""
		if slices.Contains(foraDaJanela, c.telefone) {
			marca = "   ← janela fechada: abre no modo template"
		}
		fmt.Printf("  %-25s %s (%s)%s\n", c.estado, c.nome, c.telefone, marca)
	}
	fmt.Printf("janela: %s\n", janelas)
	for _, c := range conversas {
		if slices.Contains(foraDaJanela, c.telefone) {
			fmt.Printf("  compositor no modo template: http://localhost:5173/conversas/%s (%s)\n", c.id, c.nome)
		}
	}
	fmt.Println("abra a inbox em http://localhost:5173")
	return nil
}

// atendenteAtivo é quem fica com a posse das conversas semeadas: a posse tem chave estrangeira, e a
// trilha aponta para alguém de verdade. Qualquer admin ou atendente ativo serve.
func atendenteAtivo(ctx context.Context, db *store.Postgres) (store.User, error) {
	var u store.User
	err := db.Pool.QueryRow(ctx, `
		select id, email, role from app_user
		where active and role in ('admin', 'atendente')
		order by role, email
		limit 1`).Scan(&u.ID, &u.Email, &u.Role)
	if errors.Is(err, pgx.ErrNoRows) {
		return store.User{}, errors.New("não há admin nem atendente ativo — crie um com `make user-create EMAIL=ana@escola.test`")
	}
	if err != nil {
		return store.User{}, fmt.Errorf("procurar o atendente: %w", err)
	}
	return u, nil
}

// limpar apaga os contatos do seed. As conversas, as mensagens e os eventos vão junto pelo
// `on delete cascade`; nada mais é tocado.
func limpar(ctx context.Context, db *store.Postgres) error {
	if _, err := db.Pool.Exec(ctx, `delete from contato where telefone = any($1)`, telefonesDoSeed); err != nil {
		return fmt.Errorf("limpar o seed anterior: %w", err)
	}
	return nil
}

// conversaDaSeed é o que o resumo imprime: quem é, e em que estado a conversa ficou. O id serve
// para o resumo apontar a conversa com a janela fechada direto pela tela.
type conversaDaSeed struct{ id, nome, telefone, estado string }

// semear cria as conversas pelo caminho de escrita do produto. A ordem importa: a mensagem do
// contato abre a conversa, e só depois dela o atendente assume, responde e encerra.
func semear(ctx context.Context, db *store.Postgres, atendente store.User) error {
	agora := time.Now().UTC()

	// 1. Duas na **fila**, com esperas bem diferentes: é a ordem que a inbox mostra, e é por ela que
	//    quem espera calado não perde o lugar para quem insiste.
	if err := receber(ctx, db, "Marina Alves", telefoneDaMarina, "wamid.seed.marina.1",
		"Oi! Vi o anúncio da turma de terça. Ainda tem vaga?", agora.Add(-3*time.Hour)); err != nil {
		return err
	}
	if err := receber(ctx, db, "Paulo Ribeiro", telefoneDoPaulo, "wamid.seed.paulo.1",
		"Boa tarde! Vocês atendem crianças de 4 anos?", agora.Add(-25*time.Minute)); err != nil {
		return err
	}

	// 2. Uma na fila com o que o canal não soube entregar: a mensagem entra sem conteúdo, e a tela
	//    diz isso em vez de sumir com ela (ADR-016).
	if err := receber(ctx, db, "Bruno Castro", telefoneDoBruno, "wamid.seed.bruno.1",
		"Consigo falar com alguém?", agora.Add(-10*time.Minute)); err != nil {
		return err
	}
	if err := db.IngerirEvento(ctx, whatsapp.Evento{
		RecebidoEm: agora.Add(-9 * time.Minute),
		Mensagens: []whatsapp.MensagemRecebida{{
			ID: "wamid.seed.bruno.2", De: whatsapp.Contato{Telefone: telefoneDoBruno, Nome: "Bruno Castro"},
			RecebidaEm: agora.Add(-9 * time.Minute), Tipo: whatsapp.TipoNaoSuportado,
		}},
	}); err != nil {
		return fmt.Errorf("gravar a mensagem não suportada: %w", err)
	}

	// 3. A conversa respondida pelo **app**, sem dono conhecido: é a que a inbox mostra como humana
	//    sem ninguém na posse, e que sem a frase certa pareceria perdida (ADR-016). A pergunta vem
	//    primeiro porque é ela que traz o nome do perfil — o eco não carrega contato.
	if err := receber(ctx, db, "Tiago Melo", telefoneDoTiago, "wamid.seed.tiago.1",
		"Oi! Vocês têm turma de natação para adulto?", agora.Add(-50*time.Minute)); err != nil {
		return err
	}
	if err := eco(ctx, db, telefoneDoTiago, "wamid.seed.tiago.2", "Oi, Tiago! Temos sim, qual o melhor horário?",
		agora.Add(-45*time.Minute)); err != nil {
		return err
	}

	if err := conversaLonga(ctx, db, atendente, agora); err != nil {
		return err
	}
	return conversaEncerrada(ctx, db, atendente, agora)
}

// resumo lê do banco o estado em que cada conversa ficou — inclusive as encerradas, que a listagem
// da inbox não devolve —, em vez de confiar no que o seed acha que escreveu.
func resumo(ctx context.Context, db *store.Postgres) ([]conversaDaSeed, error) {
	rows, err := db.Pool.Query(ctx, `
		select c.id, k.nome, k.telefone, c.estado, c.dono_id is not null
		from contato k
		join conversa c on c.contato_id = k.id
		where k.telefone = any($1)
		order by c.created_at`, telefonesDoSeed)
	if err != nil {
		return nil, fmt.Errorf("ler o resumo: %w", err)
	}
	defer rows.Close()

	var linhas []conversaDaSeed
	for rows.Next() {
		var c conversaDaSeed
		var temDono bool
		if err := rows.Scan(&c.id, &c.nome, &c.telefone, &c.estado, &temDono); err != nil {
			return nil, fmt.Errorf("ler o resumo: %w", err)
		}
		c.estado = estadoEmPalavras(c.estado, temDono)
		linhas = append(linhas, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("ler o resumo: %w", err)
	}
	return linhas, nil
}

// estadoEmPalavras é a mesma tradução que a tela faz: o valor cru (`aguardando_humano`) não vai ao
// olho de ninguém.
func estadoEmPalavras(estado string, temDono bool) string {
	switch {
	case estado == "encerrada":
		return "encerrada"
	case estado == "bot":
		return "com o bot"
	case estado == "aguardando_humano":
		return "na fila"
	case temDono:
		return "em atendimento, com dono"
	default:
		return "em atendimento, sem dono"
	}
}

// conversaLonga é a thread completa: as duas direções, escolha de botão, mídia, edição, reação, o
// template nosso e a entrega dele. É onde a tela da conversa tem o que mostrar.
func conversaLonga(ctx context.Context, db *store.Postgres, atendente store.User, agora time.Time) error {
	if err := receber(ctx, db, "Renata Souza", telefoneDaRenata, "wamid.seed.renata.1",
		"Bom dia! Queria saber os horários das turmas de natação.", agora.Add(-2*time.Hour)); err != nil {
		return err
	}
	// A escolha é o clique no botão: o rótulo é o que se lê, e o `id` é a chave do fluxo.
	if err := db.IngerirEvento(ctx, whatsapp.Evento{
		RecebidoEm: agora.Add(-110 * time.Minute),
		Mensagens: []whatsapp.MensagemRecebida{{
			ID: "wamid.seed.renata.2", De: whatsapp.Contato{Telefone: telefoneDaRenata, Nome: "Renata Souza"},
			RecebidaEm: agora.Add(-110 * time.Minute), Tipo: "interactive",
			Escolha: &whatsapp.Escolha{ID: "manha", Rotulo: "Prefiro de manhã"},
		}},
	}); err != nil {
		return fmt.Errorf("gravar a escolha: %w", err)
	}

	conversa, err := conversaDoTelefone(ctx, db, telefoneDaRenata)
	if err != nil {
		return err
	}
	if err := assumir(ctx, db, conversa, atendente); err != nil {
		return err
	}
	// A resposta nossa, com o aceite do canal falso: é o aceite que casa a entrega de status.
	if err := enviar(ctx, db, conversa, atendente, "wamid.seed.nosso.1", "seed-nosso-1",
		"Bom dia, Renata! Temos terça e quinta às 9h, e quarta às 15h.", agora.Add(-100*time.Minute)); err != nil {
		return err
	}
	if err := entregas(ctx, db, "wamid.seed.nosso.1", "seed-nosso-1", agora.Add(-99*time.Minute)); err != nil {
		return err
	}
	// A mídia do contato: o conteúdo não vem pela API, e a tela mostra o marcador do anexo (ADR-017).
	if err := db.IngerirEvento(ctx, whatsapp.Evento{
		RecebidoEm: agora.Add(-90 * time.Minute),
		Mensagens: []whatsapp.MensagemRecebida{{
			ID: "wamid.seed.renata.3", De: whatsapp.Contato{Telefone: telefoneDaRenata, Nome: "Renata Souza"},
			RecebidaEm: agora.Add(-90 * time.Minute), Tipo: "image",
			Midia: &whatsapp.MidiaRecebida{
				ID: "midia-seed-1", Tipo: whatsapp.MidiaImagem, MimeType: "image/jpeg",
				Nome: "quadra.jpg", Legenda: "A quadra que vocês usam é essa?", Sha256: "seed",
			},
		}},
	}); err != nil {
		return fmt.Errorf("gravar a mídia: %w", err)
	}
	// Edição e reação: não são mensagem nova, são estado da que já está lá (ADR-016).
	if err := db.IngerirEvento(ctx, whatsapp.Evento{
		RecebidoEm: agora.Add(-80 * time.Minute),
		Alteracoes: []whatsapp.AlteracaoDeMensagem{{
			Alvo: "wamid.seed.renata.1", Tipo: whatsapp.MensagemEditada, TipoDoConteudo: "text",
			Texto: "Bom dia! Queria saber os horários das turmas de natação de manhã.", Quando: agora.Add(-80 * time.Minute),
		}},
	}); err != nil {
		return fmt.Errorf("editar a mensagem: %w", err)
	}
	if err := db.IngerirEvento(ctx, whatsapp.Evento{
		RecebidoEm: agora.Add(-70 * time.Minute),
		Alteracoes: []whatsapp.AlteracaoDeMensagem{{
			Alvo: "wamid.seed.nosso.1", Tipo: whatsapp.MensagemReagida, Emoji: "👍", Quando: agora.Add(-70 * time.Minute),
		}},
	}); err != nil {
		return fmt.Errorf("reagir à mensagem: %w", err)
	}
	// O template nosso, fora da janela ou dentro dela: o texto é o aprovado, com as variáveis
	// preenchidas, e a categoria é o que mede custo (ADR-001).
	if _, _, err := db.EnviarPelaInbox(ctx, store.EnvioDaInbox{
		ConversaID: conversa, AutorID: atendente.ID,
		Texto:    "Olá Renata! Passando para confirmar a aula de terça às 9h na unidade Centro.",
		Template: &store.TemplateDoEnvio{Nome: "lembrete_aula", Categoria: "UTILITY"},
		Chave:    "seed-renata-template",
	}, canalFalso("seed-nosso-2", agora.Add(-30*time.Minute))); err != nil {
		return fmt.Errorf("enviar o template: %w", err)
	}
	return nil
}

// conversaEncerrada é a que saiu da fila: nada é apagado, e a próxima mensagem do contato abriria
// outra (ADR-005).
func conversaEncerrada(ctx context.Context, db *store.Postgres, atendente store.User, agora time.Time) error {
	if err := receber(ctx, db, "Sofia Lima", telefoneDaSofia, "wamid.seed.sofia.1",
		"Consegui resolver, obrigada!", agora.Add(-5*time.Hour)); err != nil {
		return err
	}
	conversa, err := conversaDoTelefone(ctx, db, telefoneDaSofia)
	if err != nil {
		return err
	}
	if err := assumir(ctx, db, conversa, atendente); err != nil {
		return err
	}
	if err := enviar(ctx, db, conversa, atendente, "wamid.seed.nosso.3", "seed-nosso-3",
		"Que ótimo, Sofia! Qualquer coisa é só chamar.", agora.Add(-305*time.Minute)); err != nil {
		return err
	}
	if _, err := db.EncerrarConversa(ctx, conversa, store.AuditEvent{AtorID: atendente.ID}); err != nil {
		return fmt.Errorf("encerrar a conversa: %w", err)
	}
	return nil
}

func receber(ctx context.Context, db *store.Postgres, nome, telefone, wamid, texto string, quando time.Time) error {
	if err := db.IngerirEvento(ctx, whatsapp.Evento{
		RecebidoEm: quando,
		Mensagens: []whatsapp.MensagemRecebida{{
			ID: wamid, De: whatsapp.Contato{Telefone: telefone, Nome: nome},
			RecebidaEm: quando, Tipo: "text", Texto: texto,
		}},
	}); err != nil {
		return fmt.Errorf("gravar a mensagem de %s: %w", nome, err)
	}
	return nil
}

// eco é a resposta que saiu pelo app do atendente: ela põe a conversa sob posse humana, sem dono
// conhecido na inbox.
func eco(ctx context.Context, db *store.Postgres, telefone, wamid, texto string, quando time.Time) error {
	if err := db.IngerirEvento(ctx, whatsapp.Evento{
		RecebidoEm: quando,
		Ecos: []whatsapp.Eco{{
			ID: wamid, Para: whatsapp.Contato{Telefone: telefone}, EnviadaEm: quando, Tipo: "text", Texto: texto,
		}},
	}); err != nil {
		return fmt.Errorf("gravar o eco para %s: %w", telefone, err)
	}
	return nil
}

func assumir(ctx context.Context, db *store.Postgres, conversa string, atendente store.User) error {
	if _, err := db.AssumirConversa(ctx, conversa, posseLonga, store.AuditEvent{AtorID: atendente.ID}); err != nil {
		return fmt.Errorf("assumir a conversa: %w", err)
	}
	return nil
}

func enviar(ctx context.Context, db *store.Postgres, conversa string, atendente store.User, wamid, internalID, texto string, quando time.Time) error {
	if _, _, err := db.EnviarPelaInbox(ctx, store.EnvioDaInbox{
		ConversaID: conversa, AutorID: atendente.ID, Texto: texto, Chave: "seed-" + wamid,
	}, canalFalso(internalID, quando)); err != nil {
		return fmt.Errorf("enviar pela inbox: %w", err)
	}
	return nil
}

// entregas caminha o status da mensagem nossa: o canal aceitou, entregou e o contato leu. É a
// entrega que casa pelo id do aceite antes de o `wamid` ser conhecido.
func entregas(ctx context.Context, db *store.Postgres, wamid, internalID string, quando time.Time) error {
	if err := db.IngerirEvento(ctx, whatsapp.Evento{
		RecebidoEm: quando,
		Statuses: []whatsapp.StatusDeEnvio{
			{ID: wamid, InternalID: internalID, Status: whatsapp.StatusEntregue, Quando: quando},
			{ID: wamid, Status: whatsapp.StatusLido, Quando: quando.Add(time.Minute)},
		},
	}); err != nil {
		return fmt.Errorf("gravar a entrega: %w", err)
	}
	return nil
}

// canalFalso é o despacho do seed: não há provedor aqui, e o envio só precisa de um aceite para
// gravar a linha.
func canalFalso(internalID string, quando time.Time) store.Despacho {
	return func(context.Context, store.Conversa) (whatsapp.Comprovante, error) {
		return whatsapp.Comprovante{InternalID: internalID, AceitoEm: quando}, nil
	}
}

// fechaJanelasNoProvedorFalso fecha, no provedor falso, a janela de mensagem livre das conversas de
// exemplo — é ele que responde pela janela quando o canal está ligado, e é o único jeito de o
// compositor abrir no modo template. O caminho `/controle/*` é do provedor falso, e o de verdade
// não o tem: por isso só se tenta quando o endereço é local. Se ele não estiver de pé, o seed
// **segue** — o que faltaria na tela é só a janela fechada —, e a frase que volta vai ao resumo.
func fechaJanelasNoProvedorFalso(ctx context.Context, cfg *config.Config, telefones []string) string {
	endereco, err := url.Parse(cfg.ChannelBaseURL)
	if err != nil || !hostLocal(endereco.Hostname()) {
		return "não fechada: o endereço do provedor (WA_BASE_URL) não é local"
	}

	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	for _, telefone := range telefones {
		if err := fecharJanela(ctx, cfg.ChannelBaseURL, telefone); err != nil {
			return err.Error()
		}
	}
	return fmt.Sprintf("fechada no provedor falso (make dev) para %d conversas", len(telefones))
}

// fecharJanela manda o controle de janela do provedor falso para um destino. A recusa volta como a
// frase pronta do resumo — é aviso, e não erro: o seed segue, e a tela é que perde a janela.
func fecharJanela(ctx context.Context, base, telefone string) error {
	pedido, err := http.NewRequestWithContext(ctx, http.MethodPost,
		strings.TrimRight(base, "/")+"/controle/janela",
		strings.NewReader(fmt.Sprintf(`{"destino":%q,"aberta":false}`, telefone)))
	if err != nil {
		return errors.New("não fechada: o endereço do provedor é inválido")
	}
	pedido.Header.Set("Content-Type", "application/json")

	resposta, err := http.DefaultClient.Do(pedido)
	if err != nil {
		return errors.New("não fechada: o provedor falso não respondeu — rode o `make dev` para ver o modo template")
	}
	defer resposta.Body.Close()
	if resposta.StatusCode != http.StatusOK {
		return fmt.Errorf("não fechada: o provedor falso recusou o controle (HTTP %d)", resposta.StatusCode)
	}
	return nil
}

// hostLocal diz se o provedor está na própria máquina: é o único lugar onde o `/controle/*` existe.
func hostLocal(host string) bool {
	switch host {
	case "localhost", "127.0.0.1", "::1":
		return true
	}
	return false
}

func conversaDoTelefone(ctx context.Context, db *store.Postgres, telefone string) (string, error) {
	conversas, _, err := db.ListarConversas(ctx, store.ConversaFiltro{Limit: 100})
	if err != nil {
		return "", fmt.Errorf("listar as conversas: %w", err)
	}
	for _, c := range conversas {
		if c.Contato.Telefone != nil && *c.Contato.Telefone == telefone {
			return c.ID, nil
		}
	}
	return "", fmt.Errorf("a conversa de %s não apareceu depois de a mensagem entrar", telefone)
}
