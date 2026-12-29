package store

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// ActionPlaybookAlterado é a ação da trilha da edição do playbook (ADR-024, regra 3): salvar vale na
// hora, e cada edição é um **ato** de alguém — quem mudou, quando e o antes → depois. Mora junto do
// seu uso, como a ação da política de atendimento (ADR-018).
const ActionPlaybookAlterado = "playbook_changed"

// Playbook é o roteiro da escola como dado (ADR-024): a **única** linha — não há histórico de versões
// nem rascunho — que reúne a configuração do atendimento, as perguntas de qualificação, os textos com
// categoria de template, as palavras-chave de entrada e os números de teste. A edição é o que a escola
// vê, e é o que a conversa usa no momento seguinte: salvar vale na hora, e a leitura não toma id.
//
// O horário de atendimento **não** mora aqui ainda: o destino dele é o playbook, e quem o traz é a
// #100. Até lá, quem responde "está aberto?" continua sendo a política provisória da v0.1
// (`horario_atendimento` + `politica_atendimento`).
type Playbook struct {
	ID string
	// Faixa etária da avaliação de adaptação: abaixo do mínimo é o aniversário; acima do máximo, a
	// matrícula segue sem avaliação.
	AvaliacaoIdadeMin int
	AvaliacaoIdadeMax int
	// Prazo de retorno da criança não apta, em meses.
	RetornoMeses int
	// Pin de localização e link do botão "Ver no mapa". Nulos enquanto a escola não os define.
	Latitude      *float64
	Longitude     *float64
	LinkMapa      string
	Perguntas     []Pergunta
	Mensagens     []MensagemPlaybook
	PalavrasChave []string
	NumerosTeste  []string
}

// Pergunta é uma pergunta de qualificação na sua posição do fluxo linear (ADR-024, regra 4): `Ordem`
// é a sequência, e `Nome` é a chave do roteiro (`q_nome`, `q_horario`).
//
// Cada pergunta **declara o que espera** (regra 5). `TipoResposta` é `aberta` (texto livre) ou
// `fechada`; e uma fechada diz **de onde vêm as alternativas** em `FonteAlternativas`:
//
//   - `lista_fixa` — a escola edita, e as linhas vivem em `Alternativas`;
//   - `turmas`, `modalidades`, `objecoes` — derivado do próprio sistema, que **não se copia**: quem
//     manda na vaga é a turma. Nesse caso `Alternativas` é vazio.
//
// A pergunta aberta não tem fonte (`FonteAlternativas` vazio, que vira nulo no banco).
type Pergunta struct {
	ID                string
	Ordem             int
	Nome              string
	Texto             string
	TipoResposta      string
	FonteAlternativas string
	Alternativas      []OpcaoPergunta
}

// OpcaoPergunta é a alternativa de uma pergunta fechada de **lista fixa** (ADR-024, regra 5). A linha
// tem dois identificadores, e a distinção importa:
//
//   - `ID` (uuid) é a chave da **linha** — substituído a cada gravação, e ninguém de fora o vê;
//   - `EscolhaID` é a chave do **fluxo** — o id que mandamos no menu e que volta em
//     `mensagem.escolha_id` (`0001`). **Vem do payload**, como `Rotulo`, e sobrevive à edição: é por
//     ele que o motor casa a escolha, não pelo `ID`.
//
// Assim, uma edição que não toca na alternativa **não** regera o `escolha_id` nem quebra quem está no
// meio de uma qualificação. O derivado não gera linha aqui: a alternativa derivada é consulta, não
// dado copiado.
type OpcaoPergunta struct {
	ID        string
	EscolhaID string
	Ordem     int
	Rotulo    string
}

// MensagemPlaybook é um texto do playbook com a categoria de template (ADR-008, regra 7): `service`
// sai só na janela de 24h; `utility` e `marketing` exigem template aprovado na Meta.
type MensagemPlaybook struct {
	ID        string
	Nome      string
	Texto     string
	Categoria string
}

// querier é o que uma leitura precisa: o pool ou a transação. É o que deixa a **mesma** leitura
// servir ao `LerPlaybook` (pool) e à edição, que lê o playbook atual dentro da transação para o
// antes → depois da trilha.
type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// SubstituirPlaybook **substitui** o playbook único — a configuração e o conteúdo inteiro — numa
// transação só (ADR-024): o banco nunca fica com o playbook pela metade, e a leitura seguinte já é a
// edição. O verbo é o da política (`SubstituirPoliticaDeAtendimento`), porque a operação é a mesma:
// editar é substituir no lugar, o que não veio deixa de existir, e não há rascunho nem publicar. A
// primeira gravação cria a linha; as demais a atualizam.
//
// A edição é um **ato auditado** (ADR-024, regra 3): quem mudou entra na trilha na **mesma
// transação** do ato, com o antes → depois compacto no motivo — ato sem prova não acontece (ADR-018).
//
// A validação das invariantes de negócio (palavra-chave sem ambiguidade, oferta apenas de turma com
// vaga) é da #97 e **não** entra aqui. O que entra é o que é estrutural, e o **banco** já o recusa:
// categoria fora da lista, tipo/fonte incoerentes, alternativa em pergunta que não é de lista fixa,
// ordem, nome ou escolha repetidos, faixa invertida, coordenada solta.
func (p *Postgres) SubstituirPlaybook(ctx context.Context, pb Playbook, autor AuditEvent) error {
	tx, err := p.Pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// O `for update` trava a linha única, se existir: dois editores não se atropelam, e o
	// substituir do conteúdo acontece sobre um estado estável.
	var id string
	err = tx.QueryRow(ctx, `select id from playbook for update`).Scan(&id)

	// O motivo da trilha é o antes → depois **compacto**, e não o roteiro inteiro: é o que responde
	// "o que mudou" sem virar cópia do dado. A criação não tem antes — o motivo fica vazio, e o ato
	// (a ação, o ator, o instante) já conta a história.
	motivo := ""
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		novo, err := uuid.NewV7()
		if err != nil {
			return fmt.Errorf("gerar id do playbook: %w", err)
		}
		id = novo.String()
		if _, err := tx.Exec(ctx, `
			insert into playbook (id, avaliacao_idade_min, avaliacao_idade_max, retorno_meses,
			                      latitude, longitude, link_mapa)
			values ($1, $2, $3, $4, $5, $6, $7)`,
			id, pb.AvaliacaoIdadeMin, pb.AvaliacaoIdadeMax, pb.RetornoMeses,
			pb.Latitude, pb.Longitude, pb.LinkMapa); err != nil {
			return fmt.Errorf("gravar o playbook: %w", err)
		}
	case err != nil:
		return fmt.Errorf("procurar o playbook: %w", err)
	default:
		// Já existe: lê o **antes** e troca o conteúdo inteiro, para o playbook refletir exatamente o
		// que foi enviado — editar é substituir, não acrescentar.
		antes, err := lerPlaybook(ctx, tx)
		if err != nil {
			return err
		}
		// Ato é mudança: uma edição que não muda nada não escreve nem audita, como a política de
		// atendimento (ADR-018). O resumo vazio é "nada mudou".
		if motivo = resumoDaEdicaoDoPlaybook(antes, pb); motivo == "" {
			return tx.Commit(ctx)
		}
		if _, err := tx.Exec(ctx, `
			update playbook
			set avaliacao_idade_min = $2, avaliacao_idade_max = $3, retorno_meses = $4,
			    latitude = $5, longitude = $6, link_mapa = $7, updated_at = now()
			where id = $1`,
			id, pb.AvaliacaoIdadeMin, pb.AvaliacaoIdadeMax, pb.RetornoMeses,
			pb.Latitude, pb.Longitude, pb.LinkMapa); err != nil {
			return fmt.Errorf("atualizar o playbook: %w", err)
		}
		if err := apagarConteudo(ctx, tx, id); err != nil {
			return err
		}
	}

	if err := gravarConteudo(ctx, tx, id, pb); err != nil {
		return err
	}

	if err := registrarAuditoria(ctx, tx, AuditEvent{
		AtorID:    autor.AtorID,
		Acao:      ActionPlaybookAlterado,
		Motivo:    motivo,
		RequestID: autor.RequestID,
	}); err != nil {
		return err
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

// gravarConteudo grava o conteúdo do playbook — perguntas com as suas alternativas, textos,
// palavras-chave e números de teste — na transação do chamador. É o que a edição usa depois de
// limpar o conteúdo antigo (o playbook é substituído, não acrescentado).
func gravarConteudo(ctx context.Context, tx pgx.Tx, playbookID string, pb Playbook) error {
	for _, q := range pb.Perguntas {
		qid, err := uuid.NewV7()
		if err != nil {
			return fmt.Errorf("gerar id da pergunta: %w", err)
		}
		// `fonte_alternativas` nulo é a pergunta aberta; `nulo` converte o vazio em nulo.
		if _, err := tx.Exec(ctx, `
			insert into pergunta (id, playbook_id, ordem, nome, texto, tipo_resposta, fonte_alternativas)
			values ($1, $2, $3, $4, $5, $6, $7)`,
			qid.String(), playbookID, q.Ordem, q.Nome, q.Texto, q.TipoResposta,
			nulo(q.FonteAlternativas)); err != nil {
			return fmt.Errorf("gravar a pergunta %q: %w", q.Nome, err)
		}

		// A alternativa da lista fixa. `escolha_id` é a chave do fluxo, vinda do payload: uma
		// alternativa em pergunta aberta ou derivada é recusada pelo banco (a FK composta), e é isso
		// que se quer: o derivado não se copia.
		for _, o := range q.Alternativas {
			oid, err := uuid.NewV7()
			if err != nil {
				return fmt.Errorf("gerar id da alternativa: %w", err)
			}
			if _, err := tx.Exec(ctx, `
				insert into opcao_pergunta (id, pergunta_id, escolha_id, ordem, rotulo)
				values ($1, $2, $3, $4, $5)`,
				oid.String(), qid.String(), o.EscolhaID, o.Ordem, o.Rotulo); err != nil {
				return fmt.Errorf("gravar a alternativa %q da pergunta %q: %w", o.Rotulo, q.Nome, err)
			}
		}
	}

	for _, m := range pb.Mensagens {
		mid, err := uuid.NewV7()
		if err != nil {
			return fmt.Errorf("gerar id da mensagem: %w", err)
		}
		if _, err := tx.Exec(ctx, `
			insert into mensagem_playbook (id, playbook_id, nome, texto, categoria)
			values ($1, $2, $3, $4, $5)`,
			mid.String(), playbookID, m.Nome, m.Texto, m.Categoria); err != nil {
			return fmt.Errorf("gravar a mensagem %q: %w", m.Nome, err)
		}
	}

	for _, palavra := range pb.PalavrasChave {
		pid, err := uuid.NewV7()
		if err != nil {
			return fmt.Errorf("gerar id da palavra-chave: %w", err)
		}
		if _, err := tx.Exec(ctx, `
			insert into palavra_chave (id, playbook_id, palavra)
			values ($1, $2, $3)`, pid.String(), playbookID, palavra); err != nil {
			return fmt.Errorf("gravar a palavra-chave %q: %w", palavra, err)
		}
	}

	for _, telefone := range pb.NumerosTeste {
		if _, err := tx.Exec(ctx, `
			insert into numero_teste (playbook_id, telefone)
			values ($1, $2)`, playbookID, telefone); err != nil {
			return fmt.Errorf("gravar o número de teste %q: %w", telefone, err)
		}
	}
	return nil
}

// apagarConteudo limpa o conteúdo de um playbook. Serve à edição: substituir o conteúdo antigo antes
// de gravar o novo é o que faz o playbook refletir exatamente o que foi enviado, sem sobras do que
// saiu. A alternativa sai junto com a pergunta (a FK composta é `on delete cascade`), então o laço só
// lista as tabelas do playbook.
func apagarConteudo(ctx context.Context, tx pgx.Tx, playbookID string) error {
	// Os nomes são constantes do código, não entrada de fora: o laço é só para não repetir a query.
	for _, tabela := range []string{"pergunta", "mensagem_playbook", "palavra_chave", "numero_teste"} {
		if _, err := tx.Exec(ctx, "delete from "+tabela+" where playbook_id = $1", playbookID); err != nil {
			return fmt.Errorf("limpar o conteúdo do playbook: %w", err)
		}
	}
	return nil
}

// LerPlaybook lê o playbook único da escola e o seu conteúdo, na ordem em que o fluxo usa: as
// perguntas por `ordem` (com as alternativas por `ordem`), os textos por `nome`, palavras e números
// como vieram. A leitura **não toma id**: só existe um playbook (ADR-024). Devolve ErrNotFound
// enquanto a escola não editou nada — a migração não semeia, e o conteúdo é seed separado (#99).
func (p *Postgres) LerPlaybook(ctx context.Context) (Playbook, error) {
	return lerPlaybook(ctx, p.Pool)
}

// lerPlaybook é a leitura sobre um `querier` qualquer, para o mesmo código servir ao pool e à
// transação da edição.
func lerPlaybook(ctx context.Context, q querier) (Playbook, error) {
	var pb Playbook
	err := q.QueryRow(ctx, `
		select id, avaliacao_idade_min, avaliacao_idade_max, retorno_meses,
		       latitude, longitude, link_mapa
		from playbook`).Scan(
		&pb.ID, &pb.AvaliacaoIdadeMin, &pb.AvaliacaoIdadeMax, &pb.RetornoMeses,
		&pb.Latitude, &pb.Longitude, &pb.LinkMapa)
	if errors.Is(err, pgx.ErrNoRows) {
		return Playbook{}, ErrNotFound
	}
	if err != nil {
		return Playbook{}, fmt.Errorf("ler o playbook: %w", err)
	}

	if pb.Perguntas, err = lerPerguntas(ctx, q, pb.ID); err != nil {
		return Playbook{}, err
	}
	if pb.Mensagens, err = lerMensagensDoPlaybook(ctx, q, pb.ID); err != nil {
		return Playbook{}, err
	}
	if pb.PalavrasChave, err = lerPalavrasChave(ctx, q, pb.ID); err != nil {
		return Playbook{}, err
	}
	if pb.NumerosTeste, err = lerNumerosTeste(ctx, q, pb.ID); err != nil {
		return Playbook{}, err
	}
	return pb, nil
}

func lerPerguntas(ctx context.Context, q querier, playbookID string) ([]Pergunta, error) {
	rows, err := q.Query(ctx, `
		select id, ordem, nome, texto, tipo_resposta, fonte_alternativas
		from pergunta
		where playbook_id = $1
		order by ordem`, playbookID)
	if err != nil {
		return nil, fmt.Errorf("listar as perguntas: %w", err)
	}
	defer rows.Close()

	var perguntas []Pergunta
	for rows.Next() {
		var qt Pergunta
		var fonte *string
		if err := rows.Scan(&qt.ID, &qt.Ordem, &qt.Nome, &qt.Texto, &qt.TipoResposta, &fonte); err != nil {
			return nil, fmt.Errorf("ler a pergunta: %w", err)
		}
		if fonte != nil {
			qt.FonteAlternativas = *fonte
		}
		perguntas = append(perguntas, qt)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listar as perguntas: %w", err)
	}

	// As alternativas vêm em **um** query para todas as perguntas, e não uma por pergunta: N+1 é
	// bug (padrão de dados). O anexo é por id, em memória.
	if len(perguntas) == 0 {
		return nil, nil
	}
	ops, err := q.Query(ctx, `
		select o.pergunta_id, o.id, o.escolha_id, o.ordem, o.rotulo
		from opcao_pergunta o
		join pergunta p on p.id = o.pergunta_id
		where p.playbook_id = $1
		order by o.pergunta_id, o.ordem`, playbookID)
	if err != nil {
		return nil, fmt.Errorf("listar as alternativas: %w", err)
	}
	defer ops.Close()

	porPergunta := map[string][]OpcaoPergunta{}
	for ops.Next() {
		var perguntaID string
		var o OpcaoPergunta
		if err := ops.Scan(&perguntaID, &o.ID, &o.EscolhaID, &o.Ordem, &o.Rotulo); err != nil {
			return nil, fmt.Errorf("ler a alternativa: %w", err)
		}
		porPergunta[perguntaID] = append(porPergunta[perguntaID], o)
	}
	if err := ops.Err(); err != nil {
		return nil, fmt.Errorf("listar as alternativas: %w", err)
	}
	for i := range perguntas {
		perguntas[i].Alternativas = porPergunta[perguntas[i].ID]
	}
	return perguntas, nil
}

func lerMensagensDoPlaybook(ctx context.Context, q querier, playbookID string) ([]MensagemPlaybook, error) {
	rows, err := q.Query(ctx, `
		select id, nome, texto, categoria
		from mensagem_playbook
		where playbook_id = $1
		order by nome`, playbookID)
	if err != nil {
		return nil, fmt.Errorf("listar as mensagens do playbook: %w", err)
	}
	defer rows.Close()

	var mensagens []MensagemPlaybook
	for rows.Next() {
		var m MensagemPlaybook
		if err := rows.Scan(&m.ID, &m.Nome, &m.Texto, &m.Categoria); err != nil {
			return nil, fmt.Errorf("ler a mensagem do playbook: %w", err)
		}
		mensagens = append(mensagens, m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listar as mensagens do playbook: %w", err)
	}
	return mensagens, nil
}

func lerPalavrasChave(ctx context.Context, q querier, playbookID string) ([]string, error) {
	rows, err := q.Query(ctx, `
		select palavra
		from palavra_chave
		where playbook_id = $1
		order by palavra`, playbookID)
	if err != nil {
		return nil, fmt.Errorf("listar as palavras-chave: %w", err)
	}
	defer rows.Close()

	var palavras []string
	for rows.Next() {
		var palavra string
		if err := rows.Scan(&palavra); err != nil {
			return nil, fmt.Errorf("ler a palavra-chave: %w", err)
		}
		palavras = append(palavras, palavra)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listar as palavras-chave: %w", err)
	}
	return palavras, nil
}

func lerNumerosTeste(ctx context.Context, q querier, playbookID string) ([]string, error) {
	rows, err := q.Query(ctx, `
		select telefone
		from numero_teste
		where playbook_id = $1
		order by telefone`, playbookID)
	if err != nil {
		return nil, fmt.Errorf("listar os números de teste: %w", err)
	}
	defer rows.Close()

	var numeros []string
	for rows.Next() {
		var telefone string
		if err := rows.Scan(&telefone); err != nil {
			return nil, fmt.Errorf("ler o número de teste: %w", err)
		}
		numeros = append(numeros, telefone)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listar os números de teste: %w", err)
	}
	return numeros, nil
}

// resumoDaEdicaoDoPlaybook é o antes → depois compacto da trilha (ADR-024, regra 3): o tamanho de
// cada parte do roteiro e a configuração que mudou, sem o conteúdo — a trilha prova o ato, e o texto
// a escola vê na tela. A forma "N → M" e "parte alterada" é a mesma da política de atendimento.
func resumoDaEdicaoDoPlaybook(antes, depois Playbook) string {
	var partes []string
	if !mesmasPerguntas(antes.Perguntas, depois.Perguntas) {
		partes = append(partes, resumoDoConjunto("perguntas", "alteradas", len(antes.Perguntas), len(depois.Perguntas)))
	}
	if !mesmasMensagens(antes.Mensagens, depois.Mensagens) {
		partes = append(partes, resumoDoConjunto("textos", "alterados", len(antes.Mensagens), len(depois.Mensagens)))
	}
	if !mesmosTextos(antes.PalavrasChave, depois.PalavrasChave) {
		partes = append(partes, resumoDoConjunto("palavras-chave", "alteradas", len(antes.PalavrasChave), len(depois.PalavrasChave)))
	}
	if !mesmosTextos(antes.NumerosTeste, depois.NumerosTeste) {
		partes = append(partes, resumoDoConjunto("números de teste", "alterados", len(antes.NumerosTeste), len(depois.NumerosTeste)))
	}
	if antes.AvaliacaoIdadeMin != depois.AvaliacaoIdadeMin || antes.AvaliacaoIdadeMax != depois.AvaliacaoIdadeMax {
		partes = append(partes, fmt.Sprintf("faixa de avaliação %d..%d → %d..%d",
			antes.AvaliacaoIdadeMin, antes.AvaliacaoIdadeMax, depois.AvaliacaoIdadeMin, depois.AvaliacaoIdadeMax))
	}
	if antes.RetornoMeses != depois.RetornoMeses {
		partes = append(partes, fmt.Sprintf("retorno %d → %d meses", antes.RetornoMeses, depois.RetornoMeses))
	}
	if !mesmoNumero(antes.Latitude, depois.Latitude) || !mesmoNumero(antes.Longitude, depois.Longitude) ||
		antes.LinkMapa != depois.LinkMapa {
		partes = append(partes, "mapa alterado")
	}
	return strings.Join(partes, "; ")
}

// resumoDoConjunto é uma parte do roteiro na trilha: o tamanho quando muda, e "alterada(o)" quando o
// número é o mesmo mas o conteúdo não. O particípio entra de fora porque o português o flexiona — a
// tabela de gênero não é problema deste resumo.
func resumoDoConjunto(nome, participio string, antes, depois int) string {
	if antes != depois {
		return fmt.Sprintf("%s %d → %d", nome, antes, depois)
	}
	return nome + " " + participio
}

// mesmoNumero compara coordenadas nulas: ausência só é igual a ausência.
func mesmoNumero(a, b *float64) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// As comparações abaixo decidem se uma parte mudou — ignoram o **id da linha** (`OpcaoPergunta.ID`,
// `Pergunta.ID`), que a edição regera a cada gravação, e comparam sem depender da ordem em que o
// chamador mandou os itens: a mesma lista em ordem diferente é a mesma lista. O `escolha_id` **não**
// é ignorado: ele é dado do payload, e mudá-lo é mudar a alternativa.

func mesmasPerguntas(a, b []Pergunta) bool {
	if len(a) != len(b) {
		return false
	}
	a, b = ordenarPerguntas(a), ordenarPerguntas(b)
	for i := range a {
		if a[i].Ordem != b[i].Ordem || a[i].Nome != b[i].Nome || a[i].Texto != b[i].Texto ||
			a[i].TipoResposta != b[i].TipoResposta || a[i].FonteAlternativas != b[i].FonteAlternativas ||
			!mesmasAlternativas(a[i].Alternativas, b[i].Alternativas) {
			return false
		}
	}
	return true
}

func ordenarPerguntas(p []Pergunta) []Pergunta {
	cp := append([]Pergunta(nil), p...)
	sort.Slice(cp, func(i, j int) bool { return cp[i].Ordem < cp[j].Ordem })
	return cp
}

func mesmasAlternativas(a, b []OpcaoPergunta) bool {
	if len(a) != len(b) {
		return false
	}
	a, b = append([]OpcaoPergunta(nil), a...), append([]OpcaoPergunta(nil), b...)
	porOrdem := func(o []OpcaoPergunta) {
		sort.Slice(o, func(i, j int) bool { return o[i].Ordem < o[j].Ordem })
	}
	porOrdem(a)
	porOrdem(b)
	for i := range a {
		if a[i].Ordem != b[i].Ordem || a[i].EscolhaID != b[i].EscolhaID || a[i].Rotulo != b[i].Rotulo {
			return false
		}
	}
	return true
}

func mesmasMensagens(a, b []MensagemPlaybook) bool {
	if len(a) != len(b) {
		return false
	}
	a, b = append([]MensagemPlaybook(nil), a...), append([]MensagemPlaybook(nil), b...)
	porNome := func(m []MensagemPlaybook) {
		sort.Slice(m, func(i, j int) bool { return m[i].Nome < m[j].Nome })
	}
	porNome(a)
	porNome(b)
	for i := range a {
		if a[i].Nome != b[i].Nome || a[i].Texto != b[i].Texto || a[i].Categoria != b[i].Categoria {
			return false
		}
	}
	return true
}

// mesmosTextos compara duas listas de texto como **conjunto**: a ordem não importa, e a repetição
// não existe (o banco a recusa por `unique`).
func mesmosTextos(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	sa, sb := append([]string(nil), a...), append([]string(nil), b...)
	sort.Strings(sa)
	sort.Strings(sb)
	for i := range sa {
		if sa[i] != sb[i] {
			return false
		}
	}
	return true
}
