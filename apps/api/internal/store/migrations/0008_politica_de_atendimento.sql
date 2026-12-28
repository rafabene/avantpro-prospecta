-- +goose Up
-- A política da escola (#228): o SLA de atendimento vira **dado**. Ele entrou como constante no
-- código (`store.SLADeAtendimento`, 20 min) na #84 — o mesmo formato que o `POSSE_TTL` tinha antes
-- da #80 —, e a #232 (o SLA como variável de ambiente) foi absorvida por esta issue: o SLA é
-- **política da escola**, como o horário, e o critério é o padrão de dado/ambiente/segredo — quem
-- decide é a escola, então é dado: mora no banco, com tela, auditado (ADR-018) e validado por
-- texto.
--
-- Uma linha só: a política da escola é uma. O `id` fixo e o `CHECK (id = 1)` fazem de "existe no
-- máximo uma" uma regra do banco, e não do código; `sla_minutos > 0` recusa um SLA que venceria na
-- hora. O horário de atendimento continua na `horario_atendimento` (#84), com as suas faixas e o
-- seu `CHECK` — as duas são lidas e editadas juntas, pela **mesma** tela (o PUT do conjunto), numa
-- transação só, de modo que o banco nunca fica com metade da política nova.
CREATE TABLE politica_atendimento (
  id          smallint PRIMARY KEY DEFAULT 1,
  sla_minutos integer NOT NULL,
  CONSTRAINT ck_politica_atendimento_id  CHECK (id = 1),
  CONSTRAINT ck_politica_atendimento_sla CHECK (sla_minutos > 0)
);

-- A carga inicial: o valor que a constante tinha (20 min), para o deploy **não** mudar o
-- comportamento. Daqui em diante quem manda no SLA é esta linha, editada pela tela — os 20 min da
-- migração são o ponto de partida, e não um número eterno.
INSERT INTO politica_atendimento (id, sla_minutos) VALUES (1, 20);

-- +goose Down
DROP TABLE politica_atendimento;
