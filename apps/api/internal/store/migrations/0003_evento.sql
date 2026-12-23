-- +goose Up
-- O que a inbox precisa saber em tempo real (ADR-006): só o tipo e a conversa, e o cliente busca
-- o resto. O `id` crescente é o `Last-Event-ID` do SSE: a reconexão pede o que veio depois do
-- último visto. A ordem dos ids é a ordem dos commits, porque quem grava evento serializa por um
-- advisory lock até o commit.
CREATE TABLE evento (
  id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  tipo        text NOT NULL
    CHECK (tipo IN ('conversa.mensagem', 'conversa.posse', 'conversa.encerrada')),
  conversa_id uuid NOT NULL REFERENCES conversa (id) ON DELETE CASCADE,
  created_at  timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE evento;
