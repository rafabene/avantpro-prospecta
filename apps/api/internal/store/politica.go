package store

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// ActionPoliticaDeAtendimentoAlterada é a ação da trilha para a mudança da política da escola
// (#228). Ela é o **ato** — mudar o que a escola decide sobre o próprio atendimento —, e é o que
// a ADR-018 exige que tenha autor.
const ActionPoliticaDeAtendimentoAlterada = "attendance_policy_changed"

// PoliticaDeAtendimento é o que a escola decide sobre o próprio atendimento (#228): o horário de
// atendimento e o SLA. Os dois são o mesmo animal — a política da escola —, e por isso moram juntos
// e são lidos juntos. O SLA deixou de ser a constante `SLADeAtendimento` e passou a ser dado: o
// valor é lido a cada requisição, então muda na tela vale **sem restart**.
//
// O horário e o SLA são **dado do playbook** (ADR-023, ADR-024; #100): as faixas vivem na
// `horario_do_playbook` e o SLA na coluna `sla_minutos` da `playbook`. Esta struct é a **vista** que a
// rota da política monta a partir deles — quem lê não precisa saber onde o dado mora, e a tela da v0.1
// não mudou.
type PoliticaDeAtendimento struct {
	// Horario responde "está aberto?" e mede a espera útil — o relógio que o SLA conta.
	Horario *Horario
	// SLA é a partir de quanto de espera útil a conversa na fila está fora do prazo.
	SLA time.Duration
}

// EstaAberto e EsperaUtil delegam ao horário: a política **é** o horário mais o SLA, e não uma
// segunda verdade sobre ele.
func (p PoliticaDeAtendimento) EstaAberto(agora time.Time) bool { return p.Horario.EstaAberto(agora) }

func (p PoliticaDeAtendimento) EsperaUtil(inicio, agora time.Time) time.Duration {
	return p.Horario.EsperaUtil(inicio, agora)
}

// SLAEstourando é a **única** definição da condição (ADR-005, F0.7): a conversa **na fila** cuja
// espera útil passou do SLA. Fora da fila nunca estoura — a conversa com o bot não espera por
// humano, e a que alguém assumiu não está esperando. A varredura do alerta (#86), o destaque da
// inbox e a lista de pendências (#85) chamam esta função, cada uma com o seu `agora`; o SLA vem da
// política, e não de uma constante, o que mantém a definição uma só.
func (p PoliticaDeAtendimento) SLAEstourando(estado string, aguardandoDesde *time.Time, agora time.Time) bool {
	if estado != estadoAguardandoHumano || aguardandoDesde == nil {
		return false
	}
	return p.Horario.EsperaUtil(*aguardandoDesde, agora) > p.SLA
}

// PoliticaDeAtendimento lê o SLA e as faixas **do playbook** e monta a política no fuso da escola. O
// fuso não mora nas tabelas: é configuração de quem lê (`SCHOOL_TIMEZONE`), e mudá-lo muda a resposta
// sem migração.
//
// As duas leituras não vão numa transação: a política é recomputada a cada requisição, o PUT é atômico
// (o banco nunca guarda metade), e o pior caso de um PUT entre as duas é uma resposta com metade velha e
// metade nova — a leitura seguinte já é consistente. Uma transação por leitura da inbox custaria mais do
// que isso protege.
func (p *Postgres) PoliticaDeAtendimento(ctx context.Context, loc *time.Location) (PoliticaDeAtendimento, error) {
	var slaMinutos int
	if err := p.Pool.QueryRow(ctx, `select sla_minutos from playbook`).Scan(&slaMinutos); err != nil {
		return PoliticaDeAtendimento{}, fmt.Errorf("ler o SLA de atendimento: %w", err)
	}

	faixas, err := lerFaixas(ctx, p.Pool)
	if err != nil {
		return PoliticaDeAtendimento{}, err
	}
	return PoliticaDeAtendimento{Horario: NovoHorario(loc, faixas), SLA: time.Duration(slaMinutos) * time.Minute}, nil
}

// lerFaixas lê as faixas do horário do playbook de quem consulta: o pool, na leitura, ou a transação, no
// PUT, para a leitura e a escrita verem o mesmo estado.
func lerFaixas(ctx context.Context, q interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}) ([]Faixa, error) {
	rows, err := q.Query(ctx, `
		select dia_da_semana, inicio, fim
		from horario_do_playbook
		order by dia_da_semana, inicio`)
	if err != nil {
		return nil, fmt.Errorf("listar horário de atendimento: %w", err)
	}
	defer rows.Close()

	var faixas []Faixa
	for rows.Next() {
		var dia, inicio, fim int
		if err := rows.Scan(&dia, &inicio, &fim); err != nil {
			return nil, fmt.Errorf("ler faixa de atendimento: %w", err)
		}
		faixas = append(faixas, Faixa{DiaDaSemana: time.Weekday(dia), Inicio: inicio, Fim: fim})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listar horário de atendimento: %w", err)
	}
	return faixas, nil
}

// ViolacaoDaPolitica é uma regra da política que o expediente enviado fere. Carrega o que a tela
// precisa para corrigir: **onde** (o índice da faixa e o campo) e **o quê** (o texto).
type ViolacaoDaPolitica struct {
	// Indice é a posição da faixa ofendida no `faixas` enviado; -1 quando a violação não é de uma
	// faixa.
	Indice int
	// Campo é o campo do contrato: "dia_da_semana", "inicio" ou "fim".
	Campo string
	// Codigo é o código estável do topo do Problem: `HORARIO_INVALIDO` ou `HORARIO_SOBREPOSTO`.
	Codigo string
	// Mensagem é o texto para a tela, colado no campo.
	Mensagem string
}

// PoliticaInvalida é a recusa de um expediente que não pode ser gravado. Leva **todas** as
// violações: a tela mostra todas de uma vez, e não uma por reenvio.
type PoliticaInvalida struct {
	Violacoes []ViolacaoDaPolitica
}

func (e *PoliticaInvalida) Error() string {
	return "a política de atendimento enviada é inválida"
}

// diasDaSemana nomeia o dia para a mensagem — o admin lê "segunda", não "1".
var diasDaSemana = map[time.Weekday]string{
	time.Sunday:    "domingo",
	time.Monday:    "segunda",
	time.Tuesday:   "terça",
	time.Wednesday: "quarta",
	time.Thursday:  "quinta",
	time.Friday:    "sexta",
	time.Saturday:  "sábado",
}

// ValidarPoliticaDeAtendimento recusa, sobre o **conjunto inteiro**, o que o banco não recusa
// sozinho com texto. As invariantes de uma faixa (dia em 0..6, inicio/fim em 0..1440, inicio < fim)
// também são `CHECK` da `horario_do_playbook`, e a faixa repetida é a chave primária; aqui elas ganham
// **texto**, em vez do 500 de um erro de SQL. A **sobreposição** entre faixas do mesmo dia não está no
// banco: duas faixas que compartilham um minuto tornam o expediente ambíguo, e a decisão é recusá-la
// aqui, no único lugar que vê o conjunto todo (a tela não vê, porque editar faixa a faixa não conhece
// as vizinhas). `fim` é exclusivo, então faixas que se encostam (12:00) **não** se sobrepõem.
func ValidarPoliticaDeAtendimento(faixas []Faixa) []ViolacaoDaPolitica {
	var violacoes []ViolacaoDaPolitica
	for i, f := range faixas {
		if f.DiaDaSemana < time.Sunday || f.DiaDaSemana > time.Saturday {
			violacoes = append(violacoes, ViolacaoDaPolitica{
				Indice: i, Campo: "dia_da_semana", Codigo: "HORARIO_INVALIDO",
				Mensagem: "O dia da semana precisa estar entre 0 (domingo) e 6 (sábado).",
			})
		}
		if f.Inicio < 0 || f.Fim > 1440 || f.Inicio >= f.Fim {
			violacoes = append(violacoes, ViolacaoDaPolitica{
				Indice: i, Campo: "fim", Codigo: "HORARIO_INVALIDO",
				Mensagem: "A faixa precisa começar antes de terminar, entre 0 e 1440 minutos.",
			})
		}
	}

	// Sobreposição: por dia, cada par de faixas. Duplicata exata também cai aqui.
	indicesPorDia := map[time.Weekday][]int{}
	for i, f := range faixas {
		indicesPorDia[f.DiaDaSemana] = append(indicesPorDia[f.DiaDaSemana], i)
	}
	for _, indices := range indicesPorDia {
		for a := 0; a < len(indices); a++ {
			for b := a + 1; b < len(indices); b++ {
				primeira, segunda := faixas[indices[a]], faixas[indices[b]]
				if primeira.Inicio < segunda.Fim && segunda.Inicio < primeira.Fim {
					violacoes = append(violacoes, ViolacaoDaPolitica{
						Indice: indices[b], Campo: "inicio", Codigo: "HORARIO_SOBREPOSTO",
						Mensagem: "Esta faixa se sobrepõe a outra de " + diasDaSemana[segunda.DiaDaSemana] + ".",
					})
				}
			}
		}
	}
	return violacoes
}

// SubstituirPoliticaDeAtendimento grava a política nova — as faixas e o SLA — **no playbook**, numa
// **transação só**: o banco nunca fica com metade da política, e a validação acontece antes de qualquer
// escrita. Compara com a atual e, quando nada muda, não escreve nem audita: ato é mudança, e um PUT
// idempotente não é um ato.
//
// A linha do playbook é travada (`for update`) antes do replace: com dois admins salvando ao mesmo
// tempo, o segundo espera o primeiro, em vez de correr com o `DELETE`+`INSERT` do horário. O mesmo
// `for update` serializa esta escrita com o `SubstituirPlaybook` — os dois são escritores do playbook, e
// nenhum pode ver o outro pela metade. A auditoria entra na mesma transação do ato (ADR-018): mudar a
// política sem prova não acontece.
//
// A escrita toca **só** o que é da política: as faixas da `horario_do_playbook` e o `sla_minutos` do
// playbook. O resto do playbook — configuração, perguntas, textos, palavras-chave, textos da escola —
// fica intocado: é o outro escritor quem manda nele, e é o que faz as duas rotas não se apagarem.
func (p *Postgres) SubstituirPoliticaDeAtendimento(ctx context.Context, faixas []Faixa, sla time.Duration, autor AuditEvent) error {
	if violacoes := ValidarPoliticaDeAtendimento(faixas); len(violacoes) > 0 {
		return &PoliticaInvalida{Violacoes: violacoes}
	}
	if sla <= 0 {
		return errors.New("o SLA precisa ser positivo")
	}

	tx, err := p.Pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// O id vem junto do SLA: é o dono das faixas que vamos substituir, e a leitura trava a linha para os
	// dois escritores do playbook não se atropelarem.
	var playbookID string
	var slaAtual int
	if err := tx.QueryRow(ctx, `select id, sla_minutos from playbook for update`).Scan(&playbookID, &slaAtual); err != nil {
		return fmt.Errorf("ler o SLA atual: %w", err)
	}
	faixasAtuais, err := lerFaixas(ctx, tx)
	if err != nil {
		return err
	}

	if mesmasFaixas(faixasAtuais, faixas) && time.Duration(slaAtual)*time.Minute == sla {
		return tx.Commit(ctx)
	}
	motivo := resumoDaMudanca(faixasAtuais, time.Duration(slaAtual)*time.Minute, faixas, sla)

	if _, err := tx.Exec(ctx, `delete from horario_do_playbook where playbook_id = $1`, playbookID); err != nil {
		return fmt.Errorf("limpar o horário de atendimento: %w", err)
	}
	for _, f := range faixas {
		if _, err := tx.Exec(ctx,
			`insert into horario_do_playbook (playbook_id, dia_da_semana, inicio, fim) values ($1, $2, $3, $4)`,
			playbookID, int(f.DiaDaSemana), f.Inicio, f.Fim); err != nil {
			return fmt.Errorf("gravar faixa de atendimento: %w", err)
		}
	}
	if _, err := tx.Exec(ctx,
		`update playbook set sla_minutos = $2, updated_at = now() where id = $1`,
		playbookID, int(sla/time.Minute)); err != nil {
		return fmt.Errorf("gravar o SLA de atendimento: %w", err)
	}

	// O alvo é vazio: a política é uma só, e o ato (a ação) já diz sobre o que ele foi. O motivo
	// guarda o antes → depois **compacto** — o SLA e o tamanho do horário —, e não o despejo das
	// faixas: é o que responde "o que mudou" sem virar cópia do dado.
	if err := registrarAuditoria(ctx, tx, AuditEvent{
		AtorID:    autor.AtorID,
		Acao:      ActionPoliticaDeAtendimentoAlterada,
		Motivo:    motivo,
		RequestID: autor.RequestID,
	}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// mesmasFaixas compara dois conjuntos de faixas pela ordem canônica — dia e início —, sem depender
// da ordem em que vieram.
func mesmasFaixas(a, b []Faixa) bool {
	if len(a) != len(b) {
		return false
	}
	ordenar := func(faixas []Faixa) []Faixa {
		cp := append([]Faixa(nil), faixas...)
		sort.Slice(cp, func(i, j int) bool {
			if cp[i].DiaDaSemana != cp[j].DiaDaSemana {
				return cp[i].DiaDaSemana < cp[j].DiaDaSemana
			}
			if cp[i].Inicio != cp[j].Inicio {
				return cp[i].Inicio < cp[j].Inicio
			}
			return cp[i].Fim < cp[j].Fim
		})
		return cp
	}
	oa, ob := ordenar(a), ordenar(b)
	for i := range oa {
		if oa[i] != ob[i] {
			return false
		}
	}
	return true
}

// resumoDaMudanca é o antes → depois compacto da trilha: o SLA em minutos e o tamanho do horário.
// A forma "a → b" é a que a tela da trilha já lê (a troca de papel usa a mesma).
func resumoDaMudanca(antes []Faixa, slaAntes time.Duration, depois []Faixa, slaDepois time.Duration) string {
	var partes []string
	if slaAntes != slaDepois {
		partes = append(partes, fmt.Sprintf("sla %d → %d min", int(slaAntes/time.Minute), int(slaDepois/time.Minute)))
	}
	if !mesmasFaixas(antes, depois) {
		if len(antes) == len(depois) {
			partes = append(partes, "horário alterado")
		} else {
			partes = append(partes, fmt.Sprintf("faixas %d → %d", len(antes), len(depois)))
		}
	}
	return strings.Join(partes, "; ")
}
