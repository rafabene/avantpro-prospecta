-- +goose Up
-- Último acesso. A linha da sessão é apagada no logout e na troca de senha, então ela não
-- responde "quando esta pessoa entrou pela última vez" — e a ADR-018 prevê esse dado.
ALTER TABLE app_user ADD COLUMN last_login_at timestamptz;

-- +goose Down
ALTER TABLE app_user DROP COLUMN last_login_at;
