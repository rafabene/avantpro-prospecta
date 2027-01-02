-- +goose Up
-- De onde o lead veio, quem cuida dele e por onde ele passou (#109).

-- A origem e a campanha são gravadas pela captação (#111), na primeira mensagem. Nulo é "não se sabe":
-- o lead que já existia, e o que o atendente registra à mão.
ALTER TABLE lead
  ADD COLUMN origem   text,
  ADD COLUMN campanha text,
  -- Quem da equipe cuida do lead. Não é o `conversa.dono_id`, que é a posse da conversa e expira:
  -- este fica entre uma conversa e outra.
  ADD COLUMN dono_id  uuid REFERENCES app_user (id) ON DELETE RESTRICT,
  ADD CONSTRAINT ck_lead_origem CHECK (
    origem IS NULL OR origem IN ('anuncio', 'palavra_chave', 'qr', 'direto'));

CREATE INDEX idx_lead_dono_id ON lead (dono_id);

-- O histórico da etapa: uma linha por mudança, só de inclusão. A `lead.etapa` diz onde o lead está; esta
-- tabela diz quem o levou até lá e quando.
CREATE TABLE lead_etapa (
  id         uuid PRIMARY KEY,
  lead_id    uuid NOT NULL REFERENCES lead (id) ON DELETE CASCADE,
  -- Nula só na primeira linha: a criação do lead não sai de etapa nenhuma.
  de         text,
  para       text NOT NULL,
  -- `bot` é toda mudança automática, inclusive a de prazo; `usuario` é ato de alguém da equipe.
  autor      text NOT NULL,
  autor_id   uuid REFERENCES app_user (id) ON DELETE RESTRICT,
  created_at timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT ck_lead_etapa_de CHECK (de IS NULL OR de IN (
    'novo', 'qualificado', 'aula_agendada', 'compareceu', 'em_fechamento',
    'matriculado', 'aguardando_retorno', 'perdido')),
  CONSTRAINT ck_lead_etapa_para CHECK (para IN (
    'novo', 'qualificado', 'aula_agendada', 'compareceu', 'em_fechamento',
    'matriculado', 'aguardando_retorno', 'perdido')),
  CONSTRAINT ck_lead_etapa_autor CHECK (autor IN ('bot', 'usuario')),
  CONSTRAINT ck_lead_etapa_usuario_tem_id CHECK ((autor = 'usuario') = (autor_id IS NOT NULL)),
  -- A matrícula só muda por ação humana (ADR-010): dela sai o papel `aluno`, que cala o bot.
  CONSTRAINT ck_lead_etapa_matricula_humana CHECK (para <> 'matriculado' OR autor = 'usuario')
);

CREATE INDEX idx_lead_etapa_lead_id ON lead_etapa (lead_id, created_at);
CREATE INDEX idx_lead_etapa_autor_id ON lead_etapa (autor_id);

-- +goose Down
DROP TABLE lead_etapa;
ALTER TABLE lead
  DROP COLUMN dono_id,
  DROP COLUMN campanha,
  DROP COLUMN origem;
