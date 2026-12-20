-- +goose Up
-- O que a gente sabe da conexão do canal: o `account_update` da Meta avisa quando ela cai e
-- quando volta, e e isso que o relatorio do canal mostra (ADR-016). Uma linha so — o produto
-- fala por um numero; quando houver dois, a chave do numero entra aqui.
--
-- Tabela e colunas em ingles: o canal e conexao sao mecanismo, e nao vocabulario de negocio
-- (glossario do mecanismo, ADR-021).
CREATE TABLE channel (
  singleton    boolean PRIMARY KEY DEFAULT true,
  state        text NOT NULL,
  event        text NOT NULL,
  reason       text,
  initiated_by text,
  occurred_at  timestamptz NOT NULL,
  updated_at   timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT ck_channel_singleton CHECK (singleton),
  CONSTRAINT ck_channel_state CHECK (state IN ('connected', 'disconnected'))
);

-- +goose Down
DROP TABLE channel;
