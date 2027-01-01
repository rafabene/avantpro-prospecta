-- +goose Up
-- O lead e o aluno: o funil de quem se qualifica, e quem dança (#265). A `contato` e a `conversa`
-- existem desde a `0001`, e nenhuma das duas guardava o nome do aluno nem quem escreve: o
-- `contato.nome` é o nome do **perfil do WhatsApp** — de quem escreve —, e para o adolescente e o
-- adulto que falam por si ele **é** o nome de quem dança. É exatamente esse o caso que a cópia não
-- consegue distinguir hoje: o `boas_vindas` **pede** o dado (*"qual a idade de quem vai dançar? Se
-- for para você, é só dizer"*) e o modelo não tinha onde gravá-lo, então `[NOME]` e
-- `[NOME DO ALUNO]` colapsavam em quem é o aluno (regras.md, regra 2, corrigida na PR #151 da
-- arquitetura).
--
-- São **duas** entidades, e não uma:
--
--   * o **aluno** — quem dança: nome e idade, sem cadastro próprio (ADR-019, regra 4);
--   * o **lead** — o funil de **um contato** sobre **esse** aluno: a etapa, e quem escreve.
--
-- O nome não pode morar no `contato` (um responsável fala por dois alunos, e o nome do perfil é dele,
-- não do aluno), nem na `conversa` (a `retorno_6_meses` cita o aluno **meses depois**, com a conversa
-- já encerrada), nem no próprio `lead`: a ADR-012 pendura o mesmo aluno na lista de interesse
-- (`interesse`) quando não há turma ou vaga, e as duas relações apontam para o mesmo nome. Quem
-- guarda o nome é o aluno.
--
-- A `interesse` (ADR-012) **não** nasce aqui. Ela é a entidade própria da lista de espera — motivo
-- (`faixa_inexistente`, `sem_vaga`, `nao_apta`), faixa etária, `retorno_em`, expiração — e a `etapa`
-- abaixo **não** a tem: a ADR-012 recusou justamente reusar o lead com um estágio `lista_interesse`,
-- porque lead tem cadência e interesse não pode receber marketing automático. A tabela "Estados do
-- lead" do `negocio/processo.md` ainda lista `lista_interesse` entre os estados; quem manda é o
-- glossário, que fecha a `etapa` do funil sem ele.
--
-- Nada de motor e nada de cópia aqui: a migração cria onde o dado mora. Quem **escreve** o lead na
-- entrada é o bot de qualificação (F1.4), que ainda não existe; o caminho de escrita que existe hoje
-- é a rota `/api/v1/leads`, e é ela que a correção do atendente usa. O que a cópia (#258) faz com o
-- `quem_escreve` está dito na coluna.

-- Quem dança. Não é um cadastro autônomo do menor (ADR-019, regra 4): é o nome e a idade que o
-- responsável forneceu, e ele não tem login nem perfil. O mesmo aluno é pendurado pelo `lead` (o
-- funil) e, quando a ADR-012 entrar, pela `interesse` (a espera de vaga) — por isso o nome é dele, e
-- não de nenhuma das duas relações.
CREATE TABLE aluno (
  id         uuid PRIMARY KEY,
  -- Vazio é estado válido, como em `contato.nome`: a qualificação pergunta a **idade** primeiro
  -- (`boas_vindas`) e o nome depois (`q_nome`), e o aluno já existe entre as duas respostas. Quem
  -- cita `[NOME DO ALUNO]` com o nome vazio não sai com a lacuna — o marcador vazio cancela o envio
  -- (ADR-024, regra 8) —, e por isso a ausência do nome não precisa ser erro de banco.
  nome       text NOT NULL DEFAULT '',
  -- Idade, e não data de nascimento: a minimização da ADR-019, regra 5. A data de nascimento só entra
  -- com o mecanismo de aniversário (criança abaixo da idade mínima), que tem consentimento próprio
  -- (art. 14, §1º) e migração própria.
  idade      smallint,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT ck_aluno_idade CHECK (idade IS NULL OR idade BETWEEN 0 AND 120)
);

-- O funil de um contato sobre um aluno. "Um responsável pode falar por dois alunos" é o caso normal:
-- são dois leads do mesmo `contato_id`, cada um com o seu `aluno_id` — e é isso que impede o nome do
-- aluno de ser coluna única do contato.
CREATE TABLE lead (
  id           uuid PRIMARY KEY,
  contato_id   uuid NOT NULL REFERENCES contato (id) ON DELETE CASCADE,
  -- Um lead sem aluno não é lead: o objeto do funil é o aluno. `RESTRICT` porque o aluno é o dado de
  -- PII que a retenção apaga por rotina própria (ADR-019), e não por arrasto de um lead.
  aluno_id     uuid NOT NULL REFERENCES aluno (id) ON DELETE RESTRICT,
  -- A etapa do funil — o conjunto **fechado** do glossário ("etapa do funil"). Nasce `novo`: quem
  -- acabou de escrever ainda não respondeu nada. As **transições** são do motor (F1.4) e de quem
  -- atende (matrícula, perda), e não têm rota aqui: o `CHECK` garante o conjunto, não o caminho, e a
  -- ADR-010 exige que `matriculado` só mude por ação humana com autor — expor a escrita da etapa sem
  -- essa ação seria abrir o caminho que a ADR fecha.
  etapa        text NOT NULL DEFAULT 'novo',
  -- Quem escreve: `aluno` quando o dono do perfil é **quem dança** (o adolescente e o adulto que falam
  -- por si), `responsavel` quando é outra pessoa falando pela criança. É a chave que a cópia lê
  -- (#258) para decidir se `[NOME]` e `[NOME DO ALUNO]` são a **mesma pessoa** (e a mensagem fala com
  -- "você") ou duas (e o aluno segue na terceira pessoa).
  --
  -- **Nulo é estado válido**: a entrada ainda não perguntou — o `boas_vindas` *pede* o dado ("se for
  -- para você, é só dizer") — e a resposta pode não vir. Enquanto for nulo, a cópia **não colapsa**
  -- os nomes, que é o comportamento de hoje: o modelo guarda a **ausência da resposta**, em vez de um
  -- terceiro valor que todo leitor teria de tratar como caso especial.
  quem_escreve text,
  created_at   timestamptz NOT NULL DEFAULT now(),
  updated_at   timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT ck_lead_etapa CHECK (etapa IN (
    'novo', 'qualificado', 'aula_agendada', 'compareceu', 'em_fechamento',
    'matriculado', 'aguardando_retorno', 'perdido')),
  CONSTRAINT ck_lead_quem_escreve CHECK (
    quem_escreve IS NULL OR quem_escreve IN ('aluno', 'responsavel'))
);

-- A **identidade** do lead — o par (contato, aluno) — não vira `unique` aqui, e a ausência é
-- deliberada: a criação forja a linha do aluno a cada chamada, porque o que identifica a criança ainda
-- não é dado (nome não identifica um aluno, e o mesmo contato pode ter duas crianças com o mesmo
-- nome). Um `unique` sobre um par que o próprio caminho de escrita não consegue honrar seria uma
-- regra que o código não cumpre. Quem resolve a identidade do aluno é o motor da F1.4 — quando ele
-- **reaproveitar** a linha da criança que já tem funil, o par passa a ser único de verdade, e ele
-- ganha o código de conflito.

-- As duas pontas do lead são procuradas por si — a FK do contato (o funil dele) e a do aluno (os leads
-- da criança, e o `RESTRICT` da FK): cada uma precisa do seu índice.
CREATE INDEX idx_lead_contato_id ON lead (contato_id);
CREATE INDEX idx_lead_aluno_id ON lead (aluno_id);

-- O que **não** entra aqui, e por quê:
--
--   * **o lead em voo na conversa.** A conversa é o **canal** — um contato, uma thread —, e ela carrega
--     mais de um aluno ao longo do tempo (a mãe perguntando pelas duas filhas, o irmão que volta
--     meses depois). O caminho entre os dois existe **pelo contato**: `conversa.contato_id` →
--     `lead.contato_id`, e é ele que responde "quais leads esta conversa conhece" e quem sustenta a
--     derivação de papel da ADR-010 (o papel é do **contato**, e sai dos leads dele — é por isso que o
--     índice acima existe). Uma FK de mão única (`conversa.lead_id`) guardaria **um** lead; "qual está
--     em voo" é estado da máquina do bot (F1.4), e a coluna entra com o motor que a escreve, e não
--     antes dele.
--   * **o aluno como dado pessoal por prazo indefinido.** A ADR-019 mantém "os metadados de funil", e o
--     lead precisa do aluno para existir (`aluno_id` é `NOT NULL`): a rotina de retenção **esvazia o
--     aluno no lugar** — `nome` = '' e `idade` = `NULL`, os dois estados válidos lá em cima —, em vez de
--     apagar a linha. Enquanto o prazo não vence, o nome está lá: é ele que a `retorno_6_meses` cita
--     seis meses depois, com a conversa encerrada; depois do purge, o marcador vazio cancela o envio
--     (ADR-024, regra 8), e o `quem_escreve` — bandeira, não PII — continua junto da `etapa`.

-- +goose Down
-- As duas tabelas saem inteiras, na ordem inversa da dependência: o `lead` aponta para o `aluno`.
DROP TABLE lead;
DROP TABLE aluno;
