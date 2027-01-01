-- +goose Up
-- O horário de atendimento e o SLA deixam de ser política provisória da v0.1 e passam a ser **dado do
-- playbook** (ADR-023, regra 1; ADR-024, regra 1) — a #100 fecha o que a #95 deixou declarado: "o
-- destino do horário é o playbook". As duas tabelas provisórias, `horario_atendimento` (a #84) e
-- `politica_atendimento` (a #228), **saem**, e o dado delas — as dez faixas da escola-piloto e os 20
-- minutos — **migra** para cá. Não há perda: é a mesma política, no dono definitivo. Manter as duas
-- seria duas verdades sobre o mesmo relógio, o que a ADR-023, regra 1, proíbe.
--
-- A política de atendimento continua existindo como **vista** sobre o playbook: a rota
-- `GET`/`PUT /api/v1/politica-de-atendimento` e a tela da v0.1 não mudam; muda só de onde a leitura vem.
-- O fuso continua sendo o `SCHOOL_TIMEZONE` de quem lê, e não uma coluna.
--
-- Duas partes numa migração só porque a troca é uma só: o SLA vira **coluna** do playbook
-- (`sla_minutos`, com o mesmo `CHECK` de positivo) e as faixas viram **tabela** do playbook. O nome
-- segue o do irmão `mensagem_playbook` — "um conteúdo **do** playbook" —, e não `faixa`: o playbook já
-- usa "faixa" para a **faixa de avaliação** (`avaliacao_idade_min/max`), e o nome curto confundiria as
-- duas.

-- 1) O SLA: coluna do playbook. Entra `NOT NULL` com o **valor inicial** de 20 minutos (ADR-023, regra
--    3) — que é o que a `politica_atendimento` já trazia desde a #228 —, e em seguida o valor **real** da
--    escola o substitui, para a migração não zerar uma política já editada pela tela. O `DEFAULT` existe
--    pela linha criada **fora do seed**: o caminho de criação do `SubstituirPlaybook` não conhece o SLA
--    (quem o edita é a rota da política), e sem ele a linha nasceria nula e recusada. O valor inicial é do
--    **schema**, e não uma constante de código: com a coluna preenchida, não sobra cópia do prazo no Go
--    (ADR-023, regra 1).
ALTER TABLE playbook
  ADD COLUMN sla_minutos integer NOT NULL DEFAULT 20,
  -- SLA que venceria na hora não é SLA (o mesmo `CHECK` da tabela que sai).
  ADD CONSTRAINT ck_playbook_sla_minutos CHECK (sla_minutos > 0);

-- O valor da escola, para onde ele foi editado: a `politica_atendimento` é a fonte que sai, e o
-- `COALESCE` mantém os 20 min quando ela não tem linha (de onde não haveria o que mover).
UPDATE playbook
SET sla_minutos = COALESCE((SELECT sla_minutos FROM politica_atendimento WHERE id = 1), sla_minutos);

-- 2) As faixas: tabela do playbook. A FK é a mesma forma das demais tabelas de conteúdo (`pergunta`,
--    `mensagem_playbook`, ...), e a cascata leva o horário junto se o playbook sair. As invariantes são
--    as de hoje: dia em 0..6, `inicio < fim` em 0..1440, e a faixa repetida recusada pela chave
--    natural, que agora é o par (versão, dia, início, fim).
CREATE TABLE horario_do_playbook (
  playbook_id   uuid NOT NULL REFERENCES playbook (id) ON DELETE CASCADE,
  dia_da_semana smallint NOT NULL,
  inicio        smallint NOT NULL,
  fim           smallint NOT NULL,
  created_at    timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT uniq_horario_do_playbook PRIMARY KEY (playbook_id, dia_da_semana, inicio, fim),
  CONSTRAINT ck_horario_do_playbook_dia_da_semana CHECK (dia_da_semana BETWEEN 0 AND 6),
  CONSTRAINT ck_horario_do_playbook_faixa CHECK (inicio >= 0 AND fim <= 1440 AND inicio < fim)
);

-- A migração do dado: as dez faixas da tabela provisória passam para a linha única do playbook. O
-- cruzamento com o playbook é o que amarra cada faixa ao dono; sem playbook (não é o caso do banco com
-- o seed da 0012) não há a quem amarrar, e nada é copiado.
INSERT INTO horario_do_playbook (playbook_id, dia_da_semana, inicio, fim)
SELECT p.id, h.dia_da_semana, h.inicio, h.fim
FROM horario_atendimento h
CROSS JOIN playbook p;

-- As tabelas provisórias saem: o dado já está no playbook, e mantê-las seria a segunda verdade. A ordem
-- não importa — nenhuma das duas referencia a outra.
DROP TABLE politica_atendimento;
DROP TABLE horario_atendimento;

-- +goose Down
-- Devolve o estado anterior **com o dado**: recria as duas tabelas provisórias e reescreve nelas o SLA e
-- o horário que estão no playbook. O `down` de uma migração que **move** dado precisa movê-lo de volta,
-- senão o ciclo `up → down → up` perderia a política da escola. Sem playbook (a linha saiu), o SLA cai no
-- ponto de partida da #228 (20 min) e o horário volta vazio: não há de onde copiá-lo.
CREATE TABLE politica_atendimento (
  id          smallint PRIMARY KEY DEFAULT 1,
  sla_minutos integer NOT NULL,
  CONSTRAINT ck_politica_atendimento_id  CHECK (id = 1),
  CONSTRAINT ck_politica_atendimento_sla CHECK (sla_minutos > 0)
);

INSERT INTO politica_atendimento (id, sla_minutos)
SELECT 1, COALESCE((SELECT sla_minutos FROM playbook), 20);

CREATE TABLE horario_atendimento (
  dia_da_semana smallint NOT NULL,
  inicio        smallint NOT NULL,
  fim           smallint NOT NULL,
  -- Chave natural: faixa idêntica no mesmo dia é duplicata, e o banco a recusa.
  CONSTRAINT uniq_horario_atendimento PRIMARY KEY (dia_da_semana, inicio, fim),
  CONSTRAINT ck_horario_dia_da_semana CHECK (dia_da_semana BETWEEN 0 AND 6),
  -- Faixa que não começa antes de terminar não é faixa.
  CONSTRAINT ck_horario_faixa CHECK (inicio >= 0 AND fim <= 1440 AND inicio < fim)
);

INSERT INTO horario_atendimento (dia_da_semana, inicio, fim)
SELECT dia_da_semana, inicio, fim FROM horario_do_playbook;

DROP TABLE horario_do_playbook;
ALTER TABLE playbook DROP CONSTRAINT ck_playbook_sla_minutos;
ALTER TABLE playbook DROP COLUMN sla_minutos;
