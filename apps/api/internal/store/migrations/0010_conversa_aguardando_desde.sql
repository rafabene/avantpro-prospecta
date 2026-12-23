-- +goose Up
-- Sem bot na v0.1, a conversa nasce na fila (ADR-005), e a fila precisa saber desde quando cada
-- uma espera: é o que a ordena por tempo de espera e alimenta o SLA.
ALTER TABLE conversa ADD COLUMN aguardando_desde timestamptz;

-- O que nasceu em `bot` antes desta migração não tem quem atenda: vai para a fila, esperando desde
-- a primeira mensagem do contato (ou desde a abertura, quando ele ainda não escreveu).
UPDATE conversa c
SET estado = 'aguardando_humano',
    aguardando_desde = coalesce(
      (SELECT min(m.ocorrida_em) FROM mensagem m WHERE m.conversa_id = c.id AND m.direcao = 'entrada'),
      c.created_at),
    updated_at = now()
WHERE estado = 'bot';

-- O estado inicial é decisão da ingestão, num ponto só: um default no banco seria um segundo
-- lugar para a F1.4 esquecer quando o bot voltar a atender primeiro.
ALTER TABLE conversa ALTER COLUMN estado DROP DEFAULT;

-- Conversa na fila sem início de espera ficaria fora da ordem e do SLA.
ALTER TABLE conversa ADD CONSTRAINT ck_conversa_aguardando_desde
  CHECK (estado <> 'aguardando_humano' OR aguardando_desde IS NOT NULL);

-- +goose Down
-- As conversas que o `up` levou para a fila ficam lá: não há como saber quais eram `bot`.
ALTER TABLE conversa DROP CONSTRAINT ck_conversa_aguardando_desde;
ALTER TABLE conversa ALTER COLUMN estado SET DEFAULT 'bot';
ALTER TABLE conversa DROP COLUMN aguardando_desde;
