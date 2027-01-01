-- +goose Up
-- O roteiro usa quatro dados por mensagem que a `mensagem_playbook` não guardava: **quem** envia
-- (`dono`), **o que** ela é na biblioteca de quem atende (`assunto`), **quando** ela sai (`gatilho`) e
-- **quanto depois** da âncora (`espera_minutos`). Até aqui, o assunto e o gatilho viviam só na prosa
-- de `negocio/roteiros.md` — e num espelho do front (`dicionario.ts`) —, e o dono não existia em lugar
-- nenhum: não havia como o motor recusar o envio humano que o roteiro proíbe.
--
-- Os quatro são **do playbook** e moram na própria `mensagem_playbook`, um por linha: são 1:1 com a
-- mensagem, e a chave natural é a mesma (`(playbook_id, nome)`). Uma tabela à parte partiria a
-- mensagem em duas e não pouparia a preservação na escrita (o `PUT` do playbook substitui o conteúdo
-- inteiro e continua sendo quem edita o **texto**, não o papel da mensagem no fluxo).
--
-- `dono` é um conjunto **fechado** (`bot` / `equipe`), e o `CHECK` é quem o fecha: um valor fora dele
-- é recusado no banco, e o mesmo conjunto é espelhado na constante do Go. `equipe` é o que o roteiro
-- marca como **uso humano** — *"o bot **nunca** os envia"* —, e é o que o motor de envio vai consultar
-- antes de mandar.
--
-- `assunto` é o título curto da mensagem — o que a escola reconhece na lista, e o que o atendente lê
-- na biblioteca de uso humano (F2.4). Vazio é estado válido ("ainda não tem título"): ele **não entra
-- no texto** que a pessoa recebe, então não cancela o envio — quem cancela é o marcador vazio
-- (ADR-024, regra 8) —, e a tela cai na chave da mensagem enquanto não houver título.
--
-- `gatilho` é a **âncora** de que a mensagem pende — o fato que o motor observa e a cadência agenda
-- (ADR-003) —, e não texto livre: um conjunto fechado, e o `CHECK` é quem o fecha.
-- `espera_minutos` é a espera **pura** entre a âncora e o envio (20h e 22h depois da última mensagem,
-- 4 e 7 dias depois do fechamento sem matrícula, 48h depois da falta, 2h depois da aula); `0` é o
-- envio no próprio fato (a resposta que sai com a entrada, com a dúvida, com o opt-out); e nulo é
-- quando o instante **não é um intervalo**, e sim uma regra da agenda — a véspera às 18h e o dia da
-- aula com piso das 8h. Os dois são **do produto**, não da escola: a escola edita o **texto** da
-- mensagem, e o papel dela no fluxo é decisão do roteiro.
--
-- Os quatro ficam de fora do `PUT` do playbook: eles são **lidos** (pelo motor, pela cadência e pela
-- biblioteca), e o `PUT` — que substitui o conteúdo — os **preserva** por `nome`, para a edição do
-- texto não apagar o que ela não edita.
--
-- `dono` e `assunto` nascem com `DEFAULT` porque a coluna é `NOT NULL` numa tabela que já tem as 42
-- linhas do seed: o default cobre a **re-aplicação da migração** num banco editado (mensagem que a
-- escola criou pela tela e não está na lista abaixo) e o texto novo criado depois — que nasce do bot
-- e sem título. `gatilho` e `espera_minutos` aceitam nulo: uma mensagem que a escola cria não tem
-- lugar no fluxo do bot até o produto lhe dar um.
ALTER TABLE mensagem_playbook
  ADD COLUMN dono           text    NOT NULL DEFAULT 'bot',
  ADD COLUMN assunto        text    NOT NULL DEFAULT '',
  ADD COLUMN gatilho        text,
  ADD COLUMN espera_minutos integer;

ALTER TABLE mensagem_playbook
  ADD CONSTRAINT ck_mensagem_playbook_dono CHECK (dono IN ('bot', 'equipe')),
  ADD CONSTRAINT ck_mensagem_playbook_gatilho CHECK (gatilho IS NULL OR gatilho IN (
    'entrada',
    'entrada_fora_do_horario',
    'aluno_fora_do_horario',
    'aluno_ja_fez_aula',
    'horario_escolhido',
    'confirmacao_enviada',
    'agendamento',
    'aula_encerrada',
    'falta_registrada',
    'conversa_encerrada',
    'pergunta_do_lead',
    'fora_do_roteiro',
    'fora_do_roteiro_repetido',
    'ultima_mensagem_do_lead',
    'sem_turma',
    'sem_vaga',
    'idade_abaixo_do_minimo',
    'aniversario',
    'nao_vai_fechar',
    'objecao_declarada',
    'fechamento_sem_matricula',
    'opt_out_total',
    'opt_out_marketing',
    'avaliacao_nao_aprovada',
    'retorno_vencido'
  )),
  -- Espera negativa seria um envio antes do fato que o origina.
  ADD CONSTRAINT ck_mensagem_playbook_espera_minutos CHECK (espera_minutos IS NULL OR espera_minutos >= 0);

-- O dado do roteiro para as **42** mensagens que o seed da `0001` deixou: `negocio/roteiros.md` é a
-- fonte, e o assunto é o mesmo título que a tela mostrava pelo espelho do front — trazido para o
-- servidor, de onde ele não sai mais como espelho. A mensagem que a escola criou e não está na lista
-- fica como o default: do bot, sem título e sem lugar no fluxo.
UPDATE mensagem_playbook m
SET dono = v.dono, assunto = v.assunto, gatilho = v.gatilho, espera_minutos = v.espera_minutos
FROM (VALUES
  -- Entrada: a primeira mensagem, quem escreve fora do expediente, e quem já fez aula.
  ('boas_vindas',              'bot', 'Boas-vindas',                                'entrada',                    0),
  ('boas_vindas_reels',        'bot', 'Boas-vindas de quem veio do Reels',          'entrada',                    0),
  ('fora_do_horario',          'bot', 'Aviso de fora do horário',                   'entrada_fora_do_horario',    0),
  ('aviso_horario_aluno',      'bot', 'Aviso de horário para quem já é aluno',      'aluno_fora_do_horario',      0),
  ('retomada_experimental',    'bot', 'Retomada de quem já fez aula',               'aluno_ja_fez_aula',          0),
  -- Agendamento: o horário escolhido, a confirmação, os lembretes e a falta.
  ('confirmacao',              'bot', 'Confirmação para o responsável',             'horario_escolhido',          0),
  ('confirmacao_teen',         'bot', 'Confirmação para adolescentes e adultos',    'horario_escolhido',          0),
  ('confirmacao_template',     'bot', 'Confirmação fora da conversa',               'horario_escolhido',          0),
  ('localizacao_agendamento',  'bot', 'Endereço, logo depois da confirmação',       'confirmacao_enviada',        0),
  ('lembrete_d_menos_1',       'bot', 'Lembrete da véspera',                        'agendamento',                NULL),
  ('lembrete_d_0',             'bot', 'Lembrete do dia da aula',                    'agendamento',                NULL),
  ('reagendamento_apos_falta', 'bot', 'Convite para remarcar depois da falta',      'falta_registrada',           2880),
  ('reagendamento_template',   'bot', 'Convite para remarcar fora da conversa',     'falta_registrada',           2880),
  -- Depois da aula e o fechamento.
  ('pos_aula',                 'bot', 'Agradecimento depois da aula',               'aula_encerrada',             120),
  ('fechamento_gentil',        'bot', 'Encerramento gentil',                        'conversa_encerrada',         0),
  -- Fora do roteiro: uma vez, e depois a equipe.
  ('reencaminhar',             'bot', 'Assunto que a professora responde',          'fora_do_roteiro',            0),
  ('escalonamento',            'bot', 'Passagem para a equipe',                     'fora_do_roteiro_repetido',   0),
  -- A retomada da qualificação parada, e as dúvidas que a pessoa pergunta.
  ('retomada',                 'bot', 'Retomada da conversa parada',                'ultima_mensagem_do_lead',    1320),
  ('faq_duracao',              'bot', 'Dúvida: quanto dura a aula',                 'pergunta_do_lead',           0),
  ('faq_vestimenta',           'bot', 'Dúvida: o que vestir',                       'pergunta_do_lead',           0),
  ('faq_estacionamento',       'bot', 'Dúvida: estacionamento e acesso',            'pergunta_do_lead',           0),
  ('faq_pagamento',            'bot', 'Dúvida: formas de pagamento',                'pergunta_do_lead',           0),
  ('preco',                    'bot', 'Dúvida: preço',                              'pergunta_do_lead',           0),
  ('localizacao',              'bot', 'Dúvida: onde fica a escola',                 'pergunta_do_lead',           0),
  -- Sem turma, sem vaga, abaixo da idade: o interesse e o aniversário.
  ('faixa_inexistente',        'bot', 'Sem turma para essa idade',                  'sem_turma',                  0),
  ('sem_vaga',                 'bot', 'Turmas completas',                           'sem_vaga',                   0),
  ('abaixo_da_idade_minima',   'bot', 'Criança abaixo da idade mínima',             'idade_abaixo_do_minimo',     0),
  ('aniversario',              'bot', 'Parabéns de aniversário',                    'aniversario',                0),
  -- A objeção: perguntar o que pesou, e responder ao motivo.
  ('pergunta_objecao',         'bot', 'Pergunta o que pesou',                       'nao_vai_fechar',             0),
  ('objecao_preco',            'bot', 'Objeção: preço — responsável',               'objecao_declarada',          0),
  ('objecao_horario',          'bot', 'Objeção: horário',                           'objecao_declarada',          0),
  ('objecao_timidez',          'bot', 'Objeção: timidez — responsável',             'objecao_declarada',          0),
  ('objecao_transporte',       'bot', 'Objeção: distância',                         'objecao_declarada',          0),
  ('objecao_timidez_teen',     'bot', 'Objeção: timidez — adolescentes e adultos',  'objecao_declarada',          0),
  ('objecao_preco_teen',       'bot', 'Objeção: preço — adolescentes e adultos',    'objecao_declarada',          0),
  -- A cadência do follow-up: 20h depois da última mensagem, e 4 e 7 dias depois do t0.
  ('followup_24h',             'bot', 'Retorno no dia seguinte',                    'ultima_mensagem_do_lead',    1200),
  ('followup_valor',           'bot', 'O que a escola tem de diferente',            'fechamento_sem_matricula',   5760),
  ('followup_7d',              'bot', 'Último convite',                             'fechamento_sem_matricula',   10080),
  -- Opt-out: a palavra de descadastro decide o nível.
  ('opt_out_total',            'bot', 'Confirmação de descadastro',                 'opt_out_total',              0),
  ('opt_out_marketing',        'bot', 'Sem ofertas, mantendo os lembretes',         'opt_out_marketing',          0),
  -- Uso humano: o roteiro diz que o bot **nunca** os envia, e é o `dono` que o diz ao motor.
  ('nao_aprovada',             'equipe', 'Avaliação de adaptação: não apta',        'avaliacao_nao_aprovada',     0),
  ('retorno_6_meses',          'equipe', 'Retorno depois dos meses combinados',     'retorno_vencido',            0)
) AS v(nome, dono, assunto, gatilho, espera_minutos)
WHERE m.nome = v.nome;

-- +goose Down
-- Devolve o estado anterior: as quatro colunas saem inteiras, com os seus `CHECK`, e a
-- `mensagem_playbook` fica exatamente como a `0001` a deixou — as 42 linhas, sem o dado do roteiro.
ALTER TABLE mensagem_playbook
  DROP COLUMN espera_minutos,
  DROP COLUMN gatilho,
  DROP COLUMN assunto,
  DROP COLUMN dono;
