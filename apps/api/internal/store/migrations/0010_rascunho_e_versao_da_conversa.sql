-- +goose Up
-- Rascunho, publicação e conversa presa à versão (ADR-008, regra 2; #96). A 0009 entregou o
-- playbook como versões publicadas e a sua estrutura de conteúdo; esta migração acrescenta o
-- estado que faltava: "editar cria rascunho; publicar incrementa `version`".
--
-- Como o rascunho convive com o `version integer NOT NULL UNIQUE` da 0009: `version` deixa de ser
-- obrigatória e passa a ser **nula no rascunho**. O rascunho é a próxima versão ainda **sem
-- número** — o número nasce na publicação, não na edição, porque um rascunho não é um instantâneo:
-- é trabalho em andamento. As versões publicadas seguem com número (único e imutável).
--
-- "No máximo um rascunho" precisa de um índice novo: o `uniq_playbook_version` da 0009 não o
-- garante, porque no PostgreSQL um nulo não colide com outro nulo — sem o parcial, caberiam
-- infinitos rascunhos. O índice abaixo é sobre a constante `true`, filtrado por `version IS NULL`:
-- todas as linhas indexadas têm o mesmo valor, então a segunda colide.
ALTER TABLE playbook ALTER COLUMN version DROP NOT NULL;

CREATE UNIQUE INDEX uniq_playbook_rascunho ON playbook ((true)) WHERE version IS NULL;

-- A conversa guarda a versão em que começou e termina nela (ADR-008, regra 2): a FK aponta para o
-- instantâneo imutável, e publicar uma versão nova não move a conversa que já começou — ela lê a
-- versão dela até o fim. Fica nula no histórico anterior ao playbook e em quem não passa pelo
-- roteiro; a FK é indexada, como o padrão manda, e sem `ON DELETE`: a versão publicada permanece.
ALTER TABLE conversa ADD COLUMN playbook_id uuid REFERENCES playbook (id);

CREATE INDEX idx_conversa_playbook ON conversa (playbook_id);

-- +goose Down
-- A volta desfaz o vínculo da conversa e o rascunho. Sem o conceito de rascunho não há versão sem
-- número: os rascunhos — trabalho editado e ainda **não publicado** — são descartados antes de
-- `version` voltar a ser obrigatória, porque nenhum deles pode satisfazer o `NOT NULL`. O que
-- estava publicado permanece, que é o que a conversa lia.
DROP INDEX idx_conversa_playbook;
ALTER TABLE conversa DROP COLUMN playbook_id;

DROP INDEX uniq_playbook_rascunho;
DELETE FROM playbook WHERE version IS NULL;
ALTER TABLE playbook ALTER COLUMN version SET NOT NULL;
