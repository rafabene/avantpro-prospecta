-- +goose Up
-- O evento de auditoria no tempo real (#209): a trilha é leitura do admin, e é ela que ele quer
-- ver viva na tela. O tipo novo não tem conversa — quem lê a trilha recarrega a lista —, então o
-- `conversa_id` passa a aceitar nulo; nulo é "este evento não é de uma conversa".
ALTER TABLE evento DROP CONSTRAINT evento_tipo_check;
ALTER TABLE evento ADD CONSTRAINT evento_tipo_check
  CHECK (tipo IN ('conversa.mensagem', 'conversa.posse', 'conversa.encerrada', 'auditoria.registro'));
ALTER TABLE evento ALTER COLUMN conversa_id DROP NOT NULL;

-- +goose Down
DELETE FROM evento WHERE tipo = 'auditoria.registro';
ALTER TABLE evento ALTER COLUMN conversa_id SET NOT NULL;
ALTER TABLE evento DROP CONSTRAINT evento_tipo_check;
ALTER TABLE evento ADD CONSTRAINT evento_tipo_check
  CHECK (tipo IN ('conversa.mensagem', 'conversa.posse', 'conversa.encerrada'));
