-- +goose Up
-- O envio pela inbox (ADR-005): o canal aceita a mensagem com o id interno dele, e o `wamid` só
-- chega com a primeira entrega. Por isso o `wamid` passa a poder faltar — só no envio nosso; a
-- entrada e o eco do app sempre chegam com ele. `IS NOT DISTINCT FROM` porque a entrada tem
-- origem nula, e o CHECK que dá nulo passa.
ALTER TABLE mensagem ALTER COLUMN wamid DROP NOT NULL;
ALTER TABLE mensagem ADD CONSTRAINT ck_mensagem_wamid_so_falta_no_envio
  CHECK (wamid IS NOT NULL OR origem IS NOT DISTINCT FROM 'api');

-- `provedor_id` é o id que o canal devolve no aceite: é por ele que a entrega casa com a
-- mensagem antes de o `wamid` existir.
ALTER TABLE mensagem ADD COLUMN provedor_id text;
ALTER TABLE mensagem ADD CONSTRAINT uniq_mensagem_provedor_id UNIQUE (provedor_id);

-- Quem da equipe enviou. A entrada, o eco do app e o bot não têm autor.
ALTER TABLE mensagem ADD COLUMN autor_id uuid REFERENCES app_user (id) ON DELETE RESTRICT;

-- A chave de idempotência do cliente, por conversa, e o resumo do texto pedido: a repetição com
-- a mesma chave devolve a mesma mensagem, e com outro texto é conflito.
ALTER TABLE mensagem ADD COLUMN chave_idempotencia text;
ALTER TABLE mensagem ADD COLUMN pedido_sha256 text;
ALTER TABLE mensagem ADD CONSTRAINT uniq_mensagem_chave_idempotencia UNIQUE (conversa_id, chave_idempotencia);
ALTER TABLE mensagem ADD CONSTRAINT ck_mensagem_chave_com_pedido
  CHECK ((chave_idempotencia IS NULL) = (pedido_sha256 IS NULL));

-- +goose Down
ALTER TABLE mensagem DROP CONSTRAINT ck_mensagem_chave_com_pedido;
ALTER TABLE mensagem DROP CONSTRAINT uniq_mensagem_chave_idempotencia;
ALTER TABLE mensagem DROP COLUMN pedido_sha256;
ALTER TABLE mensagem DROP COLUMN chave_idempotencia;
ALTER TABLE mensagem DROP COLUMN autor_id;
ALTER TABLE mensagem DROP CONSTRAINT uniq_mensagem_provedor_id;
ALTER TABLE mensagem DROP COLUMN provedor_id;
ALTER TABLE mensagem DROP CONSTRAINT ck_mensagem_wamid_so_falta_no_envio;
-- O envio que ainda espera o `wamid` não cabe na coluna obrigatória.
DELETE FROM mensagem WHERE wamid IS NULL;
ALTER TABLE mensagem ALTER COLUMN wamid SET NOT NULL;
