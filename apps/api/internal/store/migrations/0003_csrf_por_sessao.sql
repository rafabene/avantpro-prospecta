-- +goose Up
-- Hash do token de CSRF da sessão. Vazio significa "sem token válido" — o sha256 de um
-- token nunca é vazio, então a sessão antiga só precisa entrar de novo para ganhar o seu.
ALTER TABLE session ADD COLUMN csrf_hash text NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE session DROP COLUMN csrf_hash;
