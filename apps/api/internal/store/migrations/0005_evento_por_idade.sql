-- +goose Up
-- A limpeza dos eventos por idade apaga por `created_at`: sem índice, o `delete` da varredura
-- varreria a tabela inteira a cada rodada. A chave primária é por `id`, e não serve ao corte por
-- tempo.
CREATE INDEX evento_created_at_idx ON evento (created_at);

-- +goose Down
DROP INDEX evento_created_at_idx;
