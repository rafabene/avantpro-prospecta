-- +goose Up
-- O que a ingestão do canal grava: contato, conversa e mensagem. A entrega do provedor é
-- "ao menos uma vez", então o `unique` do `wamid` em `mensagem` é o que impede a entrega
-- repetida de virar segunda mensagem.

CREATE TABLE contato (
  id         uuid PRIMARY KEY,
  telefone   text,
  bsuid      text,
  nome       text NOT NULL DEFAULT '',
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  -- Identidade: telefone em E.164 quando o número é conhecido, BSUID quando o WhatsApp o
  -- esconde (ADR-002). Contato sem nenhum dos dois não é contato.
  CONSTRAINT ck_contato_identidade CHECK (telefone IS NOT NULL OR bsuid IS NOT NULL),
  -- `unique` com NULL: um contato só por telefone, um só por BSUID, e os dois nulos em linhas
  -- diferentes não colidem.
  CONSTRAINT uniq_contato_telefone UNIQUE (telefone),
  CONSTRAINT uniq_contato_bsuid UNIQUE (bsuid)
);

CREATE TABLE conversa (
  id                          uuid PRIMARY KEY,
  contato_id                  uuid NOT NULL REFERENCES contato (id) ON DELETE CASCADE,
  estado                      text NOT NULL DEFAULT 'bot',
  -- É o que responde "a janela está aberta?" quando o provedor não responde (ADR-017, regra 5).
  ultima_mensagem_recebida_em timestamptz,
  created_at                  timestamptz NOT NULL DEFAULT now(),
  updated_at                  timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT ck_conversa_estado CHECK (estado IN ('bot', 'aguardando_humano', 'humano', 'encerrada'))
);

-- Uma conversa **aberta** por contato: a encerrada fica no histórico, e a próxima mensagem abre
-- outra. Índice parcial porque o que é único é "só uma aberta", não o contato.
CREATE UNIQUE INDEX uniq_conversa_aberta_por_contato
  ON conversa (contato_id) WHERE estado <> 'encerrada';

CREATE TABLE mensagem (
  id             uuid PRIMARY KEY,
  conversa_id    uuid NOT NULL REFERENCES conversa (id) ON DELETE CASCADE,
  wamid          text NOT NULL,
  direcao        text NOT NULL,
  tipo           text NOT NULL,
  -- Texto da mensagem, ou o rótulo do botão/linha escolhido quando o tipo é interativo.
  corpo          text,
  -- O `id` que **nós** mandamos no menu: é por ele que o fluxo continua (o rótulo é o que a
  -- pessoa viu, e `responde_wamid` diz qual menu foi respondido).
  escolha_id     text,
  responde_wamid text,
  -- Mídia é nossa: os bytes são baixados depois, e o que fica aqui é o ponteiro e a conferência.
  midia_id       text,
  midia_tipo     text,
  midia_nome     text,
  midia_legenda  text,
  midia_sha256   text,
  status         text,
  -- Quando a mensagem aconteceu, no relógio de quem a mandou — não é o `created_at` da linha.
  ocorrida_em    timestamptz NOT NULL,
  created_at     timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT uniq_mensagem_wamid UNIQUE (wamid),
  CONSTRAINT ck_mensagem_direcao CHECK (direcao IN ('entrada', 'saida'))
);

-- Serve a leitura da conversa em ordem de tempo, que é como a inbox mostra.
CREATE INDEX idx_mensagem_conversa_ocorrida ON mensagem (conversa_id, ocorrida_em);

-- +goose Down
DROP TABLE mensagem;
DROP TABLE conversa;
DROP TABLE contato;
