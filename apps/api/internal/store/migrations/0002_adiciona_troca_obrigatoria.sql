-- +goose Up
-- Marca a troca obrigatoria: usuario criado ou resetado com senha temporaria precisa definir
-- senha nova antes de usar o resto do sistema. `false` nao mexe em quem ja existe.
ALTER TABLE app_user ADD COLUMN must_change_password boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE app_user DROP COLUMN must_change_password;
