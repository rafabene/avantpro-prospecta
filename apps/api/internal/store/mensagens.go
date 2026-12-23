package store

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// Mensagem é uma linha da thread, com o que a altera: a edição e a exclusão são colunas dela, e a
// reação vem junto. O que é do provedor (o `wamid`, o id e o hash da mídia) fica no banco.
type Mensagem struct {
	ID      string
	Direcao string
	Origem  *string
	// AutorID e AutorEmail são de quem da equipe enviou pela inbox; nulos no resto.
	AutorID    *string
	AutorEmail *string
	Tipo       string
	Corpo      *string
	MidiaTipo  *string
	MidiaNome  *string
	// MidiaLegenda é a legenda do anexo.
	MidiaLegenda *string
	Status       *string
	// RespondeA é o id nosso da mensagem citada, quando ela está na base.
	RespondeA  *string
	OcorridaEm time.Time
	EditadaEm  *time.Time
	ApagadaEm  *time.Time
	// ReacaoEmoji é nulo sem reação e quando o contato a tirou.
	ReacaoEmoji *string
	ReacaoEm    *time.Time
	// TemplateNome e TemplateCategoria são do envio de template; nulos no resto.
	TemplateNome      *string
	TemplateCategoria *string
}

// PosicaoNaThread é a chave da ordem: o instante da mensagem e o id, que desempata as do mesmo
// instante. É o que o cursor carrega, e por isso a página não se desloca com mensagem nova.
type PosicaoNaThread struct {
	OcorridaEm time.Time
	ID         string
}

// consultaDaMensagem é a linha da thread com o que a completa: o autor, a citada pelo id nosso e
// a reação, que só aparece enquanto o contato não a tira.
const consultaDaMensagem = `
	select m.id, m.direcao, m.origem, m.autor_id, u.email, m.tipo, m.corpo, m.midia_tipo,
	       m.midia_nome, m.midia_legenda, m.status, citada.id, m.ocorrida_em, m.edited_at,
	       m.deleted_at, r.emoji, case when r.emoji is not null then r.reacted_at end,
	       m.template_nome, m.template_categoria
	from mensagem m
	left join app_user u on u.id = m.autor_id
	left join mensagem citada on citada.wamid = m.responde_wamid
	left join reaction r on r.mensagem_id = m.id`

func lerMensagem(row pgx.Row) (Mensagem, error) {
	var m Mensagem
	err := row.Scan(&m.ID, &m.Direcao, &m.Origem, &m.AutorID, &m.AutorEmail, &m.Tipo, &m.Corpo,
		&m.MidiaTipo, &m.MidiaNome, &m.MidiaLegenda, &m.Status, &m.RespondeA, &m.OcorridaEm,
		&m.EditadaEm, &m.ApagadaEm, &m.ReacaoEmoji, &m.ReacaoEm, &m.TemplateNome, &m.TemplateCategoria)
	return m, err
}

// MensagemFiltro pede uma página da thread: as `Limit` mensagens anteriores a `Antes`, ou as mais
// recentes quando ele é nulo.
type MensagemFiltro struct {
	Antes *PosicaoNaThread
	Limit int
}

// ListarMensagens devolve a página em ordem de ocorrência e a posição da página anterior, nula no
// começo da conversa. Conversa que não existe é ErrNotFound.
func (p *Postgres) ListarMensagens(ctx context.Context, conversaID string, f MensagemFiltro) ([]Mensagem, *PosicaoNaThread, error) {
	var existe bool
	if err := p.Pool.QueryRow(ctx, `select exists (select 1 from conversa where id = $1)`, conversaID).Scan(&existe); err != nil {
		return nil, nil, fmt.Errorf("achar a conversa: %w", err)
	}
	if !existe {
		return nil, nil, ErrNotFound
	}

	var antesEm *time.Time
	var antesID *string
	if f.Antes != nil {
		antesEm, antesID = &f.Antes.OcorridaEm, &f.Antes.ID
	}
	// Uma a mais que a página diz se há anterior, sem contar a thread inteira.
	rows, err := p.Pool.Query(ctx, consultaDaMensagem+`
		where m.conversa_id = $1
		  and ($2::timestamptz is null or (m.ocorrida_em, m.id) < ($2, $3::uuid))
		order by m.ocorrida_em desc, m.id desc
		limit $4`, conversaID, antesEm, antesID, f.Limit+1)
	if err != nil {
		return nil, nil, fmt.Errorf("listar mensagens: %w", err)
	}
	defer rows.Close()

	mensagens := make([]Mensagem, 0, f.Limit+1)
	for rows.Next() {
		m, err := lerMensagem(rows)
		if err != nil {
			return nil, nil, fmt.Errorf("ler mensagem: %w", err)
		}
		mensagens = append(mensagens, m)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, fmt.Errorf("listar mensagens: %w", err)
	}

	var anterior *PosicaoNaThread
	if len(mensagens) > f.Limit {
		mensagens = mensagens[:f.Limit]
		maisAntiga := mensagens[len(mensagens)-1]
		anterior = &PosicaoNaThread{OcorridaEm: maisAntiga.OcorridaEm, ID: maisAntiga.ID}
	}
	// Veio da mais nova para a mais antiga, que é como se corta o fim; a tela lê na ordem de
	// ocorrência.
	for i, j := 0, len(mensagens)-1; i < j; i, j = i+1, j-1 {
		mensagens[i], mensagens[j] = mensagens[j], mensagens[i]
	}
	return mensagens, anterior, nil
}
