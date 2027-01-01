-- +goose Up
-- Os **textos da escola**: o dado que os textos do playbook pedem por marcador — `[ENDEREÇO]`,
-- `[DURAÇÃO]`, `[FORMAS DE PAGAMENTO]`, `[DIFERENCIAL DA ESCOLA]`, ... — e não tinha onde morar. O
-- playbook guarda o **roteiro** (o que se diz, com o marcador no lugar do dado); esta tabela guarda o que
-- o marcador resolve, e é ela que fecha a lacuna que o seed revelou: a `0010` só tinha faixa, prazo e
-- coordenadas, e o roteiro pede muito mais que isso.
--
-- Chave-valor **pelo marcador**. A tabela é um **par**, e não uma coluna por marcador: o conjunto é
-- vocabulário do produto, cresce por decisão dele, e uma coluna por marcador faria cada marcador novo ser
-- `ALTER TABLE` no playbook. Um `jsonb` também não: o padrão de dados o reserva para o que não tem
-- consulta relacional, e aqui o marcador é chave de verdade — é por ele que o envio busca o valor.
--
-- O `marcador` é um **conjunto fechado**, e este `CHECK` é quem o fecha. Ele **não** é o mesmo conjunto de
-- `marcadoresConhecidos` (`playbook.go`): aquele é tudo o que o servidor aceita nos **textos**, e este é o
-- subconjunto que a **escola escreve** — nome e idade vêm do contato, modalidade e turma do sistema, data e
-- horário do agendamento, e o horário de atendimento é a #100. `text` + `CHECK`, e não `enum` (padrão de
-- dados): o conjunto muda por decisão de produto, e a migração reversível vale mais que o `enum`.
--
-- Dois pares de nomes são **dívida de consolidação registrada** e entram **separados**, como o roteiro os
-- escreve: `[DIFERENCIAL]`/`[DIFERENCIAL DA ESCOLA]` e as duas formas de estacionamento — dois nomes para o
-- mesmo dado. Consolidar é renomear os textos, que é outro movimento; até lá, o par existe aqui, e a mesma
-- decisão de produto que renomear os textos também decide o que fazer com as duas linhas.
CREATE TABLE texto_da_escola (
  playbook_id uuid NOT NULL REFERENCES playbook (id) ON DELETE CASCADE,
  -- A chave do dado: o marcador entre colchetes, sem os colchetes (`[ENDEREÇO]` → `ENDEREÇO`).
  marcador    text NOT NULL,
  -- O que a escola escreveu. **Vazio é estado válido** — "o marcador existe e a escola ainda não o
  -- escreveu" —, e quem decide o que fazer com ele é o envio: **marcador vazio não envia** (ADR-024,
  -- regra 8), e a mensagem fica parada em vez de sair com lacuna. É por isso que não há default: quem
  -- grava diz o que a linha vale, e um `''` silencioso esconderia o marcador que ninguém preencheu.
  valor       text NOT NULL,
  created_at  timestamptz NOT NULL DEFAULT now(),
  updated_at  timestamptz NOT NULL DEFAULT now(),
  -- Um valor por marcador na versão: a chave natural, e o que o seed usa para não duplicar. A chave
  -- primária composta deixa o `playbook_id` na frente, e é ela que indexa a FK.
  CONSTRAINT uniq_texto_da_escola_marcador PRIMARY KEY (playbook_id, marcador),
  -- O conjunto fechado. A lista abaixo é a **mesma** de `marcadoresDaEscola`, a constante do store
  -- (`playbook.go`), e um teste insere cada marcador dela e compara a definição deste `CHECK` com a
  -- constante nos **dois** sentidos: as duas listas não podem divergir (padrão de dados e migrações).
  CONSTRAINT ck_texto_da_escola_marcador CHECK (marcador IN (
    'ESCOLA',
    'ENDEREÇO',
    'COMO CHEGAR / PORTARIA',
    'INFORMAÇÃO DE ESTACIONAMENTO',
    'INFORMAÇÃO DE ESTACIONAMENTO E ACESSO',
    'DURAÇÃO',
    'ORIENTAÇÃO DE VESTIMENTA PARA A PRIMEIRA AULA',
    'SUGESTÃO DE ATIVIDADE',
    'DIFERENCIAL',
    'DIFERENCIAL DA ESCOLA',
    'FORMAS DE PAGAMENTO',
    'FAIXA DE PREÇO'
  ))
);

-- +goose Down
-- Só a tabela: as linhas vão com ela, e o playbook e o seu conteúdo são da `0009`/`0010`/`0012`.
DROP TABLE texto_da_escola;
