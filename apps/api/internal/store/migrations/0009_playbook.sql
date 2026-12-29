-- +goose Up
-- O playbook como dado (ADR-008, F1.1): a escola edita o próprio roteiro — palavra-chave de
-- entrada, pergunta de qualificação, texto com categoria de template e a configuração do
-- atendimento — sem deploy. Esta migração entrega só a **estrutura** (#95): tabelas, colunas,
-- invariantes e índices. O conteúdo (os textos de `negocio/roteiros.md`) é **seed separado** (#99),
-- nunca na migração; e o rascunho/publicação e a conversa presa à versão são da #96, que estende
-- esta estrutura sem refazê-la.
--
-- `playbook` é a **versão**: cada linha é um instantâneo do roteiro, e `version` é a identidade dela.
-- A coluna entra aqui porque é o alvo da FK das tabelas de conteúdo — sem ela não há a que amarrar
-- pergunta, texto e palavra-chave. O estado (rascunho/publicado), o carimbo de quem publicou e a
-- amarração da conversa são da #96.
--
-- O horário de atendimento **não** entra aqui. Ele ainda é a política provisória da v0.1
-- (`horario_atendimento` + `politica_atendimento`, #228), e o destino declarado é o playbook: quem
-- o traz é a #100, quando "a configuração provisória da F0.7 sai". Trazer as faixas para cá agora
-- criaria **duas verdades** sobre o mesmo relógio — o que a ADR-023, regra 1, proíbe e a #100 vem
-- desfazer. O lugar está reservado: a versão do playbook é o dono futuro do horário, e a #100 o
-- anexa a esta tabela.
CREATE TABLE playbook (
  id                  uuid PRIMARY KEY,
  -- A versão é a identidade do instantâneo: publicar incrementa (ADR-008, regra 2). Única porque só
  -- existe uma versão com cada número.
  version             integer NOT NULL,
  -- Faixa etária da avaliação de adaptação (ADR-008): abaixo do mínimo, a criança entra no
  -- aniversário; acima do máximo, a matrícula segue direto, sem avaliação. É dado da escola.
  avaliacao_idade_min smallint NOT NULL,
  avaliacao_idade_max smallint NOT NULL,
  -- Prazo de retorno da criança não apta (ADR-008): meses até a pendência de retorno; 6 hoje.
  retorno_meses       smallint NOT NULL,
  -- Coordenadas do pin nativo (`localizacao`/`localizacao_agendamento`) e o link fixo do botão
  -- "Ver no mapa" dos templates. Ficam nulas enquanto a escola não as define: (0,0) é coordenada
  -- válida (golfo da Guiné), e um default que mente seria pior que a ausência.
  latitude            double precision,
  longitude           double precision,
  link_mapa           text NOT NULL DEFAULT '',
  created_at          timestamptz NOT NULL DEFAULT now(),
  updated_at          timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT uniq_playbook_version UNIQUE (version),
  -- Faixa invertida não é faixa: o máximo precisa alcançar o mínimo.
  CONSTRAINT ck_playbook_avaliacao_idade CHECK (
    avaliacao_idade_min >= 0 AND avaliacao_idade_max >= avaliacao_idade_min),
  CONSTRAINT ck_playbook_retorno_meses CHECK (retorno_meses > 0),
  -- As duas coordenadas andam juntas: latitude sem longitude não é ponto.
  CONSTRAINT ck_playbook_mapa CHECK ((latitude IS NULL) = (longitude IS NULL)),
  CONSTRAINT ck_playbook_latitude CHECK (latitude IS NULL OR latitude BETWEEN -90 AND 90),
  CONSTRAINT ck_playbook_longitude CHECK (longitude IS NULL OR longitude BETWEEN -180 AND 180)
);

-- Pergunta de qualificação, em **ordem**: o fluxo linear guarda a sequência num campo, e não um
-- grafo (ADR-008, regra 1). `nome` é a chave do roteiro (`q_nome`, `q_horario`), o que o envio
-- humano e a auditoria citam; `ordem` é a posição na qualificação.
CREATE TABLE pergunta (
  id          uuid PRIMARY KEY,
  playbook_id uuid NOT NULL REFERENCES playbook (id) ON DELETE CASCADE,
  ordem       integer NOT NULL,
  nome        text NOT NULL,
  texto       text NOT NULL,
  created_at  timestamptz NOT NULL DEFAULT now(),
  -- A ordem é única **dentro** da versão: duas perguntas na mesma posição seriam o grafo que o v1
  -- recusa. O índice composto serve à FK (playbook_id na frente), e é o índice da FK.
  CONSTRAINT uniq_pergunta_playbook_ordem UNIQUE (playbook_id, ordem),
  -- O nome identifica a pergunta na versão (seed, envio, auditoria).
  CONSTRAINT uniq_pergunta_playbook_nome  UNIQUE (playbook_id, nome),
  CONSTRAINT ck_pergunta_ordem CHECK (ordem > 0)
);

-- Texto do playbook com **categoria de template** (ADR-008, regra 4): `service` sai só na janela de
-- 24h; `utility` e `marketing` exigem template aprovado na Meta (ADR-001). A categoria é do envio, e
-- é o que decide custo e risco dele (`negocio/roteiros.md`).
--
-- O nome **não** é `mensagem`: essa já é a mensagem **da conversa** (o que entrou, saiu ou o eco), e
-- as duas coisas não são a mesma. Também não é `mensagem_template`: o texto `service` não é template.
-- `mensagem_playbook` diz o que a linha é — uma mensagem **do playbook**, não da conversa.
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

-- Palavra-chave de entrada (ADR-008): o que faz o bot reconhecer o anúncio ou a palavra da campanha.
-- A normalização (caixa, acento) é do motor, na borda; o banco guarda o que a escola escreveu e
-- recusa a repetição dentro da mesma versão — duas palavras iguais são ambiguidade (ADR-008,
-- regra 3), e a invariante de "sem ambiguidade" no servidor é da #97.
CREATE TABLE palavra_chave (
  id          uuid PRIMARY KEY,
  playbook_id uuid NOT NULL REFERENCES playbook (id) ON DELETE CASCADE,
  palavra     text NOT NULL,
  created_at  timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT uniq_palavra_chave_playbook_palavra UNIQUE (playbook_id, palavra)
);

-- Números de teste (ADR-008): respondem sem persistir lead, agendamento ou template. É uma lista —
-- por isso tabela, e não coluna —, e a chave natural é o par (versão, número): o mesmo número não se
-- repete na versão. A telefonia normaliza para E.164 na borda (padrão de dados).
CREATE TABLE numero_teste (
  playbook_id uuid NOT NULL REFERENCES playbook (id) ON DELETE CASCADE,
  telefone    text NOT NULL,
  created_at  timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT uniq_numero_teste_playbook_telefone PRIMARY KEY (playbook_id, telefone)
);

-- Professoras que recebem a aula experimental (o `[PROFESSORA]` dos roteiros). É **lista**: a escola
-- tem mais de uma professora, e o roteiro cita uma delas. Por isso tabela, e não coluna na versão.
-- `nome` é texto, e **não** FK para `app_user`: a professora pode não ser usuária do sistema, e o
-- roteiro cita o nome, não o usuário. A repetição dentro da versão é recusada — dois cadastros iguais
-- seriam ambiguidade na hora de citar.
CREATE TABLE professora (
  id          uuid PRIMARY KEY,
  playbook_id uuid NOT NULL REFERENCES playbook (id) ON DELETE CASCADE,
  nome        text NOT NULL,
  created_at  timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT uniq_professora_playbook_nome UNIQUE (playbook_id, nome)
);

-- +goose Down
DROP TABLE professora;
DROP TABLE numero_teste;
DROP TABLE palavra_chave;
DROP TABLE mensagem_playbook;
DROP TABLE pergunta;
DROP TABLE playbook;
