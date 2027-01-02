-- +goose Up
-- O esquema do produto até o primeiro release numa migração só — e, com ele, o **estado inicial** que o
-- produto entrega: o playbook da escola-piloto já semeado. Um banco novo sobe com o roteiro na tela, e
-- não com um formulário em branco, porque o seed vive aqui (o critério "banco novo sobe com o playbook").
--
-- As migrações anteriores foram unificadas **antes de existir banco fora das máquinas de
-- desenvolvimento**, como o padrão `dados-e-migracoes.md` prevê; o esquema e o dado resultantes são
-- idênticos aos da cadeia que esta migração substitui. Daqui em diante, toda mudança é migração nova.
--
-- Duas dívidas assumidas convivem aqui, e as duas já vinham declaradas: o **dado da escola no código**
-- (o roteiro, o horário, os textos da escola e o mapa — nome, endereço, duração, preço e pin —, que a
-- tela torna editáveis) e o **seed na migração**. Quem as paga é a tela do Playbook, que devolve o
-- roteiro à escola sem deploy. O dado do **piloto** no código é a exceção registrada — o `AGENTS.md`
-- pede placeholder, e o produto decidiu que o banco novo nasce com o que a escola-piloto já pratica.

-- `user` é palavra reservada no PostgreSQL; o nome `app_user` evita quoting em toda query.
CREATE TABLE app_user (
  id                   uuid PRIMARY KEY,
  email                text NOT NULL,
  password_hash        text NOT NULL,
  role                 text NOT NULL,
  active               boolean NOT NULL DEFAULT true,
  -- Troca obrigatória: usuário criado ou resetado com senha temporária precisa definir senha nova antes
  -- de usar o resto do sistema.
  must_change_password boolean NOT NULL DEFAULT false,
  -- Último acesso. A linha da sessão é apagada no logout e na troca de senha, então ela não responde
  -- "quando esta pessoa entrou pela última vez".
  last_login_at        timestamptz,
  created_at           timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT uniq_app_user_email UNIQUE (email),
  CONSTRAINT ck_app_user_role CHECK (role IN ('admin', 'atendente', 'professora'))
);

CREATE TABLE session (
  id           uuid PRIMARY KEY,
  user_id      uuid NOT NULL REFERENCES app_user (id) ON DELETE CASCADE,
  token_hash   text NOT NULL,
  -- Hash do token de CSRF da sessão. Vazio significa "sem token válido": o sha256 de um token nunca é
  -- vazio.
  csrf_hash    text NOT NULL DEFAULT '',
  created_at   timestamptz NOT NULL DEFAULT now(),
  last_seen_at timestamptz NOT NULL DEFAULT now(),
  expires_at   timestamptz NOT NULL,
  CONSTRAINT uniq_session_token_hash UNIQUE (token_hash)
);

CREATE INDEX idx_session_user_id ON session (user_id);

-- Auditoria: só cresce. O gatilho abaixo é o que garante isso no banco — código com bug não apaga prova.
CREATE TABLE audit_log (
  id         uuid PRIMARY KEY,
  -- Usuário é desativado, nunca apagado, porque o autor precisa continuar resolvível: RESTRICT
  -- transforma isso em regra do banco. Nulo só na falha de login, quando não há ator.
  actor_id   uuid REFERENCES app_user (id) ON DELETE RESTRICT,
  action     text NOT NULL,
  -- Alvo é id, chave ou hash — nunca PII em claro.
  target     text NOT NULL DEFAULT '',
  reason     text NOT NULL DEFAULT '',
  request_id text NOT NULL DEFAULT '',
  created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX idx_audit_log_created_at ON audit_log (created_at);
CREATE INDEX idx_audit_log_actor_id ON audit_log (actor_id);

-- Append-only: UPDATE e DELETE falham. A única porta é a rotina de retenção, que liga a flag na própria
-- transação — explícito no código, impossível por acidente.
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

-- O que a ingestão do canal grava: contato, conversa e mensagem. A entrega do provedor é "ao menos uma
-- vez", então o `unique` do `wamid` em `mensagem` é o que impede a entrega repetida de virar segunda
-- mensagem.
CREATE TABLE contato (
  id         uuid PRIMARY KEY,
  telefone   text,
  bsuid      text,
  nome       text NOT NULL DEFAULT '',
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  -- Identidade: telefone em E.164 quando o número é conhecido, BSUID quando o WhatsApp o esconde.
  -- Contato sem nenhum dos dois não é contato.
  CONSTRAINT ck_contato_identidade CHECK (telefone IS NOT NULL OR bsuid IS NOT NULL),
  -- `unique` com NULL: um contato só por telefone, um só por BSUID, e os dois nulos em linhas
  -- diferentes não colidem.
  CONSTRAINT uniq_contato_telefone UNIQUE (telefone),
  CONSTRAINT uniq_contato_bsuid UNIQUE (bsuid)
);

CREATE TABLE conversa (
  id                          uuid PRIMARY KEY,
  contato_id                  uuid NOT NULL REFERENCES contato (id) ON DELETE CASCADE,
  -- Sem default: o estado inicial é decisão da ingestão, num ponto só.
  estado                      text NOT NULL,
  -- Desde quando a conversa espera na fila: é o que a ordena e alimenta o SLA.
  aguardando_desde            timestamptz,
  -- A posse na inbox: um dono por vez, que a mantém com o heartbeat da tela aberta. Sem heartbeat até
  -- `posse_expira_em`, a varredura devolve a conversa à fila.
  dono_id                     uuid REFERENCES app_user (id) ON DELETE RESTRICT,
  posse_expira_em             timestamptz,
  -- É o que responde "a janela está aberta?" quando o provedor não responde.
  ultima_mensagem_recebida_em timestamptz,
  created_at                  timestamptz NOT NULL DEFAULT now(),
  updated_at                  timestamptz NOT NULL DEFAULT now(),
  -- O alerta de SLA estourado é "uma vez": fica nulo até o cruzamento e, marcado, tira a conversa do
  -- alcance da varredura. Não é o que a inbox lê para destacar (esse é derivado no servidor).
  sla_alertado_em             timestamptz,
  CONSTRAINT ck_conversa_estado CHECK (estado IN ('bot', 'aguardando_humano', 'humano', 'encerrada')),
  -- Conversa na fila sem início de espera ficaria fora da ordem e do SLA.
  CONSTRAINT ck_conversa_aguardando_desde CHECK (estado <> 'aguardando_humano' OR aguardando_desde IS NOT NULL),
  -- Dono e prazo andam juntos: posse sem prazo nunca expira, e prazo sem dono não é de ninguém.
  CONSTRAINT ck_conversa_posse_com_prazo CHECK ((dono_id IS NULL) = (posse_expira_em IS NULL)),
  -- Só a conversa humana tem dono — a respondida pelo app é humana sem dono na inbox.
  CONSTRAINT ck_conversa_dono_so_humano CHECK (dono_id IS NULL OR estado = 'humano')
);

-- Uma conversa aberta por contato: a encerrada fica no histórico, e a próxima mensagem abre outra.
-- Índice parcial porque o que é único é "só uma aberta", não o contato.
CREATE UNIQUE INDEX uniq_conversa_aberta_por_contato
  ON conversa (contato_id) WHERE estado <> 'encerrada';

-- O que a varredura da posse procura: só as posses, e pela ordem do vencimento.
CREATE INDEX idx_conversa_posse_expira_em ON conversa (posse_expira_em) WHERE dono_id IS NOT NULL;

-- A varredura do SLA procura só as conversas na fila e ainda não alertadas.
CREATE INDEX idx_conversa_sla_alertado_em ON conversa (aguardando_desde)
  WHERE estado = 'aguardando_humano' AND sla_alertado_em IS NULL;

CREATE TABLE mensagem (
  id                 uuid PRIMARY KEY,
  conversa_id        uuid NOT NULL REFERENCES conversa (id) ON DELETE CASCADE,
  -- O canal aceita o nosso envio com o id interno dele (`provedor_id`), e o `wamid` só chega com a
  -- primeira entrega: por isso ele pode faltar, mas só no envio nosso.
  wamid              text,
  provedor_id        text,
  direcao            text NOT NULL,
  -- Por onde saiu a mensagem que saiu do nosso lado: `app` (o atendente) ou `api` (nós). É a origem, e
  -- não a direção, que decide a posse da conversa: só o app é gente respondendo.
  origem             text,
  -- Quem da equipe enviou. A entrada, o eco do app e o bot não têm autor.
  autor_id           uuid REFERENCES app_user (id) ON DELETE RESTRICT,
  tipo               text NOT NULL,
  -- Texto da mensagem, ou o rótulo do botão/linha escolhido quando o tipo é interativo.
  corpo              text,
  -- O id que nós mandamos no menu: é por ele que o fluxo continua.
  escolha_id         text,
  responde_wamid     text,
  -- Mídia é nossa: os bytes são baixados depois, e o que fica aqui é o ponteiro e a conferência.
  midia_id           text,
  midia_tipo         text,
  midia_nome         text,
  midia_legenda      text,
  midia_sha256       text,
  status             text,
  -- A chave de idempotência do cliente, por conversa, e o resumo do texto pedido: a repetição com a
  -- mesma chave devolve a mesma mensagem, e com outro texto é conflito.
  chave_idempotencia text,
  pedido_sha256      text,
  -- Quando a mensagem aconteceu, no relógio de quem a mandou — não é o `created_at` da linha.
  ocorrida_em        timestamptz NOT NULL,
  -- Edição e exclusão: a edição troca o conteúdo pelo corrigido, e a exclusão tira o conteúdo e deixa a
  -- linha, porque o histórico mostra que houve.
  edited_at          timestamptz,
  deleted_at         timestamptz,
  created_at         timestamptz NOT NULL DEFAULT now(),
  -- O envio de template guarda qual template saiu e a categoria dele: é a categoria que decide o custo.
  -- A categoria fica como o canal informa (`MARKETING`, `UTILITY`...), que é fato do provedor.
  template_nome      text,
  template_categoria text,
  CONSTRAINT uniq_mensagem_wamid UNIQUE (wamid),
  CONSTRAINT uniq_mensagem_provedor_id UNIQUE (provedor_id),
  CONSTRAINT uniq_mensagem_chave_idempotencia UNIQUE (conversa_id, chave_idempotencia),
  CONSTRAINT ck_mensagem_direcao CHECK (direcao IN ('entrada', 'saida')),
  -- Origem é de quem saiu, e só de quem saiu: entrada não tem origem, e saída sem origem ficaria
  -- ambígua.
  CONSTRAINT ck_mensagem_origem
    CHECK ((direcao = 'saida' AND origem IN ('app', 'api'))
        OR (direcao = 'entrada' AND origem IS NULL)),
  -- A entrada e o eco do app sempre chegam com `wamid`. `IS NOT DISTINCT FROM` porque a entrada tem
  -- origem nula, e o CHECK que dá nulo passa.
  CONSTRAINT ck_mensagem_wamid_so_falta_no_envio
    CHECK (wamid IS NOT NULL OR origem IS NOT DISTINCT FROM 'api'),
  CONSTRAINT ck_mensagem_chave_com_pedido
    CHECK ((chave_idempotencia IS NULL) = (pedido_sha256 IS NULL)),
  CONSTRAINT ck_mensagem_template_completo
    CHECK ((template_nome IS NULL) = (template_categoria IS NULL)),
  -- Template é só o nosso envio: a entrada e o eco do app não o têm.
  CONSTRAINT ck_mensagem_template_so_no_envio
    CHECK (template_nome IS NULL OR origem IS NOT DISTINCT FROM 'api')
);

-- Serve a leitura da conversa em ordem de tempo, que é como a inbox mostra.
CREATE INDEX idx_mensagem_conversa_ocorrida ON mensagem (conversa_id, ocorrida_em);

-- A reação é sinal do usuário sobre a mensagem, e não mensagem nova. Uma por mensagem, e `emoji` vazio
-- quando ele a removeu — a linha fica, porque a remoção também é sinal.
CREATE TABLE reaction (
  id          uuid PRIMARY KEY,
  mensagem_id uuid NOT NULL REFERENCES mensagem (id) ON DELETE CASCADE,
  emoji       text,
  reacted_at  timestamptz NOT NULL,
  created_at  timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT uniq_reaction_mensagem UNIQUE (mensagem_id)
);

-- O que a gente sabe da conexão do canal: o `account_update` da Meta avisa quando ela cai e quando
-- volta. Uma linha só — o produto fala por um número. Tabela e colunas em inglês: o canal e a conexão
-- são mecanismo, e não vocabulário de negócio.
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

-- O que a inbox precisa saber em tempo real: só o tipo e a conversa, e o cliente busca o resto. O `id`
-- crescente é o `Last-Event-ID` do SSE: a reconexão pede o que veio depois do último visto. O tipo
-- inclui o evento de auditoria e o alerta de SLA, que **não** são de uma conversa — daí o `conversa_id`
-- aceitar nulo.
CREATE TABLE evento (
  id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  tipo        text NOT NULL,
  conversa_id uuid REFERENCES conversa (id) ON DELETE CASCADE,
  created_at  timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT evento_tipo_check CHECK (tipo IN (
    'conversa.mensagem', 'conversa.posse', 'conversa.encerrada', 'conversa.sla_estourando', 'auditoria.registro'))
);

-- A limpeza dos eventos apaga por `created_at`: sem índice, o `delete` da varredura varreria a tabela
-- inteira a cada rodada.
CREATE INDEX evento_created_at_idx ON evento (created_at);

-- O playbook é **dado da escola**, editado no lugar e de linha única: cada edição é um ato auditado, o
-- fluxo é linear, a pergunta declara o que espera e as invariantes moram no banco.
CREATE TABLE playbook (
  id                  uuid PRIMARY KEY,
  -- Faixa etária da avaliação de adaptação: abaixo do mínimo, a criança entra no aniversário; acima do
  -- máximo, a matrícula segue direto, sem avaliação.
  avaliacao_idade_min smallint NOT NULL,
  avaliacao_idade_max smallint NOT NULL,
  -- Prazo de retorno da criança não apta: meses até a pendência de retorno.
  retorno_meses       smallint NOT NULL,
  -- Coordenadas do pin nativo e o link fixo do botão "Ver no mapa". Nulas enquanto a escola não as
  -- define: (0,0) é coordenada válida, e um default que mente seria pior que a ausência.
  latitude            double precision,
  longitude           double precision,
  link_mapa           text NOT NULL DEFAULT '',
  created_at          timestamptz NOT NULL DEFAULT now(),
  updated_at          timestamptz NOT NULL DEFAULT now(),
  -- O SLA de atendimento é política da escola, e não constante de código. O `DEFAULT` é para a linha
  -- criada fora do seed, que não conhece o SLA (quem o edita é a rota da política).
  sla_minutos         integer NOT NULL DEFAULT 20,
  CONSTRAINT ck_playbook_avaliacao_idade CHECK (
    avaliacao_idade_min >= 0 AND avaliacao_idade_max >= avaliacao_idade_min),
  CONSTRAINT ck_playbook_retorno_meses CHECK (retorno_meses > 0),
  -- As duas coordenadas andam juntas: latitude sem longitude não é ponto.
  CONSTRAINT ck_playbook_mapa CHECK ((latitude IS NULL) = (longitude IS NULL)),
  CONSTRAINT ck_playbook_latitude CHECK (latitude IS NULL OR latitude BETWEEN -90 AND 90),
  CONSTRAINT ck_playbook_longitude CHECK (longitude IS NULL OR longitude BETWEEN -180 AND 180),
  -- SLA que venceria na hora não é SLA.
  CONSTRAINT ck_playbook_sla_minutos CHECK (sla_minutos > 0)
);

-- "No máximo uma linha" é regra do banco, não do código: um índice único sobre a constante `(true)` é a
-- mesma chave para toda linha, então a segunda é recusada. Ao contrário de um `singleton` booleano, ele
-- não toca a chave primária: o `id uuid` continua sendo o alvo das FKs do conteúdo.
CREATE UNIQUE INDEX uniq_playbook_singleton ON playbook ((true));

-- Pergunta de qualificação, em ordem: o fluxo linear guarda a sequência num campo, e não um grafo.
-- `nome` é a chave do roteiro (`q_nome`, `q_horario`); `ordem` é a posição na qualificação.
CREATE TABLE pergunta (
  id                  uuid PRIMARY KEY,
  playbook_id         uuid NOT NULL REFERENCES playbook (id) ON DELETE CASCADE,
  ordem               integer NOT NULL,
  nome                text NOT NULL,
  texto               text NOT NULL,
  created_at          timestamptz NOT NULL DEFAULT now(),
  -- A pergunta declara o que espera: `aberta` (texto livre) ou `fechada`.
  tipo_resposta       text NOT NULL,
  -- De onde vêm as alternativas de uma fechada: `lista_fixa`, que a escola edita e cujas linhas vivem
  -- em `opcao_pergunta`, ou um derivado do sistema (`turmas`, `modalidades`, `objecoes`), que não se
  -- copia. A aberta não tem fonte (nula), e a fechada sempre tem uma.
  fonte_alternativas  text,
  -- A ordem é única dentro da versão: duas perguntas na mesma posição seriam o grafo que o v1 recusa.
  CONSTRAINT uniq_pergunta_playbook_ordem UNIQUE (playbook_id, ordem),
  CONSTRAINT uniq_pergunta_playbook_nome  UNIQUE (playbook_id, nome),
  CONSTRAINT ck_pergunta_ordem CHECK (ordem > 0),
  CONSTRAINT ck_pergunta_tipo_resposta CHECK (tipo_resposta IN ('aberta', 'fechada')),
  CONSTRAINT ck_pergunta_fonte_alternativas CHECK (
    fonte_alternativas IS NULL
    OR fonte_alternativas IN ('lista_fixa', 'turmas', 'modalidades', 'objecoes')),
  -- A pergunta aberta não tem fonte; a fechada tem. É a metade estrutural que o CHECK enxerga; a outra —
  -- "aberta não tem alternativa" — é a FK composta da `opcao_pergunta`.
  CONSTRAINT ck_pergunta_resposta CHECK (
    (tipo_resposta = 'aberta' AND fonte_alternativas IS NULL)
    OR (tipo_resposta = 'fechada' AND fonte_alternativas IS NOT NULL)),
  -- Alvo da FK composta da opção: `(id, fonte_alternativas)` precisa ser único para o Postgres
  -- aceitá-lo como referência.
  CONSTRAINT uniq_pergunta_id_fonte_alternativas UNIQUE (id, fonte_alternativas)
);

-- Texto do playbook com a categoria de template: `service` sai só na janela de 24h; `utility` e
-- `marketing` exigem template aprovado na Meta, e é a categoria que decide custo e risco do envio.
--
-- O nome não é `mensagem` (essa é a mensagem da conversa) nem `mensagem_template` (o texto `service`
-- não é template): a linha é uma mensagem do playbook, não da conversa.
CREATE TABLE mensagem_playbook (
  id          uuid PRIMARY KEY,
  playbook_id uuid NOT NULL REFERENCES playbook (id) ON DELETE CASCADE,
  nome        text NOT NULL,
  texto       text NOT NULL,
  categoria   text NOT NULL,
  created_at  timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT uniq_mensagem_playbook_nome UNIQUE (playbook_id, nome),
  CONSTRAINT ck_mensagem_playbook_categoria CHECK (categoria IN ('service', 'utility', 'marketing'))
);

-- Palavra-chave de entrada: o que faz o bot reconhecer o anúncio ou a palavra da campanha. A
-- normalização é do motor, na borda; o banco guarda o que a escola escreveu e recusa a repetição — duas
-- palavras iguais são ambiguidade.
CREATE TABLE palavra_chave (
  id          uuid PRIMARY KEY,
  playbook_id uuid NOT NULL REFERENCES playbook (id) ON DELETE CASCADE,
  palavra     text NOT NULL,
  created_at  timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT uniq_palavra_chave_playbook_palavra UNIQUE (playbook_id, palavra)
);

-- Números de teste: respondem sem persistir lead, agendamento ou template. É uma lista — por isso tabela,
-- e não coluna —, e a chave natural é o par (versão, número).
CREATE TABLE numero_teste (
  playbook_id uuid NOT NULL REFERENCES playbook (id) ON DELETE CASCADE,
  telefone    text NOT NULL,
  created_at  timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT uniq_numero_teste_playbook_telefone PRIMARY KEY (playbook_id, telefone)
);

-- A alternativa da pergunta fechada de lista fixa. Cada linha tem dois identificadores:
--   * `id` (uuid) é a chave da linha — muda a cada substituição, e ninguém de fora o vê;
--   * `escolha_id` (text) é a chave do fluxo, o id que mandamos no menu e que volta em
--     `mensagem.escolha_id` — ele vem do payload, e sobrevive à substituição.
-- A fonte é copiada para cá (presa à FK composta) de propósito: é o que faz a invariante estrutural
-- morar no banco. A FK só acha a pergunta se a fonte dela for exatamente `lista_fixa`; por isso uma
-- alternativa de pergunta aberta ou derivada é recusada — o derivado não se copia.
CREATE TABLE opcao_pergunta (
  id                 uuid PRIMARY KEY,
  pergunta_id        uuid NOT NULL,
  escolha_id         text NOT NULL,
  fonte_alternativas text NOT NULL DEFAULT 'lista_fixa',
  ordem              integer NOT NULL,
  rotulo             text NOT NULL,
  created_at         timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT ck_opcao_pergunta_ordem CHECK (ordem > 0),
  CONSTRAINT ck_opcao_pergunta_fonte CHECK (fonte_alternativas = 'lista_fixa'),
  CONSTRAINT uniq_opcao_pergunta_ordem  UNIQUE (pergunta_id, ordem),
  CONSTRAINT uniq_opcao_pergunta_rotulo UNIQUE (pergunta_id, rotulo),
  CONSTRAINT uniq_opcao_pergunta_escolha UNIQUE (pergunta_id, escolha_id),
  CONSTRAINT fk_opcao_pergunta_lista_fixa FOREIGN KEY (pergunta_id, fonte_alternativas)
    REFERENCES pergunta (id, fonte_alternativas) ON DELETE CASCADE
);

-- Os textos da escola: o dado que os textos do playbook pedem por marcador — `[ENDEREÇO]`, `[DURAÇÃO]`,
-- `[FORMAS DE PAGAMENTO]`, ... — e que o playbook não guarda. Chave-valor **pelo marcador**: o conjunto
-- é vocabulário do produto, cresce por decisão dele, e uma coluna por marcador faria cada marcador novo
-- ser `ALTER TABLE` no playbook.
--
-- O `marcador` é um conjunto fechado, e o `CHECK` abaixo é quem o fecha: a lista é a mesma de
-- `marcadoresDaEscola` (`playbook.go`), e um teste compara as duas nos dois sentidos. Nome e idade vêm
-- do contato, modalidade e turma do sistema, data e horário do agendamento, e o horário de atendimento
-- do próprio playbook.
CREATE TABLE texto_da_escola (
  playbook_id uuid NOT NULL REFERENCES playbook (id) ON DELETE CASCADE,
  -- A chave do dado: o marcador entre colchetes, sem os colchetes (`[ENDEREÇO]` → `ENDEREÇO`).
  marcador    text NOT NULL,
  -- O que a escola escreveu. Vazio é estado válido — "o marcador existe e a escola ainda não o
  -- escreveu" —, e marcador vazio não envia: a mensagem fica parada em vez de sair com lacuna.
  valor       text NOT NULL,
  created_at  timestamptz NOT NULL DEFAULT now(),
  updated_at  timestamptz NOT NULL DEFAULT now(),
  -- Um valor por marcador: a chave natural, e o que o seed usa para não duplicar.
  CONSTRAINT uniq_texto_da_escola_marcador PRIMARY KEY (playbook_id, marcador),
  CONSTRAINT ck_texto_da_escola_marcador CHECK (marcador IN (
    'ESCOLA',
    'ENDEREÇO',
    'COMO CHEGAR / PORTARIA',
    'INFORMAÇÃO DE ESTACIONAMENTO',
    'DURAÇÃO',
    'ORIENTAÇÃO DE VESTIMENTA PARA A PRIMEIRA AULA',
    'DIFERENCIAL',
    'FORMAS DE PAGAMENTO',
    'FAIXA DE PREÇO'
  ))
);

-- O horário de atendimento é dado do playbook. A tabela guarda o relógio de parede da escola; o fuso é o
-- `SCHOOL_TIMEZONE`, e não uma coluna. Uma faixa por linha; várias no mesmo dia são permitidas, e dia
-- fechado é a ausência de faixa. `inicio`/`fim` são minutos desde a meia-noite (0 a 1440), com `fim`
-- exclusivo; `dia_da_semana` segue `time.Weekday`: 0=domingo .. 6=sábado.
CREATE TABLE horario_do_playbook (
  playbook_id   uuid NOT NULL REFERENCES playbook (id) ON DELETE CASCADE,
  dia_da_semana smallint NOT NULL,
  inicio        smallint NOT NULL,
  fim           smallint NOT NULL,
  created_at    timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT uniq_horario_do_playbook PRIMARY KEY (playbook_id, dia_da_semana, inicio, fim),
  CONSTRAINT ck_horario_do_playbook_dia_da_semana CHECK (dia_da_semana BETWEEN 0 AND 6),
  -- Faixa que não começa antes de terminar não é faixa.
  CONSTRAINT ck_horario_do_playbook_faixa CHECK (inicio >= 0 AND fim <= 1440 AND inicio < fim)
);


-- O playbook nasce **semeado**: quem abre a tela da escola-piloto encontra o roteiro que ela já pratica,
-- e não um formulário em branco. O texto vem de `negocio/roteiros.md`, que é a fonte — o que se diz e
-- por quê. O que entra é o roteiro (com a categoria de cada envio e os marcadores no meio do texto,
-- que é como a mensagem sai) e os textos da escola que os marcadores leem.
--
-- Os textos da escola e o mapa (as coordenadas e o link do botão "Ver no mapa") entram com o **dado do
-- piloto**: é o que a escola já pratica, e é o que faz o banco novo nascer com o roteiro preenchido em
-- vez de lacunas. É a exceção registrada do **dado do cliente no código** — o `AGENTS.md` pede
-- placeholder, e o produto decidiu semear o piloto —, e a tela do Playbook é quem a paga, tornando cada
-- valor editável. Vazio continua sendo estado válido para a escola: ela apaga o que o piloto trouxe, e o
-- marcador vazio mantém a mensagem parada em vez de sair com lacuna.
--
-- Idempotência: o seed inteiro é guardado por uma checagem de existência do playbook, e não por um
-- `on conflict do nothing` tabela a tabela. O id da linha única é fixo, e é o pai de todo o conteúdo;
-- num banco de desenvolvimento em que a escola já criou o playbook pela API (outro id), o `insert` da
-- linha não faria nada, e o conteúdo cairia numa FK sem pai. A checagem faz o seed sair de cena quando
-- já há playbook, o que torna reaplicar seguro; banco novo recebe o roteiro inteiro.
-- +goose StatementBegin
DO $$
DECLARE
  -- O id da linha única é **fixo** (testes dependem dele), e é o alvo de todo o conteúdo.
  v_playbook constant uuid := '01900000-0000-7000-8000-000000000099';
BEGIN
  -- Já existe playbook: num banco de desenvolvimento a escola editou pela API antes desta migração, e o
  -- seed não sobrescreve o que é dela. A migração não falha.
  IF EXISTS (SELECT 1 FROM playbook) THEN
    RETURN;
  END IF;

  -- A configuração. A faixa da avaliação de adaptação (3..5 anos), o prazo de retorno (6 meses) e o SLA
  -- (20 min) são decisão de produto; o mapa e o pin são dado do piloto, e entram preenchidos — a
  -- exceção registrada do dado do cliente no código.
  INSERT INTO playbook (id, avaliacao_idade_min, avaliacao_idade_max, retorno_meses, latitude, longitude, link_mapa, sla_minutos)
  VALUES (v_playbook, 3, 5, 6, -16.3336224, -48.9305463, 'https://maps.app.goo.gl/FEdsjWXJfBhhM9sd9', 20);

  -- As perguntas de qualificação, na ordem do fluxo linear: o banco guarda a sequência, não o grafo.
  -- `q_nome` é aberta; `q_modalidade` e `q_horario` são fechadas de derivado (as modalidades que o
  -- sistema conhece e as turmas com vaga, que não se copiam); `q_experiencia` é fechada de lista fixa, e
  -- as alternativas dela são linhas de `opcao_pergunta`, logo abaixo. A idade — a primeira pergunta do
  -- roteiro — não vira linha: ela é feita dentro de `boas_vindas`.
  INSERT INTO pergunta (id, playbook_id, ordem, nome, texto, tipo_resposta, fonte_alternativas) VALUES
    (gen_random_uuid(), v_playbook, 1, 'q_nome',
     $txt$E o nome de quem vai dançar?$txt$, 'aberta', NULL),
    (gen_random_uuid(), v_playbook, 2, 'q_modalidade',
     $txt$Perfeito! E o interesse é mais Ballet ou Jazz?$txt$, 'fechada', 'modalidades'),
    (gen_random_uuid(), v_playbook, 3, 'q_experiencia',
     $txt$E já fez aula de dança antes?$txt$, 'fechada', 'lista_fixa'),
    (gen_random_uuid(), v_playbook, 4, 'q_horario',
     $txt$Perfeito, [NOME]! Para a idade de [IDADE] temos estas opções de [MODALIDADE]:

1) [DIA E HORÁRIO 1]
2) [DIA E HORÁRIO 2]
3) nenhum desses — me mostra outras opções

Qual funciona melhor? A aula experimental é gratuita e você conhece a equipe e o espaço no mesmo dia.$txt$, 'fechada', 'turmas');

  -- As alternativas da `q_experiencia`. O roteiro pergunta "já fez aula de dança antes?" e não enumera
  -- as respostas: o par sim/não é desta migração, e a tela o edita.
  INSERT INTO opcao_pergunta (id, pergunta_id, escolha_id, ordem, rotulo)
  SELECT gen_random_uuid(), p.id, 'sim', 1, 'Sim, já fez'
  FROM pergunta p
  WHERE p.playbook_id = v_playbook AND p.nome = 'q_experiencia';

  INSERT INTO opcao_pergunta (id, pergunta_id, escolha_id, ordem, rotulo)
  SELECT gen_random_uuid(), p.id, 'nao', 2, 'Não, é a primeira aula'
  FROM pergunta p
  WHERE p.playbook_id = v_playbook AND p.nome = 'q_experiencia';

  -- Os textos do roteiro, com a categoria de cada envio — `service` só dentro da janela de 24h;
  -- `utility` e `marketing` exigem template aprovado — e os marcadores no corpo, como a mensagem sai.
  -- As duas de uso humano (`nao_aprovada`, `retorno_6_meses`) têm a categoria do envio
  -- declarada no roteiro; e as quatro perguntas de qualificação não estão aqui: o texto delas vive na
  -- `pergunta`, e duplicá-lo criaria duas verdades sobre a mesma fala.
  --
  -- As variantes `_aluno` (#258) são **chaves novas** ao lado da mensagem de que são o par, e não uma
  -- reescrita dela: a chave de hoje fica com o responsável — o caso da maioria, e o que a escola já
  -- conhece —, e a variante serve a quem **fala por si**. Valem onde não há variante `_teen`: as três
  -- que a têm (de 12 anos ou mais) já falam com quem faz a aula, e é por idade que elas saem. A chave é o
  -- nome do template ([ADR-025](https://github.com/rafabene/avantpro-architecture/blob/main/products/prospecta/adr/025-o-produto-submete-os-templates.md)),
  -- então a variante `utility`/`marketing` é template novo a submeter. Quem escolhe entre as duas é o
  -- motor (F1.4), pela coluna `lead.quem_escreve`; `quem_escreve` nulo **não colapsa** os nomes, e a
  -- mensagem que sai é a de hoje. O papel de cada chave nova (`dono`, `assunto`, `gatilho`,
  -- `espera_minutos`) vem na `0004`, porque a `0002` já foi aplicada e não se edita.
  --
  -- O **preço** segue a regra 5 do `negocio/regras.md` (#259): o bot pode dar uma **ideia de faixa** — é o
  -- que a `preco` faz —, mas **desconto, plano e condição** são do humano, e para **todo mundo**, não só
  -- para o menor. A `objecao_preco` acolhe e **encaminha** à direção; não pede o orçamento de ninguém. A
  -- faixa vale igual para o adolescente, e a `_teen` só encaminha a quem decide o valor — quem paga decide,
  -- e o menor não contrata.
  --
  -- Este seed foi **reescrito**, e não corrigido por migração nova: o padrão
  -- ([dados-e-migracoes](https://github.com/rafabene/avantpro-architecture/blob/main/standards/dados-e-migracoes.md))
  -- permite reescrever a migração unificada enquanto não existe banco fora das máquinas de
  -- desenvolvimento — e a reescrita exige **`make db-reset`** no banco local, porque o goose só olha o
  -- número da versão.
  INSERT INTO mensagem_playbook (id, playbook_id, nome, texto, categoria) VALUES
    (gen_random_uuid(), v_playbook, 'boas_vindas', $txt$Olá! Que bom que você pensou na gente 💛

Somos [ESCOLA], com Ballet e Jazz para várias idades.

Me conta só uma coisa: qual a idade de quem vai dançar? Se for para você, é só dizer.$txt$, 'service'),
    (gen_random_uuid(), v_playbook, 'boas_vindas_reels', $txt$Oi! Que bom te ver por aqui 🩰 Você veio pelo nosso Reels, né? Seja bem-vindo(a)!

Somos [ESCOLA], com Ballet e Jazz para várias idades.

Me conta só uma coisa: qual a idade de quem vai dançar? Se for para você, é só dizer.$txt$, 'service'),
    (gen_random_uuid(), v_playbook, 'fora_do_horario', $txt$(anexo à resposta) Ah, e o nosso atendimento humano funciona [HORÁRIO DE ATENDIMENTO]. Fora desse horário eu sigo por aqui e a equipe responde na abertura.$txt$, 'service'),
    (gen_random_uuid(), v_playbook, 'aviso_horario_aluno', $txt$Recebemos sua mensagem 😊 O atendimento humano funciona [HORÁRIO DE ATENDIMENTO] — a equipe responde na abertura.$txt$, 'service'),
    (gen_random_uuid(), v_playbook, 'retomada_experimental', $txt$Que bom te ver por aqui de novo, [NOME]! Já vi que você já fez aula com a gente antes 😊

Deixei sua conversa com a nossa equipe para continuar de onde paramos.$txt$, 'service'),
    (gen_random_uuid(), v_playbook, 'confirmacao', $txt$Perfeito, [NOME]! Sua aula experimental está marcada para [DATA E HORA], aqui na escola.

Endereço: [ENDEREÇO].

Quem vai receber vocês é [PROFESSORA]. Os responsáveis podem ficar por aqui durante a aula. Se tiver dúvida sobre roupa, me pergunta que eu te digo o que a escola pede para a primeira aula.

Pode chegar com 10 minutos de antecedência. Se precisar remarcar, é só me avisar por aqui. Até lá! 😊$txt$, 'service'),
    (gen_random_uuid(), v_playbook, 'localizacao_agendamento', $txt$Endereço: [ENDEREÇO]. [COMO CHEGAR / PORTARIA].

Vou mandar a localização aqui para você abrir direto no mapa.

[botão: Ver no mapa]$txt$, 'service'),
    (gen_random_uuid(), v_playbook, 'lembrete_d_menos_1', $txt$Oi, [NOME]! Amanhã é a aula experimental de [NOME DO ALUNO], às [HORÁRIO], aqui na escola.

Endereço: [ENDEREÇO]

Roupa confortável e chegar 10 minutos antes já ajudam bastante. Qualquer imprevisto, me avisa por aqui 😊

[botão: Ver no mapa]$txt$, 'utility'),
    (gen_random_uuid(), v_playbook, 'lembrete_d_menos_1_aluno', $txt$Oi, [NOME]! Amanhã é a sua aula experimental, às [HORÁRIO], aqui na escola.

Endereço: [ENDEREÇO]

Roupa confortável e chegar 10 minutos antes já ajudam bastante. Qualquer imprevisto, me avisa por aqui 😊

[botão: Ver no mapa]$txt$, 'utility'),
    (gen_random_uuid(), v_playbook, 'lembrete_d_0', $txt$Bom dia, [NOME]! Hoje é o dia da aula experimental, às [HORÁRIO].

Ficamos em [ENDEREÇO]. Leve água e venha com roupa confortável — a aula dura [DURAÇÃO].

[botão: Ver no mapa]

Te esperamos! 😊$txt$, 'utility'),
    (gen_random_uuid(), v_playbook, 'reagendamento_apos_falta', $txt$Oi, [NOME]! Sentimos sua falta ontem — [NOME DO ALUNO] não conseguiu vir na aula de [DIA].

Aconteceu algo que a gente possa ajudar? Se quiser remarcar, me diz o dia e o horário que funcionam melhor que eu vejo a vaga na turma de [MODALIDADE].

É só me responder por aqui 😊$txt$, 'service'),
    (gen_random_uuid(), v_playbook, 'reagendamento_apos_falta_aluno', $txt$Oi, [NOME]! Sentimos sua falta ontem na aula de [DIA].

Aconteceu algo que a gente possa ajudar? Se quiser remarcar, me diz o dia e o horário que funcionam melhor que eu vejo a vaga na turma de [MODALIDADE].

É só me responder por aqui 😊$txt$, 'service'),
    (gen_random_uuid(), v_playbook, 'pos_aula', $txt$Foi ótimo receber [NOME DO ALUNO] hoje 😊

Que bom que você veio conhecer a nossa escola.

Qualquer dúvida sobre turma, horário ou valores, é só me chamar por aqui — quem cuida disso é a nossa equipe, e eu te ajudo a falar com a pessoa certa.$txt$, 'service'),
    (gen_random_uuid(), v_playbook, 'pos_aula_aluno', $txt$Foi ótimo ter você aqui hoje 😊

Que bom que você veio conhecer a nossa escola.

Qualquer dúvida sobre turma, horário ou valores, é só me chamar por aqui — quem cuida disso é a nossa equipe, e eu te ajudo a falar com a pessoa certa.$txt$, 'service'),
    (gen_random_uuid(), v_playbook, 'fechamento_gentil', $txt$Imagina 😊 Fico por aqui então.

Se surgir qualquer dúvida sobre horário, turma ou valores, é só me chamar que eu te ajudo a falar com a pessoa certa. E se um dia quiser voltar, a porta fica aberta.$txt$, 'service'),
    (gen_random_uuid(), v_playbook, 'reencaminhar', $txt$Entendi 😊 Isso quem dá a aula te explica direto. Se quiser, eu já te mostro os horários com vaga — é só me dizer.$txt$, 'service'),
    (gen_random_uuid(), v_playbook, 'escalonamento', $txt$Deixei sua conversa com a nossa equipe — te respondemos por aqui 😊 O atendimento humano funciona [HORÁRIO DE ATENDIMENTO].$txt$, 'service'),
    (gen_random_uuid(), v_playbook, 'retomada', $txt$Oi! Ficou alguma dúvida? Se eu puder ajudar com algo mais, é só me dizer 😊$txt$, 'service'),
    (gen_random_uuid(), v_playbook, 'faq_duracao', $txt$Cada aula dura [DURAÇÃO]. A aula experimental tem a mesma duração de uma aula normal 😊$txt$, 'service'),
    (gen_random_uuid(), v_playbook, 'faq_vestimenta', $txt$[ORIENTAÇÃO DE VESTIMENTA PARA A PRIMEIRA AULA]. Se quiser, traga uma garrafinha de água.$txt$, 'service'),
    (gen_random_uuid(), v_playbook, 'faq_estacionamento', $txt$[INFORMAÇÃO DE ESTACIONAMENTO].$txt$, 'service'),
    (gen_random_uuid(), v_playbook, 'faq_pagamento', $txt$Aceitamos [FORMAS DE PAGAMENTO]. Os valores e as condições a gente apresenta na aula experimental, junto com o plano que combina com a turma 😊$txt$, 'service'),
    (gen_random_uuid(), v_playbook, 'preco', $txt$Boa pergunta, [NOME]! As turmas de [MODALIDADE] ficam entre [FAIXA DE PREÇO], dependendo da frequência e do plano.

Na aula experimental eu te mostro o que cabe no horário, com o valor fechado.

Quer que eu reserve um horário?$txt$, 'service'),
    (gen_random_uuid(), v_playbook, 'localizacao', $txt$Ficamos em [ENDEREÇO]. [COMO CHEGAR / PORTARIA].

Vou te mandar a localização aqui para facilitar 😊 Se quiser, já reservo uma aula experimental gratuita para você conhecer o espaço e a equipe.

[botão: Ver no mapa]$txt$, 'service'),
    (gen_random_uuid(), v_playbook, 'faixa_inexistente', $txt$[NOME], no momento não temos turma de [MODALIDADE] para [IDADE] anos.

Posso anotar o interesse de [NOME DO ALUNO] e te avisar assim que abrirmos uma turma para essa idade?$txt$, 'service'),
    (gen_random_uuid(), v_playbook, 'faixa_inexistente_aluno', $txt$[NOME], no momento não temos turma de [MODALIDADE] para [IDADE] anos.

Posso anotar o seu interesse e te avisar assim que abrirmos uma turma para essa idade?$txt$, 'service'),
    (gen_random_uuid(), v_playbook, 'sem_vaga', $txt$[NOME], no momento as turmas de [MODALIDADE] para [IDADE] anos estão completas 😔

Posso anotar o interesse de [NOME DO ALUNO] e te avisar assim que abrir uma vaga?$txt$, 'service'),
    (gen_random_uuid(), v_playbook, 'sem_vaga_aluno', $txt$[NOME], no momento as turmas de [MODALIDADE] para [IDADE] anos estão completas 😔

Posso anotar o seu interesse e te avisar assim que abrir uma vaga?$txt$, 'service'),
    (gen_random_uuid(), v_playbook, 'abaixo_da_idade_minima', $txt$O ideal para começar com a nossa metodologia é ter 3 anos completos.

Me conta a data de nascimento? A gente faz questão de começar essa vida na dança com um presente nosso no dia do aniversário 🎁$txt$, 'service'),
    (gen_random_uuid(), v_playbook, 'aniversario', $txt$Parabéns, [NOME]! 🎉

Queremos celebrar com você: neste mês, a aula experimental de Ballet ou Jazz é o nosso presente.

É só responder esta mensagem que a gente combina o dia e o horário. Feliz aniversário!$txt$, 'marketing'),
    (gen_random_uuid(), v_playbook, 'pergunta_objecao', $txt$Quero te ajudar do jeito certo, [NOME]: o que pesou mais?

1) O valor
2) O horário
3) A distância até a escola
4) A timidez com a ideia$txt$, 'service'),
    (gen_random_uuid(), v_playbook, 'followup_24h', $txt$Oi, [NOME]! Passando para saber se ficou alguma dúvida depois da aula de [NOME DO ALUNO] 😊

Se quiser, eu vejo a vaga e os horários disponíveis.$txt$, 'service'),
    (gen_random_uuid(), v_playbook, 'followup_24h_aluno', $txt$Oi, [NOME]! Passando para saber se ficou alguma dúvida depois da sua aula 😊

Se quiser, eu vejo a vaga e os horários disponíveis.$txt$, 'service'),
    (gen_random_uuid(), v_playbook, 'objecao_preco', $txt$[NOME], sobre o valor: o que a gente viu na aula continua valendo.

Se o investimento for o ponto agora, eu levo seu caso para a direção — ela te responde com o que existir.$txt$, 'service'),
    (gen_random_uuid(), v_playbook, 'objecao_horario', $txt$[NOME], você comentou que o horário era difícil. Consigo procurar outra turma da mesma modalidade e do mesmo nível, em outro dia ou horário.

Quer que eu veja quais estão com vaga?$txt$, 'service'),
    (gen_random_uuid(), v_playbook, 'objecao_timidez', $txt$[NOME], é muito comum a primeira aula dar um frio na barriga 😊

A turma da idade de [NOME DO ALUNO] tem acompanhamento de perto nas primeiras semanas. Se quiser, eu aviso a professora para receber [NOME DO ALUNO] com atenção especial no primeiro dia de aula.

Quer que eu veja a matrícula?$txt$, 'service'),
    (gen_random_uuid(), v_playbook, 'objecao_transporte', $txt$[NOME], sobre chegar até a escola: ficamos em [ENDEREÇO], e [COMO CHEGAR / PORTARIA]. [INFORMAÇÃO DE ESTACIONAMENTO].

Se o deslocamento for o problema, me conta de onde você vem que eu vejo o melhor caminho e os horários que facilitam.$txt$, 'service'),
    (gen_random_uuid(), v_playbook, 'followup_valor', $txt$[NOME], queria te contar uma coisa que nem todo mundo sabe: [DIFERENCIAL].

Se fizer sentido para [NOME DO ALUNO], eu vejo a vaga e os horários para vocês.$txt$, 'marketing'),
    (gen_random_uuid(), v_playbook, 'followup_valor_aluno', $txt$[NOME], queria te contar uma coisa que nem todo mundo sabe: [DIFERENCIAL].

Se fizer sentido para você, eu vejo a vaga e os horários.$txt$, 'marketing'),
    (gen_random_uuid(), v_playbook, 'followup_7d', $txt$[NOME], não quero te deixar sem retorno: se ainda quiser ver a vaga e as condições, é só responder que eu vejo.

Se não for o momento, encerro por aqui — e a porta fica aberta para quando quiser voltar.$txt$, 'marketing'),
    (gen_random_uuid(), v_playbook, 'opt_out_total', $txt$Pronto, [NOME]: não vou mais enviar mensagens por aqui. Se um dia quiser voltar, é só me chamar 😊$txt$, 'service'),
    (gen_random_uuid(), v_playbook, 'opt_out_marketing', $txt$Entendido, [NOME]! Não envio mais ofertas por aqui.

Continuo mandando apenas o lembrete da aula quando houver uma marcada. Se preferir não receber nada, é só responder SAIR.$txt$, 'service'),
    (gen_random_uuid(), v_playbook, 'confirmacao_template', $txt$Olá, [NOME]! Sua aula experimental está confirmada para [DATA E HORA], aqui na escola.

Se precisar remarcar, é só responder esta mensagem.

[botão: Ver no mapa]$txt$, 'utility'),
    (gen_random_uuid(), v_playbook, 'reagendamento_template', $txt$Olá, [NOME]! Sentimos sua falta na aula de [DIA].

Quer remarcar? Responda com o dia e o horário que funcionam melhor que a gente vê a vaga.$txt$, 'utility'),
    (gen_random_uuid(), v_playbook, 'confirmacao_teen', $txt$Perfeito, [NOME]! Sua aula está marcada para [DATA E HORA], aqui na escola.

Endereço: [ENDEREÇO]. [COMO CHEGAR / PORTARIA].

Se quiser, venha com quem te acompanha — ou venha só você, também dá. Chega com 10 minutos de antecedência e traz água.$txt$, 'service'),
    (gen_random_uuid(), v_playbook, 'objecao_timidez_teen', $txt$[NOME], é normal sentir insegurança na primeira aula — quase todo mundo sente.

A turma [TURMA] é de [IDADE] anos e a professora acompanha de perto. Quer que eu avise antes que é sua primeira aula?$txt$, 'service'),
    (gen_random_uuid(), v_playbook, 'objecao_preco_teen', $txt$[NOME], sobre o valor: o que a gente viu na aula continua valendo.

Se quem cuida disso não for você, me diga que eu falo com essa pessoa — assim você não precisa resolver isso sozinha(o).$txt$, 'service'),
    (gen_random_uuid(), v_playbook, 'nao_aprovada', $txt$[NOME], agradecemos por trazer [NOME DO ALUNO] hoje 💛

Nesta idade a gente observa muito a adaptação: se a criança já consegue acompanhar os comandos e a rotina da turma. Hoje ainda está nesse processo, e isso é comum — não é um problema.

Nossa sugestão é tentar de novo em [MÊS]. Quer que eu te avise quando chegar a data?$txt$, 'service'),
    (gen_random_uuid(), v_playbook, 'retorno_6_meses', $txt$Oi, [NOME]! Aqui é [ATENDENTE], da nossa escola 😊

Quando [NOME DO ALUNO] fez aula com a gente, combinamos de conversar de novo em [MÊS] — chegou a hora!

[NOME DO ALUNO] está com [IDADE] anos agora. Quer marcar uma nova aula ou já falar de matrícula?$txt$, 'utility'),
    (gen_random_uuid(), v_playbook, 'retorno_6_meses_aluno', $txt$Oi, [NOME]! Aqui é [ATENDENTE], da nossa escola 😊

Quando você fez aula com a gente, combinamos de conversar de novo em [MÊS] — chegou a hora!

Você está com [IDADE] anos agora. Quer marcar uma nova aula ou já falar de matrícula?$txt$, 'utility');

  -- As palavras-chave de entrada: as modalidades que a escola oferece, e a palavra que a `q_modalidade`
  -- cita. As do opt-out e o `[PALAVRA DA CAMPANHA]` do Reels não entram: são outro mecanismo e um nome
  -- que a escola ainda vai dar.
  INSERT INTO palavra_chave (id, playbook_id, palavra) VALUES
    (gen_random_uuid(), v_playbook, 'BALLET'),
    (gen_random_uuid(), v_playbook, 'JAZZ');

  -- O horário de atendimento da escola-piloto: segunda a quinta em duas faixas, sexta só à tarde, sábado
  -- de manhã e domingo fechado (sem linha).
  INSERT INTO horario_do_playbook (playbook_id, dia_da_semana, inicio, fim) VALUES
    (v_playbook, 1, 510, 660),
    (v_playbook, 1, 960, 1230),
    (v_playbook, 2, 510, 660),
    (v_playbook, 2, 960, 1230),
    (v_playbook, 3, 510, 660),
    (v_playbook, 3, 960, 1230),
    (v_playbook, 4, 510, 660),
    (v_playbook, 4, 960, 1230),
    (v_playbook, 5, 1020, 1170),
    (v_playbook, 6, 540, 720);

  -- Os textos da escola que os marcadores leem, um por marcador do conjunto fechado. Os nove entram com
  -- o dado do piloto: o nome e o endereço já vinham, e os outros sete passam a vir — e o endereço, que
  -- era em inglês, fica em **português** (o produto é pt-BR).
  INSERT INTO texto_da_escola (playbook_id, marcador, valor) VALUES
    (v_playbook, 'COMO CHEGAR / PORTARIA', 'No prédio da Avant Tênis Club, localizado no Jardim Europa, abaixo da Hope Select.'),
    (v_playbook, 'DIFERENCIAL', 'ensino da dança com amor e seriedade, respeitando a idade e o físico individual de cada um.'),
    (v_playbook, 'DURAÇÃO', 'aproximadamente 1 hora'),
    (v_playbook, 'ENDEREÇO', 'Rua L3, QD 3, Jardim Europa, Anápolis, Brasil 75094-580'),
    (v_playbook, 'ESCOLA', 'o Ballet Cynthia Ramos'),
    (v_playbook, 'FAIXA DE PREÇO', 'R$ 180 e R$ 297 por mês'),
    (v_playbook, 'FORMAS DE PAGAMENTO', 'cartão, Pix, dinheiro e boleto bancário.'),
    (v_playbook, 'INFORMAÇÃO DE ESTACIONAMENTO', 'Estacionamento fácil em frente a escola.'),
    (v_playbook, 'ORIENTAÇÃO DE VESTIMENTA PARA A PRIMEIRA AULA', 'Roupa de malha, confortável, descalça e cabelos presos.');
END $$;
-- +goose StatementEnd


-- +goose Down
-- Derruba tudo o que o Up criou, na ordem inversa das dependências: o conteúdo do playbook, o playbook,
-- o evento e o canal, a ingestão e a auditoria.
DROP TABLE horario_do_playbook;
DROP TABLE texto_da_escola;
DROP TABLE opcao_pergunta;
DROP TABLE numero_teste;
DROP TABLE palavra_chave;
DROP TABLE mensagem_playbook;
DROP TABLE pergunta;
DROP TABLE playbook;
DROP TABLE evento;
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
