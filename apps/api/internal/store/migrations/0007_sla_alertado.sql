-- +goose Up
-- O alerta de SLA estourado (F0.7): quando a conversa na fila cruza os 20 minutos de espera útil
-- (ADR-005), a varredura avisa uma vez. Esta coluna é o que garante "uma vez": fica nula até o
-- cruzamento e, marcada, tira a conversa do alcance da varredura.
--
-- Ela **não** é o que a inbox lê para destacar: o destaque é derivado no servidor com o EsperaUtil
-- (a mesma condição do #85), então ele sobrevive ao reload sem que a tela repita a regra do relógio
-- útil. A coluna é só o marcador de "já avisei".
--
-- Não volta a nulo: assumir e liberar não zeram a espera (ADR-005), então a conversa não volta a
-- "cruzar" — ela já está acima do SLA. Avisar de novo a cada ida e volta à fila seria o mesmo
-- ruído que o alerta existe para evitar.
ALTER TABLE conversa ADD COLUMN sla_alertado_em timestamptz;

-- A varredura procura só as conversas na fila e ainda não alertadas; o índice parcial mantém essa
-- busca pequena mesmo com a tabela crescendo, e a ordem por `aguardando_desde` casa com o corte
-- por tempo de espera.
CREATE INDEX idx_conversa_sla_alertado_em ON conversa (aguardando_desde)
  WHERE estado = 'aguardando_humano' AND sla_alertado_em IS NULL;

-- O alerta é um tipo de evento **persistido**, e o check da tabela é a lista dos que são: ele entra
-- junto. O `evento.recarregar` continua de fora — não é linha, é aviso do próprio stream.
ALTER TABLE evento DROP CONSTRAINT evento_tipo_check;
ALTER TABLE evento ADD CONSTRAINT evento_tipo_check
  CHECK (tipo IN ('conversa.mensagem', 'conversa.posse', 'conversa.encerrada', 'conversa.sla_estourando', 'auditoria.registro'));

-- +goose Down
ALTER TABLE evento DROP CONSTRAINT evento_tipo_check;
DELETE FROM evento WHERE tipo = 'conversa.sla_estourando';
ALTER TABLE evento ADD CONSTRAINT evento_tipo_check
  CHECK (tipo IN ('conversa.mensagem', 'conversa.posse', 'conversa.encerrada', 'auditoria.registro'));

DROP INDEX idx_conversa_sla_alertado_em;
ALTER TABLE conversa DROP COLUMN sla_alertado_em;
