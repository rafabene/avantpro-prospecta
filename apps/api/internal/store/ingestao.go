package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/rafabene/avantpro-prospecta/apps/api/internal/whatsapp"
)

// IngerirEvento grava o que chegou do canal: contato, conversa e mensagem, mais os status de
// entrega.
//
// A idempotência vem dos próprios dados, e não de uma tabela de controle: o `unique` do `wamid`
// impede a entrega repetida de virar segunda mensagem, e o status só caminha para frente. A
// entrega do provedor é "ao menos uma vez" — repetir é o esperado, não a exceção.
//
// Tudo numa transação: mensagem sem contato, ou conversa sem mensagem, seriam efeito pela
// metade.
func (p *Postgres) IngerirEvento(ctx context.Context, evento whatsapp.Evento) error {
	if evento.Vazio() {
		return nil
	}

	tx, err := p.Pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var avisos eventos
	for _, mensagem := range evento.Mensagens {
		if err := ingerirMensagem(ctx, tx, mensagem, evento.RecebidoEm, &avisos); err != nil {
			return err
		}
	}
	for _, eco := range evento.Ecos {
		if err := ingerirEco(ctx, tx, eco, evento.RecebidoEm, &avisos); err != nil {
			return err
		}
	}
	for _, aviso := range evento.AccountUpdates {
		if err := registrarConta(ctx, tx, aviso, evento.RecebidoEm); err != nil {
			return err
		}
	}
	for _, alteracao := range evento.Alteracoes {
		if err := ingerirAlteracao(ctx, tx, alteracao, evento.RecebidoEm, &avisos); err != nil {
			return err
		}
	}
	for _, status := range evento.Statuses {
		if err := atualizarStatus(ctx, tx, status, &avisos); err != nil {
			return err
		}
	}
	if err := registrarEventos(ctx, tx, avisos); err != nil {
		return err
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

// Estados da conversa que a ingestão escreve (ADR-005).
const (
	estadoAguardandoHumano = "aguardando_humano"
	estadoHumano           = "humano"
)

// estadoDeQuemChega é o estado em que nasce a conversa que o **contato** abriu. É o ponto único
// dessa escolha: na v0.1 não há bot, então ela nasce na fila; quando o bot existir (F1.4), é só
// aqui que volta a ser `bot`.
const estadoDeQuemChega = estadoAguardandoHumano

func ingerirMensagem(ctx context.Context, tx pgx.Tx, mensagem whatsapp.MensagemRecebida, recebidoEm time.Time, avisos *eventos) error {
	contatoID, err := upsertContato(ctx, tx, mensagem.De)
	if err != nil {
		return err
	}

	ocorrida := mensagem.RecebidaEm
	if ocorrida.IsZero() {
		ocorrida = recebidoEm
	}

	// A espera começa quando o contato escreveu, no relógio dele: é o que ele sente, e o atraso do
	// provedor também conta como espera.
	conversaID, err := conversaAberta(ctx, tx, contatoID, estadoDeQuemChega, ocorrida)
	if err != nil {
		return err
	}

	id, err := uuid.NewV7()
	if err != nil {
		return fmt.Errorf("gerar id da mensagem: %w", err)
	}

	var midiaID, midiaTipo, midiaNome, midiaLegenda, midiaSha string
	if mensagem.Midia != nil {
		midiaID = mensagem.Midia.ID
		midiaTipo = string(mensagem.Midia.Tipo)
		midiaNome = mensagem.Midia.Nome
		midiaLegenda = mensagem.Midia.Legenda
		midiaSha = mensagem.Midia.Sha256
	}
	var escolhaID string
	if mensagem.Escolha != nil {
		escolhaID = mensagem.Escolha.ID
	}

	comando, err := tx.Exec(ctx, `
		insert into mensagem (id, conversa_id, wamid, direcao, tipo, corpo, escolha_id,
		                      responde_wamid, midia_id, midia_tipo, midia_nome, midia_legenda,
		                      midia_sha256, ocorrida_em)
		values ($1, $2, $3, 'entrada', $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
		on conflict (wamid) do nothing`,
		id, conversaID, mensagem.ID, mensagem.Tipo, corpoDaMensagem(mensagem), nulo(escolhaID),
		nulo(mensagem.Responde), nulo(midiaID), nulo(midiaTipo), nulo(midiaNome), nulo(midiaLegenda),
		nulo(midiaSha), ocorrida)
	if err != nil {
		return fmt.Errorf("gravar mensagem: %w", err)
	}
	if comando.RowsAffected() == 0 {
		// Entrega repetida: a mensagem já está gravada, com o mesmo `wamid`. Não é erro, e não
		// há o que logar — o estado do banco já conta a história.
		return nil
	}

	// A conversa guarda quando recebeu a última mensagem, e isso responde "a janela de 24h está
	// aberta?" quando o provedor não responde (ADR-017, regra 5). `greatest` para a entrega
	// atrasada não fazer o relógio andar para trás.
	_, err = tx.Exec(ctx, `
		update conversa
		set ultima_mensagem_recebida_em = greatest(coalesce(ultima_mensagem_recebida_em, $2), $2),
		    updated_at = now()
		where id = $1`, conversaID, ocorrida)
	if err != nil {
		return fmt.Errorf("atualizar a conversa: %w", err)
	}
	avisos.add(EventoConversaMensagem, conversaID)
	return nil
}

// ingerirEco grava a mensagem que saiu do número pelo app — a coexistência. Ela é saída
// **humana** (ADR-005), então a conversa passa a posse humana: é o estado que o bot e a cadência
// vão consultar para se calar quando existirem.
//
// O eco do **nosso** envio chega pelo mesmo caminho e não muda dono: a mensagem já está gravada
// com `origem = api`, quem a escreve é a porta de envio, e o `on conflict` não deixa a entrega
// repetida passar. É a **origem** que separa "o atendente respondeu" de "nós respondemos" — e não
// a direção, que é `saida` nos dois casos.
func ingerirEco(ctx context.Context, tx pgx.Tx, eco whatsapp.Eco, recebidoEm time.Time, avisos *eventos) error {
	contatoID, err := upsertContato(ctx, tx, eco.Para)
	if err != nil {
		return err
	}

	ocorrida := eco.EnviadaEm
	if ocorrida.IsZero() {
		ocorrida = recebidoEm
	}

	// Quem abriu a conversa pelo app foi o atendente: ela já nasce dele, e não há lead esperando.
	conversaID, err := conversaAberta(ctx, tx, contatoID, estadoHumano, ocorrida)
	if err != nil {
		return err
	}

	id, err := uuid.NewV7()
	if err != nil {
		return fmt.Errorf("gerar id do eco: %w", err)
	}

	var midiaID, midiaTipo, midiaNome, midiaLegenda, midiaSha string
	if eco.Midia != nil {
		midiaID = eco.Midia.ID
		midiaTipo = string(eco.Midia.Tipo)
		midiaNome = eco.Midia.Nome
		midiaLegenda = eco.Midia.Legenda
		midiaSha = eco.Midia.Sha256
	}

	comando, err := tx.Exec(ctx, `
		insert into mensagem (id, conversa_id, wamid, direcao, origem, tipo, corpo,
		                      responde_wamid, midia_id, midia_tipo, midia_nome, midia_legenda,
		                      midia_sha256, ocorrida_em)
		values ($1, $2, $3, 'saida', $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
		on conflict (wamid) do nothing`,
		id, conversaID, eco.ID, whatsapp.OrigemApp, eco.Tipo, eco.Texto,
		nulo(eco.Responde), nulo(midiaID), nulo(midiaTipo), nulo(midiaNome), nulo(midiaLegenda),
		nulo(midiaSha), ocorrida)
	if err != nil {
		return fmt.Errorf("gravar eco: %w", err)
	}
	if comando.RowsAffected() == 0 {
		// Já conhecida: entrega repetida, ou o eco do nosso próprio envio. Sem mensagem nova, não
		// há dono a marcar.
		return nil
	}

	// O atendente respondeu no celular: a conversa é dele (ADR-005), como se tivesse assumido na
	// inbox. A janela de 24h **não** se move — resposta pelo app não abre nem estende janela
	// (ADR-016) —, e é por isso que `ultima_mensagem_recebida_em` fica fora daqui.
	if _, err := tx.Exec(ctx, `
		update conversa set estado = $2, updated_at = now() where id = $1`, conversaID, estadoHumano); err != nil {
		return fmt.Errorf("assumir a conversa: %w", err)
	}
	avisos.add(EventoConversaMensagem, conversaID)
	return nil
}

// upsertContato acha ou cria o contato pela identidade da ADR-002: telefone em E.164 quando
// conhecido, BSUID quando o WhatsApp esconde o número. `on conflict do nothing` porque são dois
// índices únicos, e o conflito pode ser em qualquer um dos dois.
func upsertContato(ctx context.Context, tx pgx.Tx, contato whatsapp.Contato) (string, error) {
	id, err := uuid.NewV7()
	if err != nil {
		return "", fmt.Errorf("gerar id do contato: %w", err)
	}

	var contatoID string
	err = tx.QueryRow(ctx, `
		insert into contato (id, telefone, bsuid, nome)
		values ($1, $2, $3, $4)
		on conflict do nothing
		returning id`, id, nulo(contato.Telefone), nulo(contato.BSUID), contato.Nome).Scan(&contatoID)
	if errors.Is(err, pgx.ErrNoRows) {
		// Já existe. Quando o telefone e o BSUID apontam para linhas diferentes, o contato é o do
		// telefone: troca de número cria histórico dividido, e a ADR-002 assume essa dívida em vez
		// de tentar adivinhar a fusão aqui.
		err = tx.QueryRow(ctx, `
			select id from contato
			where ($1::text is not null and telefone = $1)
			   or ($2::text is not null and bsuid = $2)
			order by (telefone = $1) desc nulls last
			limit 1`, nulo(contato.Telefone), nulo(contato.BSUID)).Scan(&contatoID)
	}
	if err != nil {
		return "", fmt.Errorf("gravar contato: %w", err)
	}

	// Nome só entra quando vem: entrega sem perfil não apaga o nome que já conhecemos.
	if contato.Nome != "" {
		if _, err := tx.Exec(ctx, `update contato set nome = $2, updated_at = now() where id = $1`, contatoID, contato.Nome); err != nil {
			return "", fmt.Errorf("atualizar contato: %w", err)
		}
	}
	return contatoID, nil
}

// conversaAberta devolve a conversa em andamento do contato, abrindo uma no `estado` dado quando
// não houver. O índice parcial garante que só existe uma aberta, e `on conflict` com a mesma
// condição resolve a corrida sem exceção.
//
// Quando ela nasce na fila, `desde` é o início da espera. Ele só é gravado na abertura: a
// próxima mensagem do mesmo contato acha a conversa e não o move — a fila é por tempo de espera,
// e não pela última mensagem.
//
// A conversa nasce presa à **versão do playbook** publicada no momento da abertura (ADR-008,
// regra 2): é a versão com que ela começou, e é nela que termina — publicar outra não a move. Fica
// nula enquanto não houver playbook publicado; o primeiro é o seed (#99).
func conversaAberta(ctx context.Context, tx pgx.Tx, contatoID, estado string, desde time.Time) (string, error) {
	id, err := uuid.NewV7()
	if err != nil {
		return "", fmt.Errorf("gerar id da conversa: %w", err)
	}

	var conversaID string
	err = tx.QueryRow(ctx, `
		insert into conversa (id, contato_id, estado, aguardando_desde, playbook_id)
		values ($1, $2, $3, case when $3 = $5 then $4::timestamptz end,
		        (select id from playbook where version is not null order by version desc limit 1))
		on conflict (contato_id) where estado <> 'encerrada' do nothing
		returning id`, id, contatoID, estado, desde, estadoAguardandoHumano).Scan(&conversaID)
	if errors.Is(err, pgx.ErrNoRows) {
		err = tx.QueryRow(ctx, `
			select id from conversa where contato_id = $1 and estado <> 'encerrada' limit 1`,
			contatoID).Scan(&conversaID)
	}
	if err != nil {
		return "", fmt.Errorf("abrir conversa: %w", err)
	}
	return conversaID, nil
}

// atualizarStatus move o estado de entrega de uma mensagem nossa — só para frente. A entrega
// chega fora de ordem, e "lido" depois de "entregue" não pode voltar para "enviado".
//
// A mensagem enviada pela inbox nasce sem `wamid`, só com o id do aceite: a entrega casa por um
// ou pelo outro, e a primeira que traz o id do aceite grava o `wamid` dela.
//
// `failed` é aceito antes de `delivered`, porque depois disso a mensagem chegou; zero linhas
// afetadas significa mensagem que não é nossa, ou estado que não caminha.
func atualizarStatus(ctx context.Context, tx pgx.Tx, status whatsapp.StatusDeEnvio, avisos *eventos) error {
	if status.InternalID != "" {
		if _, err := tx.Exec(ctx, `
			update mensagem set wamid = $2
			where provedor_id = $1 and wamid is null`, status.InternalID, status.ID); err != nil {
			return fmt.Errorf("gravar o wamid do envio: %w", err)
		}
	}
	var conversaID string
	err := tx.QueryRow(ctx, `
		update mensagem
		set status = $2
		where wamid = $1
		  and (
		    status is null
		    or (status in ('sent', 'delivered') and $2 = 'read')
		    or (status = 'sent' and $2 in ('delivered', 'failed'))
		  )
		returning conversa_id`, status.ID, status.Status).Scan(&conversaID)
	if errors.Is(err, pgx.ErrNoRows) {
		// Mensagem que não temos, ou status que não anda para frente: nada mudou na thread.
		return nil
	}
	if err != nil {
		return fmt.Errorf("atualizar status: %w", err)
	}
	avisos.add(EventoConversaMensagem, conversaID)
	return nil
}

// corpoDaMensagem é o que a pessoa "disse": o texto, ou o rótulo do botão que ela tocou. O `id`
// da escolha fica na coluna dele, porque é a chave de negócio, e o rótulo é o que se lê.
func corpoDaMensagem(mensagem whatsapp.MensagemRecebida) string {
	if mensagem.Texto != "" {
		return mensagem.Texto
	}
	if mensagem.Escolha != nil {
		return mensagem.Escolha.Rotulo
	}
	return ""
}

// nulo devolve NULL para vazio: nos índices únicos do contato, `”` colidiria com o próximo
// contato sem telefone.
func nulo(valor string) any {
	if valor == "" {
		return nil
	}
	return valor
}
