-- +goose Up
-- `user` é palavra reservada no PostgreSQL; o nome `app_user` evita quoting em toda query.
CREATE TABLE app_user (
  id            uuid PRIMARY KEY,
  email         text NOT NULL,
  password_hash text NOT NULL,
  role          text NOT NULL,
  active        boolean NOT NULL DEFAULT true,
  created_at    timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT uniq_app_user_email UNIQUE (email),
  CONSTRAINT ck_app_user_role CHECK (role IN ('admin', 'atendente', 'professora'))
);

CREATE TABLE session (
  id           uuid PRIMARY KEY,
  user_id      uuid NOT NULL REFERENCES app_user (id) ON DELETE CASCADE,
  token_hash   text NOT NULL,
  created_at   timestamptz NOT NULL DEFAULT now(),
  last_seen_at timestamptz NOT NULL DEFAULT now(),
  expires_at   timestamptz NOT NULL,
  CONSTRAINT uniq_session_token_hash UNIQUE (token_hash)
);

CREATE INDEX idx_session_user_id ON session (user_id);

-- +goose Down
DROP TABLE session;
DROP TABLE app_user;
