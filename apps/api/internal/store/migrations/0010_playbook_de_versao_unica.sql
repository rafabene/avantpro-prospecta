-- +goose Up
-- O playbook passa a ser de **versão única**, editado no lugar (ADR-024, que substitui a ADR-008).
-- A #95 entregou o playbook como **dado**, mas ainda como cadeia de versões; esta migração desfaz o
-- versionamento no que ele custava — o número, o rascunho e o publicar — e mantém o que ele decidiu
-- de durável: o roteiro é dado da escola, cada edição é um ato auditado, o fluxo é linear, a pergunta
-- declara o que espera e as invariantes moram no servidor.
--
-- Nada colapsa de verdade porque a #95 **não** semeia (o conteúdo é seed separado, #99) e nunca
-- houve banco fora das máquinas de desenvolvimento: a tabela chega vazia. Ainda assim a migração
-- deixa a tabela coerente se um banco de desenvolvimento tiver versões (o passo de colapso abaixo).

-- 1) O playbook deixa de ser versão. Sai o número — que era a identidade do instantâneo — e sai o
--    `unique` que o prendia; a linha que sobra é o playbook da escola.
--
--    Colapsa em uma linha antes de perder o número: fica a **maior** versão, a mais recente
--    publicada, e o conteúdo das demais sai pela cascata. Vazio (o caso real) não apaga nada —
--    `id <> null` não é verdade.
DELETE FROM playbook
WHERE id <> (SELECT id FROM playbook ORDER BY version DESC LIMIT 1);

ALTER TABLE playbook DROP CONSTRAINT uniq_playbook_version;
ALTER TABLE playbook DROP COLUMN version;

--    "No máximo uma linha" é regra do **banco**, não do código. Dos dois padrões da casa — o
--    `channel.singleton` da 0001 e o índice único da 0008/0009 —, este escolhe o **índice único
--    sobre uma constante**: `(true)` é a mesma chave para toda linha, então a segunda é recusada
--    pelo banco. Ao contrário do `singleton` booleano, ele **não toca a chave primária**: o
--    `id uuid` (v7) continua sendo o alvo das FKs de `pergunta`, `mensagem_playbook`,
--    `palavra_chave` e `numero_teste`, que seguiriam `uuid` de qualquer jeito — trocar a PK por
--    booleano obrigaria a levar o booleano até elas.
CREATE UNIQUE INDEX uniq_playbook_singleton ON playbook ((true));

-- 2) A pergunta **declara o que espera** (ADR-024, regra 5). `tipo_resposta` é `aberta` (texto
--    livre) ou `fechada`; `fonte_alternativas` diz **de onde vêm as alternativas** de uma fechada —
--    `lista_fixa`, que a escola edita e cujas linhas vivem em `opcao_pergunta`, ou um **derivado** do
--    sistema (`turmas` com vaga, `modalidades`, `objecoes`), que **não se copia**: quem manda na vaga
--    é a turma. A aberta não tem fonte (nula), e a fechada sempre tem uma — é o `CHECK` que junta os
--    dois em uma regra só.
--
--    A coluna nasce com default `aberta` para caber em linha já existente (que só pode ser de
--    desenvolvimento, semeadura é a #99); o default sai em seguida — o tipo é decisão da escola, e um
--    default silencioso esconderia a pergunta que ninguém classificou.
ALTER TABLE pergunta ADD COLUMN tipo_resposta text NOT NULL DEFAULT 'aberta';
ALTER TABLE pergunta ALTER COLUMN tipo_resposta DROP DEFAULT;
ALTER TABLE pergunta ADD COLUMN fonte_alternativas text;

ALTER TABLE pergunta
  ADD CONSTRAINT ck_pergunta_tipo_resposta CHECK (tipo_resposta IN ('aberta', 'fechada')),
  ADD CONSTRAINT ck_pergunta_fonte_alternativas CHECK (
    fonte_alternativas IS NULL
    OR fonte_alternativas IN ('lista_fixa', 'turmas', 'modalidades', 'objecoes')),
  -- A pergunta aberta não tem fonte; a fechada tem. É a metade da invariante estrutural que o
  -- `CHECK` enxerga; a outra — "aberta não tem alternativa" — é a FK composta da `opcao_pergunta`.
  ADD CONSTRAINT ck_pergunta_resposta CHECK (
    (tipo_resposta = 'aberta' AND fonte_alternativas IS NULL)
    OR (tipo_resposta = 'fechada' AND fonte_alternativas IS NOT NULL)),
  -- Alvo da FK composta da opção: `(id, fonte_alternativas)` precisa ser único para a Postgres
  -- aceitá-lo como referência. `id` já é PK; o par é o que prende a opção à fonte.
  ADD CONSTRAINT uniq_pergunta_id_fonte_alternativas UNIQUE (id, fonte_alternativas);

-- 3) A alternativa da pergunta fechada de **lista fixa** (ADR-024, regra 5). Cada linha tem dois
--    identificadores, e a distinção é o coração desta tabela:
--      * `id` (uuid) é a chave da **linha** — muda a cada substituição, e ninguém de fora o vê;
--      * `escolha_id` (text) é a chave do **fluxo**, o id que mandamos no menu e que volta em
--        `mensagem.escolha_id` (`0001`) — ele **vem do payload**, como o rótulo.
--    Separar os dois é o que faz uma edição que não toca na alternativa **não** quebrar quem está no
--    meio de uma qualificação: o `escolha_id` sobrevive à substituição, e é por ele que o motor casa
--    a escolha. O `rótulo` é o que a pessoa vê, e `ordem` é a posição na lista, como nas perguntas.
--
--    A fonte é **copiada** para cá (`fonte_alternativas`, presa à FK composta) de propósito: é o que
--    faz a invariante estrutural morar no banco. A FK `(pergunta_id, fonte_alternativas)` só acha a
--    pergunta se a fonte dela for exatamente `lista_fixa`; por isso
--      * alternativa de pergunta **aberta** (fonte nula) é recusada, e
--      * alternativa de pergunta **derivada** (turmas, modalidades, objeções) também —
--    é a mesma regra do ADR: o derivado não se copia, e só a lista fixa tem linhas.
CREATE TABLE opcao_pergunta (
  id                 uuid PRIMARY KEY,
  pergunta_id        uuid NOT NULL,
  -- A chave do fluxo, estável entre edições: o que vai para `mensagem.escolha_id`.
  escolha_id         text NOT NULL,
  -- Cópia da fonte da pergunta, para a FK composta. Sempre `lista_fixa` — o `CHECK` fecha a coluna
  -- em um valor só, e é ele que garante que o par procurado na `pergunta` exista apenas nesse caso.
  fonte_alternativas text NOT NULL DEFAULT 'lista_fixa',
  ordem              integer NOT NULL,
  rotulo             text NOT NULL,
  created_at         timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT ck_opcao_pergunta_ordem CHECK (ordem > 0),
  CONSTRAINT ck_opcao_pergunta_fonte CHECK (fonte_alternativas = 'lista_fixa'),
  -- Posição, rótulo e escolha são únicos dentro da pergunta: duas alternativas no mesmo lugar seriam
  -- ambiguidade no menu, dois rótulos iguais são a mesma escolha escrita duas vezes, e o `escolha_id`
  -- repetido não teria como o motor dizer qual foi escolhida.
  CONSTRAINT uniq_opcao_pergunta_ordem  UNIQUE (pergunta_id, ordem),
  CONSTRAINT uniq_opcao_pergunta_rotulo UNIQUE (pergunta_id, rotulo),
  CONSTRAINT uniq_opcao_pergunta_escolha UNIQUE (pergunta_id, escolha_id),
  -- A FK composta é a invariante: só existe alternativa para pergunta de lista fixa. A cascata leva
  -- a alternativa junto quando a pergunta sai (a edição substitui o conteúdo inteiro).
  CONSTRAINT fk_opcao_pergunta_lista_fixa FOREIGN KEY (pergunta_id, fonte_alternativas)
    REFERENCES pergunta (id, fonte_alternativas) ON DELETE CASCADE
);

-- +goose Down
-- O `down` restaura o estado da 0009 (o versionamento) exatamente, para o ciclo `up → down → up`
-- fechar. A alternativa sai primeiro: ela referencia `pergunta (id, fonte_alternativas)`, e a coluna
-- precisa existir até a última opção sair.
DROP TABLE opcao_pergunta;

ALTER TABLE pergunta DROP CONSTRAINT uniq_pergunta_id_fonte_alternativas;
ALTER TABLE pergunta DROP CONSTRAINT ck_pergunta_resposta;
ALTER TABLE pergunta DROP CONSTRAINT ck_pergunta_fonte_alternativas;
ALTER TABLE pergunta DROP CONSTRAINT ck_pergunta_tipo_resposta;
ALTER TABLE pergunta DROP COLUMN fonte_alternativas;
ALTER TABLE pergunta DROP COLUMN tipo_resposta;

DROP INDEX uniq_playbook_singleton;
-- A versão volta: a linha única vira a versão 1 (só pode haver uma). Vazio continua vazio.
ALTER TABLE playbook ADD COLUMN version integer;
UPDATE playbook SET version = 1;
ALTER TABLE playbook ALTER COLUMN version SET NOT NULL;
ALTER TABLE playbook ADD CONSTRAINT uniq_playbook_version UNIQUE (version);
