-- +goose Up
-- Edicao e exclusao de mensagem (ADR-016): a edicao troca o conteudo pelo corrigido, e a
-- exclusao tira o conteudo e **deixa a linha**, porque o historico mostra que houve.
ALTER TABLE mensagem ADD COLUMN edited_at  timestamptz;
ALTER TABLE mensagem ADD COLUMN deleted_at timestamptz;

-- A reacao e sinal do usuario sobre a mensagem, e nao mensagem nova (ADR-016). Uma por mensagem,
-- e `emoji` vazio quando ele a removeu — a linha fica, porque a remocao tambem e sinal.
CREATE TABLE reaction (
  id          uuid PRIMARY KEY,
  mensagem_id uuid NOT NULL REFERENCES mensagem (id) ON DELETE CASCADE,
  emoji       text,
  reacted_at  timestamptz NOT NULL,
  created_at  timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT uniq_reaction_mensagem UNIQUE (mensagem_id)
);

-- +goose Down
DROP TABLE reaction;
ALTER TABLE mensagem DROP COLUMN deleted_at;
ALTER TABLE mensagem DROP COLUMN edited_at;
