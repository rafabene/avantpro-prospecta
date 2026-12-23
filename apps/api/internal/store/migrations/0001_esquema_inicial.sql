-- +goose Up
-- O esquema do produto até o primeiro release, numa migração só. As anteriores foram unificadas
-- antes de existir banco fora das máquinas de desenvolvimento; daqui em diante, toda mudança é
-- migração nova (padrão `dados-e-migracoes.md`).

-- `user` é palavra reservada no PostgreSQL; o nome `app_user` evita quoting em toda query.
CREATE TABLE app_user (
  id                   uuid PRIMARY KEY,
  email                text NOT NULL,
  password_hash        text NOT NULL,
  role                 text NOT NULL,
  active               boolean NOT NULL DEFAULT true,
  -- Troca obrigatória: usuário criado ou resetado com senha temporária precisa definir senha
  -- nova antes de usar o resto do sistema.
  must_change_password boolean NOT NULL DEFAULT false,
  -- Último acesso. A linha da sessão é apagada no logout e na troca de senha, então ela não
  -- responde "quando esta pessoa entrou pela última vez" — e a ADR-018 prevê esse dado.
  last_login_at        timestamptz,
  created_at           timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT uniq_app_user_email UNIQUE (email),
  CONSTRAINT ck_app_user_role CHECK (role IN ('admin', 'atendente', 'professora'))
);

CREATE TABLE session (
  id           uuid PRIMARY KEY,
  user_id      uuid NOT NULL REFERENCES app_user (id) ON DELETE CASCADE,
  token_hash   text NOT NULL,
  -- Hash do token de CSRF da sessão. Vazio significa "sem token válido": o sha256 de um token
  -- nunca é vazio.
  csrf_hash    text NOT NULL DEFAULT '',
  created_at   timestamptz NOT NULL DEFAULT now(),
  last_seen_at timestamptz NOT NULL DEFAULT now(),
  expires_at   timestamptz NOT NULL,
  CONSTRAINT uniq_session_token_hash UNIQUE (token_hash)
);

CREATE INDEX idx_session_user_id ON session (user_id);

-- Auditoria: só cresce. O gatilho abaixo é o que garante isso no banco — código com bug
-- não apaga prova, e um teste prova o bloqueio.
CREATE TABLE audit_log (
  id         uuid PRIMARY KEY,
  -- A ADR-018 diz que usuário é desativado, nunca apagado, porque o autor precisa
  -- continuar resolvível. RESTRICT transforma isso em regra do banco. Nulo só na falha de
  -- login, quando não há ator.
  actor_id   uuid REFERENCES app_user (id) ON DELETE RESTRICT,
  action     text NOT NULL,
  -- Alvo é id, chave ou hash — nunca PII em claro (ADR-019).
  target     text NOT NULL DEFAULT '',
  reason     text NOT NULL DEFAULT '',
  request_id text NOT NULL DEFAULT '',
  created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX idx_audit_log_created_at ON audit_log (created_at);
CREATE INDEX idx_audit_log_actor_id ON audit_log (actor_id);

-- Append-only: UPDATE e DELETE falham. A única porta é a rotina de retenção da ADR-019
-- (5 anos), que liga a flag na própria transação — explícito no código, impossível por
-- acidente.
-- +goose StatementBegin
CREATE FUNCTION audit_log_append_only() RETURNS trigger AS $$
BEGIN
  IF current_setting('app.audit_purge', true) = 'on' THEN
    RETURN OLD;
  END IF;
  RAISE EXCEPTION 'audit_log é append-only: % bloqueado', TG_OP;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

CREATE TRIGGER trg_audit_log_append_only
  BEFORE UPDATE OR DELETE ON audit_log
  FOR EACH ROW EXECUTE FUNCTION audit_log_append_only();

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
  -- Sem default: o estado inicial é decisão da ingestão, num ponto só. Um default no banco seria
  -- um segundo lugar para esquecer quando o bot voltar a atender primeiro.
  estado                      text NOT NULL,
  -- Desde quando a conversa espera na fila (ADR-005): é o que a ordena e alimenta o SLA.
  aguardando_desde            timestamptz,
  -- A posse na inbox (ADR-005): um dono por vez, que a mantém com o heartbeat da tela aberta.
  -- Sem heartbeat até `posse_expira_em`, a varredura devolve a conversa à fila.
  dono_id                     uuid REFERENCES app_user (id) ON DELETE RESTRICT,
  posse_expira_em             timestamptz,
  -- É o que responde "a janela está aberta?" quando o provedor não responde (ADR-017, regra 5).
  ultima_mensagem_recebida_em timestamptz,
  created_at                  timestamptz NOT NULL DEFAULT now(),
  updated_at                  timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT ck_conversa_estado CHECK (estado IN ('bot', 'aguardando_humano', 'humano', 'encerrada')),
  -- Conversa na fila sem início de espera ficaria fora da ordem e do SLA.
  CONSTRAINT ck_conversa_aguardando_desde CHECK (estado <> 'aguardando_humano' OR aguardando_desde IS NOT NULL),
  -- Dono e prazo andam juntos: posse sem prazo nunca expira, e prazo sem dono não é de ninguém.
  CONSTRAINT ck_conversa_posse_com_prazo CHECK ((dono_id IS NULL) = (posse_expira_em IS NULL)),
  -- Só a conversa humana tem dono — a respondida pelo app é humana **sem** dono na inbox.
  CONSTRAINT ck_conversa_dono_so_humano CHECK (dono_id IS NULL OR estado = 'humano')
);

-- Uma conversa **aberta** por contato: a encerrada fica no histórico, e a próxima mensagem abre
-- outra. Índice parcial porque o que é único é "só uma aberta", não o contato.
CREATE UNIQUE INDEX uniq_conversa_aberta_por_contato
  ON conversa (contato_id) WHERE estado <> 'encerrada';

-- O que a varredura da posse procura: só as posses, e pela ordem do vencimento.
CREATE INDEX idx_conversa_posse_expira_em ON conversa (posse_expira_em) WHERE dono_id IS NOT NULL;

CREATE TABLE mensagem (
  id                 uuid PRIMARY KEY,
  conversa_id        uuid NOT NULL REFERENCES conversa (id) ON DELETE CASCADE,
  -- O canal aceita o nosso envio com o id interno dele (`provedor_id`), e o `wamid` só chega com
  -- a primeira entrega: por isso ele pode faltar, mas só no envio nosso.
  wamid              text,
  provedor_id        text,
  direcao            text NOT NULL,
  -- Por onde saiu a mensagem que saiu do nosso lado: `app` (o atendente, pelo WhatsApp Business
  -- app) ou `api` (nós, pela porta de envio). É a **origem**, e não a direção, que decide a posse
  -- da conversa (ADR-005): só o app é gente respondendo.
  origem             text,
  -- Quem da equipe enviou. A entrada, o eco do app e o bot não têm autor.
  autor_id           uuid REFERENCES app_user (id) ON DELETE RESTRICT,
  tipo               text NOT NULL,
  -- Texto da mensagem, ou o rótulo do botão/linha escolhido quando o tipo é interativo.
  corpo              text,
  -- O `id` que **nós** mandamos no menu: é por ele que o fluxo continua (o rótulo é o que a
  -- pessoa viu, e `responde_wamid` diz qual menu foi respondido).
  escolha_id         text,
  responde_wamid     text,
  -- Mídia é nossa: os bytes são baixados depois, e o que fica aqui é o ponteiro e a conferência.
  midia_id           text,
  midia_tipo         text,
  midia_nome         text,
  midia_legenda      text,
  midia_sha256       text,
  status             text,
  -- A chave de idempotência do cliente, por conversa, e o resumo do texto pedido: a repetição com
  -- a mesma chave devolve a mesma mensagem, e com outro texto é conflito.
  chave_idempotencia text,
  pedido_sha256      text,
  -- Quando a mensagem aconteceu, no relógio de quem a mandou — não é o `created_at` da linha.
  ocorrida_em        timestamptz NOT NULL,
  -- Edição e exclusão (ADR-016): a edição troca o conteúdo pelo corrigido, e a exclusão tira o
  -- conteúdo e **deixa a linha**, porque o histórico mostra que houve.
  edited_at          timestamptz,
  deleted_at         timestamptz,
  created_at         timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT uniq_mensagem_wamid UNIQUE (wamid),
  CONSTRAINT uniq_mensagem_provedor_id UNIQUE (provedor_id),
  CONSTRAINT uniq_mensagem_chave_idempotencia UNIQUE (conversa_id, chave_idempotencia),
  CONSTRAINT ck_mensagem_direcao CHECK (direcao IN ('entrada', 'saida')),
  -- Origem é de quem saiu, e só de quem saiu: mensagem de entrada não tem origem, e saída sem
  -- origem ficaria ambígua.
  CONSTRAINT ck_mensagem_origem
    CHECK ((direcao = 'saida' AND origem IN ('app', 'api'))
        OR (direcao = 'entrada' AND origem IS NULL)),
  -- A entrada e o eco do app sempre chegam com `wamid`. `IS NOT DISTINCT FROM` porque a entrada
  -- tem origem nula, e o CHECK que dá nulo passa.
  CONSTRAINT ck_mensagem_wamid_so_falta_no_envio
    CHECK (wamid IS NOT NULL OR origem IS NOT DISTINCT FROM 'api'),
  CONSTRAINT ck_mensagem_chave_com_pedido
    CHECK ((chave_idempotencia IS NULL) = (pedido_sha256 IS NULL))
);

-- Serve a leitura da conversa em ordem de tempo, que é como a inbox mostra.
CREATE INDEX idx_mensagem_conversa_ocorrida ON mensagem (conversa_id, ocorrida_em);

-- A reação é sinal do usuário sobre a mensagem, e não mensagem nova (ADR-016). Uma por mensagem,
-- e `emoji` vazio quando ele a removeu — a linha fica, porque a remoção também é sinal.
CREATE TABLE reaction (
  id          uuid PRIMARY KEY,
  mensagem_id uuid NOT NULL REFERENCES mensagem (id) ON DELETE CASCADE,
  emoji       text,
  reacted_at  timestamptz NOT NULL,
  created_at  timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT uniq_reaction_mensagem UNIQUE (mensagem_id)
);

-- O que a gente sabe da conexão do canal: o `account_update` da Meta avisa quando ela cai e
-- quando volta, e é isso que o relatório do canal mostra (ADR-016). Uma linha só — o produto
-- fala por um número; quando houver dois, a chave do número entra aqui.
--
-- Tabela e colunas em inglês: o canal e a conexão são mecanismo, e não vocabulário de negócio
-- (glossário do mecanismo, ADR-021).
CREATE TABLE channel (
  singleton    boolean PRIMARY KEY DEFAULT true,
  state        text NOT NULL,
  event        text NOT NULL,
  reason       text,
  initiated_by text,
  occurred_at  timestamptz NOT NULL,
  updated_at   timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT ck_channel_singleton CHECK (singleton),
  CONSTRAINT ck_channel_state CHECK (state IN ('connected', 'disconnected'))
);

-- +goose Down
DROP TABLE channel;
DROP TABLE reaction;
DROP TABLE mensagem;
DROP TABLE conversa;
DROP TABLE contato;
DROP TRIGGER trg_audit_log_append_only ON audit_log;
DROP FUNCTION audit_log_append_only();
DROP TABLE audit_log;
DROP TABLE session;
DROP TABLE app_user;
