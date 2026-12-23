package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/rafabene/avantpro-prospecta/apps/api/internal/whatsapp"
)

// ErrConflitoDeIdempotencia indica a mesma chave de idempotência com outro pedido: não é
// repetição, e mandar o pedido novo com a chave velha esconderia o erro da tela.
var ErrConflitoDeIdempotencia = errors.New("chave de idempotencia ja usada com outro pedido")

// Os tipos do envio pela inbox. `text` é o do canal; `template` é só nosso, porque o canal não
// devolve o template no eco.
const (
	tipoTexto    = "text"
	tipoTemplate = "template"
)

// EnvioDaInbox é o que o atendente manda pela inbox: texto livre ou template.
type EnvioDaInbox struct {
	ConversaID string
	AutorID    string
	// Texto é o que fica na thread: o texto livre, ou o texto aprovado do template com as
	// variáveis preenchidas.
	Texto string
	// Template é nulo no texto livre.
	Template *TemplateDoEnvio
	// Chave é a `Idempotency-Key` do cliente: a mesma chave na mesma conversa é o mesmo envio.
	Chave string
}

// TemplateDoEnvio é o template que saiu: o nome e a categoria, que decide o custo (ADR-001), e as
// variáveis, que fazem parte do pedido.
type TemplateDoEnvio struct {
	Nome      string
	Categoria string
	Variaveis map[string]string
}

// resumoDoPedido é o que compara a repetição com o primeiro pedido. O do texto livre é o resumo
// do texto, como sempre foi; o do template é o do nome e das variáveis, e não o do texto
// preenchido, que muda se o canal mudar a copy aprovada.
func (e EnvioDaInbox) resumoDoPedido() string {
	conteudo := []byte(e.Texto)
	if e.Template != nil {
		nomes := make([]string, 0, len(e.Template.Variaveis))
		for nome := range e.Template.Variaveis {
			nomes = append(nomes, nome)
		}
		sort.Strings(nomes)
		conteudo = append([]byte("template\x00"), e.Template.Nome...)
		for _, nome := range nomes {
			conteudo = append(conteudo, 0)
			conteudo = append(conteudo, nome...)
			conteudo = append(conteudo, 0)
			conteudo = append(conteudo, e.Template.Variaveis[nome]...)
		}
	}
	resumo := sha256.Sum256(conteudo)
	return hex.EncodeToString(resumo[:])
}

// ChaveNoCanal é a chave de idempotência que vai ao canal: derivada da conversa e da chave do
// cliente, e não do id da linha, porque a linha só existe depois do aceite. Assim a repetição
// depois de um timeout ambíguo leva a mesma chave, e o canal não manda duas vezes.
func (e EnvioDaInbox) ChaveNoCanal() string {
	return uuid.NewSHA1(uuid.MustParse(e.ConversaID), []byte(e.Chave)).String()
}

// Despacho chama o canal para a conversa já conferida: é onde entram a janela e o envio.
type Despacho func(ctx context.Context, conversa Conversa) (whatsapp.Comprovante, error)

// EnviarPelaInbox grava o envio do dono da conversa, chamando `despachar` no meio. Devolve a mensagem
// e se ela é repetição de um envio já aceito.
//
// A trava é da chave, e não da conversa: o segundo pedido com a mesma chave espera o primeiro e
// devolve a mensagem que ele gravou — ou envia de novo, se o primeiro falhou —, sem segurar a
// ingestão e o heartbeat da conversa durante a chamada ao canal. Só o aceite grava a linha: a
// recusa do canal não deixa nada na thread, e a chave fica livre para outra tentativa.
func (p *Postgres) EnviarPelaInbox(ctx context.Context, envio EnvioDaInbox, despachar Despacho) (Mensagem, bool, error) {
	tx, err := p.Pool.Begin(ctx)
	if err != nil {
		return Mensagem{}, false, fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `select pg_advisory_xact_lock(hashtextextended($1, 0))`,
		envio.ConversaID+"|"+envio.Chave); err != nil {
		return Mensagem{}, false, fmt.Errorf("travar a chave: %w", err)
	}

	pedido := envio.resumoDoPedido()
	var existenteID, existentePedido string
	err = tx.QueryRow(ctx, `
		select id, pedido_sha256 from mensagem where conversa_id = $1 and chave_idempotencia = $2`,
		envio.ConversaID, envio.Chave).Scan(&existenteID, &existentePedido)
	switch {
	case err == nil:
		if existentePedido != pedido {
			return Mensagem{}, false, ErrConflitoDeIdempotencia
		}
		m, err := lerMensagem(tx.QueryRow(ctx, consultaDaMensagem+` where m.id = $1`, existenteID))
		if err != nil {
			return Mensagem{}, false, fmt.Errorf("ler o envio repetido: %w", err)
		}
		return m, true, nil
	case !errors.Is(err, pgx.ErrNoRows):
		return Mensagem{}, false, fmt.Errorf("achar o envio pela chave: %w", err)
	}

	conversa, err := conversaPorID(ctx, tx, envio.ConversaID, false)
	if err != nil {
		return Mensagem{}, false, err
	}
	if err := exigirPosse(ctx, tx, conversa, envio.AutorID); err != nil {
		return Mensagem{}, false, err
	}

	comprovante, err := despachar(ctx, conversa)
	if err != nil {
		return Mensagem{}, false, err
	}

	id, err := uuid.NewV7()
	if err != nil {
		return Mensagem{}, false, fmt.Errorf("gerar id da mensagem: %w", err)
	}
	ocorrida := comprovante.AceitoEm
	if ocorrida.IsZero() {
		ocorrida = time.Now()
	}
	tipo := tipoTexto
	var templateNome, templateCategoria *string
	if envio.Template != nil {
		tipo = tipoTemplate
		templateNome, templateCategoria = &envio.Template.Nome, &envio.Template.Categoria
	}
	if _, err := tx.Exec(ctx, `
		insert into mensagem (id, conversa_id, provedor_id, direcao, origem, autor_id, tipo, corpo,
		                      template_nome, template_categoria, chave_idempotencia, pedido_sha256,
		                      ocorrida_em)
		values ($1, $2, $3, 'saida', $4, $5, $6, $7, $8, $9, $10, $11, $12)`,
		id, envio.ConversaID, nulo(comprovante.InternalID), whatsapp.OrigemAPI, envio.AutorID, tipo,
		envio.Texto, templateNome, templateCategoria, envio.Chave, pedido, ocorrida); err != nil {
		return Mensagem{}, false, fmt.Errorf("gravar o envio: %w", err)
	}
	enviada, err := lerMensagem(tx.QueryRow(ctx, consultaDaMensagem+` where m.id = $1`, id))
	if err != nil {
		return Mensagem{}, false, fmt.Errorf("ler o envio: %w", err)
	}
	if err := registrarEvento(ctx, tx, EventoConversaMensagem, envio.ConversaID); err != nil {
		return Mensagem{}, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Mensagem{}, false, fmt.Errorf("commit: %w", err)
	}
	return enviada, false, nil
}

// exigirPosse é a regra da posse para agir pela conversa — enviar e encerrar (ADR-005): só o dono
// atual, com a posse em dia. A posse vencida que a varredura ainda não recolheu já não é de
// ninguém.
func exigirPosse(ctx context.Context, q consultor, conversa Conversa, autorID string) error {
	switch {
	case conversa.Estado == estadoEncerrada:
		return ErrConversaEncerrada
	case conversa.Estado == estadoBot:
		return &PosseDeOutro{Bot: true}
	case conversa.DonoID == nil:
		return ErrSemPosse
	case *conversa.DonoID != autorID:
		return posseDeOutro(ctx, q, *conversa.DonoID)
	case conversa.PosseExpiraEm != nil && !conversa.PosseExpiraEm.After(time.Now()):
		return ErrSemPosse
	}
	return nil
}
