-- +goose Up
-- O papel das variantes do aluno (#258), na mesma tabela e na mesma forma que a `0002` deu às 42
-- mensagens do seed de então: `dono`, `assunto`, `gatilho` e `espera_minutos` são do roteiro, não do
-- formulário, e é o que o motor de envio consulta antes de mandar.
--
-- Por que aqui, e não na `0002` nem no seed: a `0002` **já foi aplicada**, e o padrão não a edita — a
-- chamada dela casa as mensagens por **nome**, sobre uma lista fixa, e a chave nova não está lá. O seed
-- da `0001` também não resolve sozinho: as quatro colunas só existem a partir da `0002`, e a `0001`
-- roda antes. As variantes são **chaves novas** no seed (o texto, ao lado da mensagem de que são o
-- par), e o papel delas é migração nova.
--
-- Os quatro valores são os da mensagem de que cada variante é o par: é a mesma mensagem no fluxo —
-- mesmo gatilho, mesma espera —, e o que muda é o texto. Por isso a escolha entre as duas não aparece
-- aqui: quem escolhe é o motor (F1.4), pela coluna `lead.quem_escreve`.
--
-- `retorno_6_meses_aluno` é de **equipe**, como a `retorno_6_meses`: o roteiro diz que o bot **nunca**
-- envia as de uso humano, e é o `dono` que o diz ao motor. As outras sete são do bot.
UPDATE mensagem_playbook m
SET dono = v.dono, assunto = v.assunto, gatilho = v.gatilho, espera_minutos = v.espera_minutos
FROM (VALUES
  ('lembrete_d_menos_1_aluno',       'bot',    'Lembrete da véspera — quando o aluno fala por si',                    'agendamento',              NULL),
  ('reagendamento_apos_falta_aluno', 'bot',    'Convite para remarcar depois da falta — quando o aluno fala por si', 'falta_registrada',         2880),
  ('pos_aula_aluno',                 'bot',    'Agradecimento depois da aula — quando o aluno fala por si',           'aula_encerrada',           120),
  ('faixa_inexistente_aluno',        'bot',    'Sem turma para essa idade — quando o aluno fala por si',              'sem_turma',                0),
  ('sem_vaga_aluno',                 'bot',    'Turmas completas — quando o aluno fala por si',                       'sem_vaga',                 0),
  ('followup_24h_aluno',             'bot',    'Retorno no dia seguinte — quando o aluno fala por si',                'ultima_mensagem_do_lead',  1200),
  ('followup_valor_aluno',           'bot',    'O que a escola tem de diferente — quando o aluno fala por si',        'fechamento_sem_matricula', 5760),
  ('retorno_6_meses_aluno',          'equipe', 'Retorno depois dos meses combinados — quando o aluno fala por si',    'retorno_vencido',          0)
) AS v(nome, dono, assunto, gatilho, espera_minutos)
WHERE m.nome = v.nome;

-- +goose Down
-- A variante volta ao default da tabela — do bot, sem título e sem lugar no fluxo —, e a **mensagem
-- fica**: o texto dela é do seed, e não desta migração.
UPDATE mensagem_playbook
SET dono = 'bot', assunto = '', gatilho = NULL, espera_minutos = NULL
WHERE nome IN (
  'lembrete_d_menos_1_aluno',
  'reagendamento_apos_falta_aluno',
  'pos_aula_aluno',
  'faixa_inexistente_aluno',
  'sem_vaga_aluno',
  'followup_24h_aluno',
  'followup_valor_aluno',
  'retorno_6_meses_aluno');
