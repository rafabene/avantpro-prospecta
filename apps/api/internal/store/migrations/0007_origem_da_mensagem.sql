-- +goose Up
-- `origem` diz por onde saiu a mensagem que saiu do nosso lado: `app` (o atendente, pelo WhatsApp
-- Business app) ou `api` (nós, pela porta de envio). É o que separa o eco humano do nosso próprio
-- envio — e é a **origem**, e não a direção, que decide a posse da conversa (ADR-005): só o app é
-- gente respondendo.
ALTER TABLE mensagem ADD COLUMN origem text;

-- Origem é de quem saiu, e só de quem saiu: mensagem de entrada não tem origem, e saída sem
-- origem ficaria ambígua.
ALTER TABLE mensagem ADD CONSTRAINT ck_mensagem_origem
  CHECK ((direcao = 'saida' AND origem IN ('app', 'api'))
      OR (direcao = 'entrada' AND origem IS NULL));

-- +goose Down
ALTER TABLE mensagem DROP CONSTRAINT ck_mensagem_origem;
ALTER TABLE mensagem DROP COLUMN origem;
