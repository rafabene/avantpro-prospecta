-- +goose Up
-- O envio de template guarda qual template saiu e a categoria dele: é a categoria que decide o
-- custo (ADR-001). A categoria fica como o canal informa (`MARKETING`, `UTILITY`...), que é fato
-- do provedor; o `corpo` é o texto aprovado, com as variáveis preenchidas.
ALTER TABLE mensagem
  ADD COLUMN template_nome      text,
  ADD COLUMN template_categoria text,
  ADD CONSTRAINT ck_mensagem_template_completo
    CHECK ((template_nome IS NULL) = (template_categoria IS NULL)),
  -- Template é só o nosso envio: a entrada e o eco do app não o têm.
  ADD CONSTRAINT ck_mensagem_template_so_no_envio
    CHECK (template_nome IS NULL OR origem IS NOT DISTINCT FROM 'api');

-- +goose Down
ALTER TABLE mensagem
  DROP CONSTRAINT ck_mensagem_template_so_no_envio,
  DROP CONSTRAINT ck_mensagem_template_completo,
  DROP COLUMN template_categoria,
  DROP COLUMN template_nome;
