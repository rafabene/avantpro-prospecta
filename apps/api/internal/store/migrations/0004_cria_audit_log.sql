-- +goose Up
-- Auditoria: só cresce. O gatilho abaixo é o que garante isso no banco — código com bug
-- não apaga prova, e um teste prova o bloqueio.
CREATE TABLE audit_log (
  id         uuid PRIMARY KEY,
  -- A ADR-018 diz que usuário é desativado, nunca apagado, porque o autor precisa
  -- continuar resolvível. RESTRICT transforma isso em regra do banco. Nulo só na falha de
  -- login, quando não há ator.
  actor_id   uuid REFERENCES app_user (id) ON DELETE RESTRICT,
  action     text NOT NULL,
  -- Alvo é id, chave ou hash — nunca PII em claro (ADR-019).
  target     text NOT NULL DEFAULT '',
  reason     text NOT NULL DEFAULT '',
  request_id text NOT NULL DEFAULT '',
  created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX idx_audit_log_created_at ON audit_log (created_at);
CREATE INDEX idx_audit_log_actor_id ON audit_log (actor_id);

-- Append-only: UPDATE e DELETE falham. A única porta é a rotina de retenção da ADR-019
-- (5 anos), que liga a flag na própria transação — explícito no código, impossível por
-- acidente.
-- +goose StatementBegin
CREATE FUNCTION audit_log_append_only() RETURNS trigger AS $$
BEGIN
  IF current_setting('app.audit_purge', true) = 'on' THEN
    RETURN OLD;
  END IF;
  RAISE EXCEPTION 'audit_log é append-only: % bloqueado', TG_OP;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

CREATE TRIGGER trg_audit_log_append_only
  BEFORE UPDATE OR DELETE ON audit_log
  FOR EACH ROW EXECUTE FUNCTION audit_log_append_only();

-- +goose Down
DROP TRIGGER trg_audit_log_append_only ON audit_log;
DROP FUNCTION audit_log_append_only();
DROP TABLE audit_log;
