-- +goose Up
-- O playbook nasce **semeado**: quem abre a tela da escola-piloto encontra o roteiro que ela já pratica, e
-- não um formulário em branco. O texto vem de `negocio/roteiros.md`, que é a fonte — o que se diz e por quê.
--
-- Esta migração é **dívida assumida**, no mesmo tom da `0006` (o horário), e contraria o padrão da casa de
-- propósito em dois pontos: "nenhum dado do cliente no código" e "seed de desenvolvimento separado da
-- migração". O que a justifica é o critério de aceite da #99: **banco novo sobe com o playbook** — um
-- comando deixaria o banco novo vazio e a tela em branco. Quem **paga** a dívida é a **tela do Playbook
-- (#101)**, que devolve o roteiro à escola e o torna editável sem deploy; até lá, mudar o roteiro é
-- migração nova, e esta nunca é editada depois de aplicada.
--
-- O que entra é o **roteiro** — o que se diz, com a categoria de cada envio e os marcadores no meio do
-- texto, que é como a mensagem sai (o motor resolve o marcador no envio) — **e os textos da escola que os
-- marcadores leem**. Os textos entram com o **valor vazio**, e isso é o ponto: o valor é da escola
-- (endereço, duração, formas de pagamento, ...) e não o temos, então semeá-lo seria inventar dado. Com o
-- valor vazio, a regra **"marcador vazio não envia"** (ADR-024, regra 8) mantém a mensagem que usa o
-- marcador **parada** — em silêncio, e não com lacuna — até a escola preencher pela tela (#101). A linha
-- vazia é a lista do que falta preencher, e não um dado falso.
--
-- O dado da escola que **não** é texto (as coordenadas e o link do mapa) fica nulo pelo mesmo motivo. E o
-- que não é config da escola **não** entra em `texto_da_escola`: `[TURMA]` e `[PROFESSORA]` dependem da
-- #102, `[ATENDENTE]` é o usuário da sessão, `[MÊS]` é a data do retorno, `[HORÁRIO DE ATENDIMENTO]` é a
-- #100, e nome, idade, modalidade, dia e horário resolvem do contato, do lead, da turma e do agendamento.
--
-- Idempotência: o seed inteiro é guardado por uma **checagem de existência** do playbook, e não por um
-- `on conflict do nothing` tabela a tabela. O motivo é o id **fixo** da linha única, que é o pai de todo o
-- conteúdo: num banco de desenvolvimento em que a escola já criou o playbook pela API (outro id), o
-- `insert` da linha não faria nada, e o conteúdo cairia numa FK sem pai. A checagem faz o seed **sair de
-- cena** quando já há playbook, o que torna reaplicar seguro; banco novo — o caso do critério de aceite —
-- não tem linha, e recebe o roteiro inteiro.

-- +goose StatementBegin
DO $$
DECLARE
  -- O id da linha única é **fixo**, e é o que o `down` usa para apagar exatamente o que esta migração
  -- criou. O do conteúdo é gerado: fora do banco ele não significa nada — a chave que sobrevive às
  -- edições é o `escolha_id`, e não o id da linha (0010).
  v_playbook constant uuid := '01900000-0000-7000-8000-000000000099';
BEGIN
  -- Já existe playbook: um banco de desenvolvimento onde a escola editou antes desta migração. O seed não
  -- sobrescreve o que é dela (a tela é de quem edita), e a migração não falha.
  IF EXISTS (SELECT 1 FROM playbook) THEN
    RETURN;
  END IF;

  -- A configuração. A faixa da avaliação de adaptação (3..5 anos) e o prazo de retorno (6 meses) são
  -- decisão de produto; as coordenadas e o link do mapa ficam **nulos/vazios** de propósito: (0,0) é
  -- coordenada válida, e um default que mente é pior que a ausência (0009). Quem os preenche é a tela.
  INSERT INTO playbook (id, avaliacao_idade_min, avaliacao_idade_max, retorno_meses)
  VALUES (v_playbook, 3, 5, 6);

  -- As perguntas de qualificação, na ordem do fluxo linear (ADR-024, regra 4): o banco guarda a sequência,
  -- não o grafo. Cada uma **declara o que espera** (regra 5):
  --   * `q_nome` é **aberta** — o nome é texto livre, e aberta não tem fonte nem alternativa;
  --   * `q_modalidade` e `q_horario` são **fechadas de derivado** — as modalidades que o sistema conhece e
  --     as turmas com vaga, que **não se copiam**: quem manda na vaga é a turma (por isso a alternativa da
  --     `q_horario` é `[DIA E HORÁRIO n]`, resolvido do derivado, e não uma linha de `opcao_pergunta`);
  --   * `q_experiencia` é **fechada de lista fixa** — sim/não é decisão de roteiro, e não dado de turma; as
  --     alternativas dela são linhas de `opcao_pergunta`, logo abaixo.
  -- A idade — a primeira pergunta do roteiro — **não** vira linha: ela é feita dentro de `boas_vindas`, e a
  -- qualificação começa no nome.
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

Qual funciona melhor? A aula experimental é gratuita e você conhece a equipe e o espaço no mesmo dia.$txt$,
     'fechada', 'turmas');

  -- As alternativas da `q_experiencia`. O roteiro pergunta "já fez aula de dança antes?" e não enumera as
  -- respostas: o par sim/não e os rótulos são desta migração, e a tela (#101) os edita. O `escolha_id` é a
  -- chave do fluxo — o que o motor manda no menu e recebe de volta em `mensagem.escolha_id` —, e é ele que
  -- sobrevive à edição; o `id` da linha, não.
  INSERT INTO opcao_pergunta (id, pergunta_id, escolha_id, ordem, rotulo)
  SELECT gen_random_uuid(), p.id, 'sim', 1, 'Sim, já fez'
  FROM pergunta p
  WHERE p.playbook_id = v_playbook AND p.nome = 'q_experiencia';

  INSERT INTO opcao_pergunta (id, pergunta_id, escolha_id, ordem, rotulo)
  SELECT gen_random_uuid(), p.id, 'nao', 2, 'Não, é a primeira aula'
  FROM pergunta p
  WHERE p.playbook_id = v_playbook AND p.nome = 'q_experiencia';

  -- Os textos do roteiro, com a **categoria** de cada envio (ADR-024, regra 7) — `service` só dentro da
  -- janela de 24h; `utility` e `marketing` exigem template aprovado (ADR-001) — e os marcadores no corpo,
  -- como a mensagem sai. O roteiro manda na categoria, com duas decisões declaradas:
  --   * as três de **uso humano** não trazem categoria no roteiro ("A categoria é do envio, não do texto"):
  --     `card_planos` e `nao_aprovada` saem do atendente dentro da janela, e ficam `service`;
  --     `retorno_6_meses` é o template exato que sai **sempre** fora da janela, e fica `utility`;
  --   * as quatro perguntas de qualificação **não** estão aqui: o texto delas vive na `pergunta`, e
  --     duplicá-lo num texto do playbook criaria duas verdades sobre a mesma fala.
  INSERT INTO mensagem_playbook (id, playbook_id, nome, texto, categoria) VALUES
  -- Entrada — o bot recebe (service).
    (gen_random_uuid(), v_playbook, 'boas_vindas', $txt$Olá! Que bom que você pensou na gente 💛

Somos [ESCOLA], com Ballet e Jazz para várias idades.

Me conta só uma coisa: qual a idade de quem vai dançar? Se for para você, é só dizer.$txt$, 'service'),
    (gen_random_uuid(), v_playbook, 'boas_vindas_reels', $txt$Oi! Que bom te ver por aqui 🩰 Você veio pelo nosso Reels, né? Seja bem-vindo(a)!

Somos [ESCOLA], com Ballet e Jazz para várias idades.

Me conta só uma coisa: qual a idade de quem vai dançar?$txt$, 'service'),
    (gen_random_uuid(), v_playbook, 'fora_do_horario', $txt$(anexo à resposta) Ah, e o nosso atendimento humano funciona [HORÁRIO DE ATENDIMENTO]. Fora desse horário eu sigo por aqui e a equipe responde na abertura.$txt$, 'service'),
    (gen_random_uuid(), v_playbook, 'aviso_horario_aluno', $txt$Recebemos sua mensagem 😊 O atendimento humano funciona [HORÁRIO DE ATENDIMENTO] — a equipe responde na abertura.$txt$, 'service'),
    (gen_random_uuid(), v_playbook, 'retomada_experimental', $txt$Que bom te ver por aqui de novo, [NOME]! Já vi que vocês fizeram aula com a gente antes 😊

Deixei sua conversa com a nossa equipe para continuar de onde paramos.$txt$, 'service'),

  -- Agendamento — mensagens transacionais, que citam data, endereço e turma (ADR-024, regra 8, parágrafo 2).
    (gen_random_uuid(), v_playbook, 'confirmacao', $txt$Perfeito, [NOME]! Sua aula experimental está marcada para [DATA E HORA], aqui na escola.

Endereço: [ENDEREÇO].

Quem vai receber vocês é [PROFESSORA]. Os responsáveis podem ficar por aqui durante a aula. Se tiver dúvida sobre roupa, me pergunta que eu te digo o que a escola pede para a primeira aula.

Pode chegar com 10 minutos de antecedência. Se precisar remarcar, é só me avisar por aqui. Até lá! 😊$txt$, 'service'),
    (gen_random_uuid(), v_playbook, 'localizacao_agendamento', $txt$Endereço: [ENDEREÇO]. [COMO CHEGAR / PORTARIA].

Vou mandar a localização aqui para você abrir direto no mapa 👇$txt$, 'service'),
    (gen_random_uuid(), v_playbook, 'lembrete_d_menos_1', $txt$Oi, [NOME]! Amanhã é a aula experimental de [NOME DO ALUNO], às [HORÁRIO], aqui na escola.

Endereço: [ENDEREÇO]

Roupa confortável e chegar 10 minutos antes já ajudam bastante. Qualquer imprevisto, me avisa por aqui 😊

[botão: Ver no mapa]$txt$, 'utility'),
    (gen_random_uuid(), v_playbook, 'lembrete_d_0', $txt$Bom dia, [NOME]! Hoje é o dia da aula experimental, às [HORÁRIO].

Ficamos em [ENDEREÇO]. Leve água e venha com roupa confortável — a aula dura cerca de [DURAÇÃO].

[botão: Ver no mapa]

Te esperamos! 😊$txt$, 'utility'),
    (gen_random_uuid(), v_playbook, 'reagendamento_apos_falta', $txt$Oi, [NOME]! Sentimos sua falta ontem — [NOME DO ALUNO] não conseguiu vir na aula de [DIA].

Aconteceu algo que a gente possa ajudar? Se quiser remarcar, me diz o dia e o horário que funcionam melhor que eu vejo a vaga na turma de [MODALIDADE].

É só me responder por aqui 😊$txt$, 'service'),

  -- Pós-aula e fechamento — cortesia e fim anunciado.
    (gen_random_uuid(), v_playbook, 'pos_aula', $txt$Foi ótimo receber [NOME DO ALUNO] hoje 😊

Obrigado por ter vindo conhecer a nossa escola.

Qualquer dúvida sobre turma, horário ou valores, é só me chamar por aqui — quem cuida disso é a nossa equipe, e eu te ajudo a falar com a pessoa certa.$txt$, 'service'),
    (gen_random_uuid(), v_playbook, 'fechamento_gentil', $txt$Imagina 😊 Fico por aqui então.

Se surgir qualquer dúvida sobre horário, turma ou valores, é só me chamar que eu te ajudo a falar com a pessoa certa. E se um dia quiser voltar, a porta fica aberta.$txt$, 'service'),

  -- Exceções — o desvio do roteiro.
    (gen_random_uuid(), v_playbook, 'reencaminhar', $txt$Boa pergunta! Isso quem dá a aula te explica direto. Para eu já reservar: qual desses dois horários funciona melhor, [HORÁRIO 1] ou [HORÁRIO 2]?$txt$, 'service'),
    (gen_random_uuid(), v_playbook, 'escalonamento', $txt$Deixei sua conversa com a nossa equipe — te respondemos por aqui 😊 O atendimento humano funciona [HORÁRIO DE ATENDIMENTO].$txt$, 'service'),
    (gen_random_uuid(), v_playbook, 'retomada', $txt$Oi! Fiquei com uma dúvida: qual a idade de quem vai dançar?

Com isso eu já vejo as turmas com vaga e seguro um horário para vocês 😊$txt$, 'service'),

  -- FAQ e desvios de conteúdo.
    (gen_random_uuid(), v_playbook, 'faq_duracao', $txt$Cada aula dura cerca de [DURAÇÃO]. A aula experimental tem a mesma duração de uma aula normal 😊$txt$, 'service'),
    (gen_random_uuid(), v_playbook, 'faq_vestimenta', $txt$[ORIENTAÇÃO DE VESTIMENTA PARA A PRIMEIRA AULA]. Se quiser, traga uma garrafinha de água.$txt$, 'service'),
    (gen_random_uuid(), v_playbook, 'faq_estacionamento', $txt$[INFORMAÇÃO DE ESTACIONAMENTO E ACESSO].$txt$, 'service'),
    (gen_random_uuid(), v_playbook, 'faq_pagamento', $txt$Aceitamos [FORMAS DE PAGAMENTO]. Os valores e as condições a gente apresenta na aula experimental, junto com o plano que combina com a turma 😊$txt$, 'service'),
    (gen_random_uuid(), v_playbook, 'preco', $txt$Boa pergunta, [NOME]! As turmas de [MODALIDADE] ficam entre [FAIXA DE PREÇO] por mês, dependendo da frequência e do plano.

Na aula experimental eu te mostro o que cabe no horário dela, com o valor fechado.

Quer que eu reserve um horário?$txt$, 'service'),
    (gen_random_uuid(), v_playbook, 'localizacao', $txt$Ficamos em [ENDEREÇO]. [COMO CHEGAR / PORTARIA].

Vou te mandar a localização aqui para facilitar 😊 Se quiser, já reservo uma aula experimental gratuita para você conhecer o espaço e a equipe.$txt$, 'service'),
    (gen_random_uuid(), v_playbook, 'faixa_inexistente', $txt$[NOME], no momento não temos turma de [MODALIDADE] para [IDADE] anos.

Posso anotar o interesse de [NOME DO ALUNO] e te avisar assim que abrirmos uma turma para essa idade?$txt$, 'service'),
    (gen_random_uuid(), v_playbook, 'sem_vaga', $txt$[NOME], no momento as turmas de [MODALIDADE] para [IDADE] anos estão completas 😔

Posso anotar o interesse de [NOME DO ALUNO] e te avisar assim que abrir uma vaga?$txt$, 'service'),
    (gen_random_uuid(), v_playbook, 'abaixo_da_idade_minima', $txt$O ideal para começar com a nossa metodologia é ter 3 anos completos.

Me conta a data de aniversário? A gente faz questão de começar essa vida na dança com um presente nosso no dia do aniversário 🎁$txt$, 'service'),
    (gen_random_uuid(), v_playbook, 'aniversario', $txt$Parabéns, [NOME]! 🎉

Queremos celebrar com você: neste mês, a aula experimental de Ballet ou Jazz é o nosso presente.

É só responder esta mensagem que a gente combina o dia e o horário. Feliz aniversário!$txt$, 'marketing'),

  -- Follow-up — a cadência do lead que compareceu e não matriculou.
    (gen_random_uuid(), v_playbook, 'pergunta_objecao', $txt$Quero te ajudar do jeito certo, [NOME]: o que pesou mais?

1) O valor
2) O horário
3) A distância até a escola
4) Ela ainda está tímida com a ideia$txt$, 'service'),
    (gen_random_uuid(), v_playbook, 'followup_24h', $txt$Oi, [NOME]! Passando para saber se ficou alguma dúvida depois da aula de [NOME DO ALUNO] 😊

Se quiser, eu vejo a vaga e os horários disponíveis para vocês.$txt$, 'service'),
    (gen_random_uuid(), v_playbook, 'objecao_preco', $txt$[NOME], sobre o valor: o que a gente viu na aula continua valendo.

Se o investimento for o ponto agora, me conta o que caberia no orçamento de vocês. Condição especial quem cuida é a direção, então eu levo seu caso e te respondo com o que existir.$txt$, 'service'),
    (gen_random_uuid(), v_playbook, 'objecao_horario', $txt$[NOME], você comentou que o horário era difícil. Consigo procurar outra turma da mesma modalidade e do mesmo nível, em outro dia ou horário.

Quer que eu veja quais estão com vaga?$txt$, 'service'),
    (gen_random_uuid(), v_playbook, 'objecao_timidez', $txt$[NOME], é muito comum a primeira aula dar um frio na barriga 😊

A turma da idade de [NOME DO ALUNO] tem acompanhamento de perto nas primeiras semanas. Se quiser, eu aviso a professora para receber [NOME DO ALUNO] com atenção especial no primeiro dia de aula.

Quer que eu veja a matrícula?$txt$, 'service'),
    (gen_random_uuid(), v_playbook, 'objecao_transporte', $txt$[NOME], sobre chegar até a escola: ficamos em [ENDEREÇO], e [COMO CHEGAR / PORTARIA]. [INFORMAÇÃO DE ESTACIONAMENTO].

Se o deslocamento for o problema, me conta de onde vocês vêm que eu vejo o melhor caminho e os horários que facilitam.$txt$, 'service'),
    (gen_random_uuid(), v_playbook, 'followup_valor', $txt$[NOME], queria te contar uma coisa que nem todo mundo sabe: [DIFERENCIAL DA ESCOLA].

Se fizer sentido para a [NOME DO ALUNO], eu vejo a vaga e os horários para vocês.$txt$, 'marketing'),
    (gen_random_uuid(), v_playbook, 'followup_7d', $txt$[NOME], não quero te deixar sem retorno: se ainda quiser ver a vaga e as condições, é só responder que eu vejo para vocês.

Se não for o momento, encerro por aqui — e a porta fica aberta para quando quiser voltar.$txt$, 'marketing'),

  -- Opt-out.
    (gen_random_uuid(), v_playbook, 'opt_out_total', $txt$Pronto, [NOME]: não vou mais enviar mensagens por aqui. Se um dia quiser voltar, é só me chamar 😊$txt$, 'service'),
    (gen_random_uuid(), v_playbook, 'opt_out_marketing', $txt$Entendido, [NOME]! Não envio mais ofertas por aqui.

Continuo mandando apenas o lembrete da aula quando houver uma marcada. Se preferir não receber nada, é só responder SAIR.$txt$, 'service'),

  -- Versões template, para o agendamento fora da janela de 24h.
    (gen_random_uuid(), v_playbook, 'confirmacao_template', $txt$Olá, [NOME]! Sua aula experimental está confirmada para [DATA E HORA], aqui na escola.

Os responsáveis podem acompanhar. Se precisar remarcar, é só responder esta mensagem.

[botão: Ver no mapa]$txt$, 'utility'),
    (gen_random_uuid(), v_playbook, 'reagendamento_template', $txt$Olá, [NOME]! Sentimos sua falta na aula de [DIA].

Quer remarcar? Responda com o dia e o horário que funcionam melhor que a gente vê a vaga para vocês.$txt$, 'utility'),

  -- Variantes para adolescente (12 anos ou mais).
    (gen_random_uuid(), v_playbook, 'confirmacao_teen', $txt$Perfeito, [NOME]! Sua aula está marcada para [DATA E HORA], aqui na escola.

Endereço: [ENDEREÇO]. [COMO CHEGAR / PORTARIA].

Os responsáveis podem ficar, mas se preferir vir só você, também dá. Chega com 10 minutos de antecedência e traz água.$txt$, 'service'),
    (gen_random_uuid(), v_playbook, 'objecao_timidez_teen', $txt$[NOME], é normal ficar insegura na primeira aula — quase todo mundo fica.

A turma [TURMA] é de [IDADE] anos e a professora acompanha de perto. Quer que eu avise antes que é sua primeira aula?$txt$, 'service'),
    (gen_random_uuid(), v_playbook, 'objecao_preco_teen', $txt$[NOME], sobre o valor: o que a gente viu na aula continua valendo.

Se quem cuida disso é um responsável, me diz que eu falo com ele ou ela — assim você não precisa resolver isso sozinha(o).$txt$, 'service'),

  -- Uso humano — enviadas pelo atendente, nunca pelo bot.
    (gen_random_uuid(), v_playbook, 'card_planos', $txt$[NOME], para a [NOME DO ALUNO] eu recomendo o [PLANO 2], porque [MOTIVO DA RECOMENDAÇÃO].

• [PLANO 1] — [VALOR E CONDIÇÃO]
• [PLANO 2] — [VALOR E CONDIÇÃO]  ← o que eu recomendo
• [PLANO 3] — [VALOR E CONDIÇÃO]

A matrícula na turma [TURMA] garante a vaga. Quer que eu já reserve?

Se quem decide for outra pessoa, me avisa que eu falo com ela junto.$txt$, 'service'),
    (gen_random_uuid(), v_playbook, 'nao_aprovada', $txt$[NOME], obrigada por trazer a [NOME DO ALUNO] hoje 💛

Nesta idade a gente observa muito a adaptação: se a criança já consegue acompanhar os comandos e a rotina da turma. Hoje ela ainda está nesse processo, e isso é comum — não é um problema.

Nossa sugestão é tentar de novo em [MÊS]. Nesse meio tempo, [SUGESTÃO DE ATIVIDADE] pode ajudar bastante.

Quer que eu te avise quando chegar a data?$txt$, 'service'),
    (gen_random_uuid(), v_playbook, 'retorno_6_meses', $txt$Oi, [NOME]! Aqui é [ATENDENTE], da nossa escola 😊

Quando a [NOME DO ALUNO] fez aula com a gente, combinamos de conversar de novo em [MÊS] — chegou a hora!

Ela está com [IDADE] anos agora. Quer marcar uma nova aula ou já falar de matrícula?$txt$, 'utility');

  -- As palavras-chave de **entrada**: o que o bot reconhece no primeiro contato. O roteiro implica duas —
  -- as modalidades que a escola oferece, e a palavra que a `q_modalidade` cita ("quem chegou pela palavra
  -- BALLET não deve ouvir 'Ballet ou Jazz?'") —, e as duas são a mesma resposta do lead. O `[PALAVRA DA
  -- CAMPANHA]` do Reels **não** entra: é o nome que a escola ainda vai dar à campanha, e semear o
  -- marcador literal seria palavra que ninguém escreve. As palavras do **opt-out** (`SAIR`, `PARAR`,
  -- `CANCELAR`, `SEM OFERTAS`) também não: são comando de descadastro de outro mecanismo, e não entrada do
  -- roteiro. Números de teste também não entram — o roteiro não implica nenhum.
  INSERT INTO palavra_chave (id, playbook_id, palavra) VALUES
    (gen_random_uuid(), v_playbook, 'BALLET'),
    (gen_random_uuid(), v_playbook, 'JAZZ');

  -- Os **textos da escola** (0011) que os marcadores dos textos acima leem, um por marcador do conjunto
  -- fechado, todos com o **valor vazio**: o dado é da escola e não o temos (ver o cabeçalho). A linha vazia
  -- não é dado falso — é "existe no produto e ainda não foi escrito" —, e é ela que mantém a mensagem
  -- parada em vez de sair com lacuna (ADR-024, regra 8). A ordem é a da leitura de quem preenche: a
  -- identidade, o endereço e o acesso, a operação da aula, o que a escola tem de diferente, e o comercial.
  -- Os pares `[DIFERENCIAL]`/`[DIFERENCIAL DA ESCOLA]` e as duas formas de estacionamento entram os dois:
  -- são dívida de consolidação registrada, e consolidá-los é renomear os textos, que é outro movimento.
  INSERT INTO texto_da_escola (playbook_id, marcador, valor) VALUES
    (v_playbook, 'ESCOLA', ''),
    (v_playbook, 'ENDEREÇO', ''),
    (v_playbook, 'COMO CHEGAR / PORTARIA', ''),
    (v_playbook, 'INFORMAÇÃO DE ESTACIONAMENTO', ''),
    (v_playbook, 'INFORMAÇÃO DE ESTACIONAMENTO E ACESSO', ''),
    (v_playbook, 'DURAÇÃO', ''),
    (v_playbook, 'ORIENTAÇÃO DE VESTIMENTA PARA A PRIMEIRA AULA', ''),
    (v_playbook, 'SUGESTÃO DE ATIVIDADE', ''),
    (v_playbook, 'DIFERENCIAL', ''),
    (v_playbook, 'DIFERENCIAL DA ESCOLA', ''),
    (v_playbook, 'FORMAS DE PAGAMENTO', ''),
    (v_playbook, 'FAIXA DE PREÇO', '');
END $$;
-- +goose StatementEnd

-- +goose Down
-- O `down` limpa **só o que a 0012 criou**, endereçado pelo id fixo da linha única (e, no conteúdo, pelo
-- `playbook_id`). O que a 0009, a 0010 e a 0011 fizeram — as tabelas, o tipo da pergunta, o índice da linha
-- única e a `texto_da_escola` — continua de pé: reverter o seed **não** é desfazer o playbook como dado.
--
-- A ordem segue as FKs. As alternativas saem pela cascata da `pergunta`, mas o `delete` delas é explícito:
-- é o que nomeia o que a migração criou. A 0012 não semeia número de teste, então `numero_teste` não
-- aparece aqui.
DELETE FROM opcao_pergunta
WHERE pergunta_id IN (SELECT id FROM pergunta WHERE playbook_id = '01900000-0000-7000-8000-000000000099');

DELETE FROM pergunta          WHERE playbook_id = '01900000-0000-7000-8000-000000000099';
DELETE FROM mensagem_playbook WHERE playbook_id = '01900000-0000-7000-8000-000000000099';
DELETE FROM palavra_chave     WHERE playbook_id = '01900000-0000-7000-8000-000000000099';
DELETE FROM texto_da_escola   WHERE playbook_id = '01900000-0000-7000-8000-000000000099';

DELETE FROM playbook WHERE id = '01900000-0000-7000-8000-000000000099';
