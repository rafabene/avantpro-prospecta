-- +goose Up
-- A posse da conversa na inbox (ADR-005): um dono por vez, que a mantém com o heartbeat da tela
-- aberta. Sem heartbeat até `posse_expira_em`, a varredura devolve a conversa à fila.
ALTER TABLE conversa
  ADD COLUMN dono_id uuid REFERENCES app_user (id) ON DELETE RESTRICT,
  ADD COLUMN posse_expira_em timestamptz;

-- Dono e prazo andam juntos: posse sem prazo nunca expira, e prazo sem dono não é de ninguém.
-- E só a conversa humana tem dono — a respondida pelo app é humana **sem** dono na inbox.
ALTER TABLE conversa
  ADD CONSTRAINT ck_conversa_posse_com_prazo CHECK ((dono_id IS NULL) = (posse_expira_em IS NULL)),
  ADD CONSTRAINT ck_conversa_dono_so_humano CHECK (dono_id IS NULL OR estado = 'humano');

-- O que a varredura procura: só as posses, e pela ordem do vencimento.
CREATE INDEX idx_conversa_posse_expira_em ON conversa (posse_expira_em) WHERE dono_id IS NOT NULL;

-- +goose Down
DROP INDEX idx_conversa_posse_expira_em;
ALTER TABLE conversa
  DROP CONSTRAINT ck_conversa_dono_so_humano,
  DROP CONSTRAINT ck_conversa_posse_com_prazo,
  DROP COLUMN posse_expira_em,
  DROP COLUMN dono_id;
