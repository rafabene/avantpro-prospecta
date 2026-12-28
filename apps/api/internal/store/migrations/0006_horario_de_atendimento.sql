-- +goose Up
-- Horário de atendimento (ADR-008). Na v0.1 ele entra **fixo aqui, versionado no repositório**, por
-- decisão de produto — e isto contraria o padrão da casa em dois pontos: "nenhum dado do cliente no
-- código" e "seed de desenvolvimento separado da migração, nunca em produção". Não é descuido: a
-- escola-piloto é uma só e ainda não existe tela para configurar horário, então o dado da escola
-- vive no código até existir para onde movê-lo. **É dívida assumida**, e quem a paga é a **tela de
-- configuração do horário** (issue própria), que o transforma em dado editável; o destino de longo
-- prazo é a F1.1, quando o horário vira dado do playbook (ADR-008). Até lá, mudar horário é
-- **migração nova** — esta nunca é editada depois de aplicada.
--
-- A tabela guarda o relógio de parede da escola; o fuso é o `SCHOOL_TIMEZONE`, e não uma coluna.
-- Uma faixa por linha; várias no mesmo dia são permitidas (o almoço, quando houver), e dia fechado
-- é a **ausência de faixa** — o domingo não tem linha. `inicio`/`fim` são minutos desde a meia-noite
-- (0 a 1440): a comparação "está aberto?" é um `>=`/`<` de inteiros, e o horário de verão fica onde
-- ele existe — no fuso com que o Go monta o instante. `fim` é exclusivo, e 1440 é a meia-noite
-- seguinte. `dia_da_semana` segue `time.Weekday`: 0=domingo .. 6=sábado.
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

-- Os horários da escola-piloto (a dívida acima): segunda a quinta em duas faixas, sexta só à tarde,
-- sábado de manhã e domingo fechado.
INSERT INTO horario_atendimento (dia_da_semana, inicio, fim) VALUES
  (1, 8 * 60 + 30, 11 * 60), (1, 16 * 60, 20 * 60 + 30),  -- segunda
  (2, 8 * 60 + 30, 11 * 60), (2, 16 * 60, 20 * 60 + 30),  -- terça
  (3, 8 * 60 + 30, 11 * 60), (3, 16 * 60, 20 * 60 + 30),  -- quarta
  (4, 8 * 60 + 30, 11 * 60), (4, 16 * 60, 20 * 60 + 30),  -- quinta
  (5, 17 * 60, 19 * 60 + 30),                             -- sexta
  (6, 9 * 60, 12 * 60);                                   -- sábado  (domingo: fechado, sem linha)

-- +goose Down
DROP TABLE horario_atendimento;
