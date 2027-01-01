-- +goose Up
-- As decisões de roteiro que mudaram **dado já semeado** — três, e todas mexendo no que a `0012` deixou
-- gravado neste banco:
--
--   I. os **marcadores consolidados**: o vocabulário dos textos da escola encolhe de doze para nove.
--      `SUGESTÃO DE ATIVIDADE` sai — ele só existia para a `nao_aprovada`, que é de **uso humano**, e a
--      sugestão é do **momento**, não da escola: o bot não pode ter uma sugestão enlatada. E
--      `DIFERENCIAL DA ESCOLA` / `INFORMAÇÃO DE ESTACIONAMENTO E ACESSO` são **dois nomes para o mesmo
--      dado**: os textos passam a escrever o nome curto, e as linhas longas **migram** para os curtos;
--
--   II. a **`retomada`** deixa de repetir a idade: o gatilho dela cobre qualquer ponto da conversa, não só
--      o começo, e a `boas_vindas` é quem já perguntou. Quem parou depois de responder ouvia a mesma
--      pergunta outra vez — e a impressão é a de que o sistema não estava prestando atenção;
--
--   III. a **cópia da entrada** deixa de presumir quem dança: as duas boas-vindas saem **antes** de a idade
--      existir, então nenhuma pode presumir quem dança nem quem responde — o `boas_vindas_reels` volta a
--      ter o "se for para você, é só dizer" —, e as variantes de **12 anos ou mais** passam a servir de
--      **12 a 99**, porque o adulto não tem responsável para "ficar por aqui" nem para cuidar do valor.
--
-- É **uma** migração porque é **um movimento só**: o dado que a `0012` semeou e que uma decisão de
-- roteiro mudou. A `0012` não se edita — correção é migração nova —, e o `down` desfaz as três partes,
-- na ordem inversa.

-- Os **marcadores consolidados**: o vocabulário dos textos da escola encolhe de doze para nove. Três
-- marcadores saem, por duas decisões de produto diferentes:
--
--   - `SUGESTÃO DE ATIVIDADE` — ele só existia para a `nao_aprovada`, que é de **uso humano**, e a
--     sugestão é do **momento**, não da escola-padrão: o bot não pode ter uma sugestão enlatada. A
--     linha sai, e a oração que a citava sai do texto com ela;
--   - `DIFERENCIAL DA ESCOLA` e `INFORMAÇÃO DE ESTACIONAMENTO E ACESSO` — **dois nomes para o mesmo
--     dado** (`[DIFERENCIAL]`, `[INFORMAÇÃO DE ESTACIONAMENTO]`); os textos passam a escrever o nome
--     curto, e as linhas longas **migram** para os curtos.
--
-- A ordem é a do dado primeiro, o `CHECK` no fim — e o `down` desfaz as três partes.

-- 1) O valor do longo vai para o curto, e só quando o curto ainda está **vazio**: a palavra que a
--    escola já escreveu no nome curto é dela, e o longo não a sobrescreve.
UPDATE texto_da_escola AS curto
SET valor = longo.valor, updated_at = now()
FROM texto_da_escola AS longo
WHERE curto.marcador = 'DIFERENCIAL'
  AND longo.marcador = 'DIFERENCIAL DA ESCOLA'
  AND curto.playbook_id = longo.playbook_id
  AND curto.valor = ''
  AND longo.valor <> '';

UPDATE texto_da_escola AS curto
SET valor = longo.valor, updated_at = now()
FROM texto_da_escola AS longo
WHERE curto.marcador = 'INFORMAÇÃO DE ESTACIONAMENTO'
  AND longo.marcador = 'INFORMAÇÃO DE ESTACIONAMENTO E ACESSO'
  AND curto.playbook_id = longo.playbook_id
  AND curto.valor = ''
  AND longo.valor <> '';

-- 2) As duas linhas longas e a do removido saem. O valor de `SUGESTÃO DE ATIVIDADE` sai com ele: o
--    marcador deixa o produto, e não há a quem migrá-lo.
DELETE FROM texto_da_escola
WHERE marcador IN ('DIFERENCIAL DA ESCOLA', 'INFORMAÇÃO DE ESTACIONAMENTO E ACESSO', 'SUGESTÃO DE ATIVIDADE');

-- 3) O texto já gravado que citava o marcador longo passa a citar o curto — na mensagem e na pergunta,
--    que também são texto do playbook.
UPDATE mensagem_playbook
SET texto = replace(texto, '[DIFERENCIAL DA ESCOLA]', '[DIFERENCIAL]')
WHERE texto LIKE '%[DIFERENCIAL DA ESCOLA]%';

UPDATE mensagem_playbook
SET texto = replace(texto, '[INFORMAÇÃO DE ESTACIONAMENTO E ACESSO]', '[INFORMAÇÃO DE ESTACIONAMENTO]')
WHERE texto LIKE '%[INFORMAÇÃO DE ESTACIONAMENTO E ACESSO]%';

UPDATE pergunta
SET texto = replace(texto, '[DIFERENCIAL DA ESCOLA]', '[DIFERENCIAL]')
WHERE texto LIKE '%[DIFERENCIAL DA ESCOLA]%';

UPDATE pergunta
SET texto = replace(texto, '[INFORMAÇÃO DE ESTACIONAMENTO E ACESSO]', '[INFORMAÇÃO DE ESTACIONAMENTO]')
WHERE texto LIKE '%[INFORMAÇÃO DE ESTACIONAMENTO E ACESSO]%';

-- 4) A `nao_aprovada` perde a oração que citava a sugestão: o bot não oferece atividade enlatada. O
--    trecho sai com o branco que o separava, e as duas frases viram uma.
UPDATE mensagem_playbook
SET texto = regexp_replace(texto, 'Nesse meio tempo, \[SUGESTÃO DE ATIVIDADE\] pode ajudar bastante\.[[:space:]]*', '', 'g')
WHERE nome = 'nao_aprovada'
  AND texto LIKE '%Nesse meio tempo, [SUGESTÃO DE ATIVIDADE] pode ajudar bastante.%';

-- 5) O `CHECK` acompanha o conjunto de `marcadoresDaEscola` (`playbook.go`), de doze para nove.
ALTER TABLE texto_da_escola DROP CONSTRAINT ck_texto_da_escola_marcador;
ALTER TABLE texto_da_escola ADD CONSTRAINT ck_texto_da_escola_marcador CHECK (marcador IN (
  'ESCOLA',
  'ENDEREÇO',
  'COMO CHEGAR / PORTARIA',
  'INFORMAÇÃO DE ESTACIONAMENTO',
  'DURAÇÃO',
  'ORIENTAÇÃO DE VESTIMENTA PARA A PRIMEIRA AULA',
  'DIFERENCIAL',
  'FORMAS DE PAGAMENTO',
  'FAIXA DE PREÇO'
));

-- A `retomada` deixa de **repetir a pergunta**. O texto fixo perguntava a idade de quem já a tinha
-- respondido — a `boas_vindas` é quem a pergunta primeiro, e o gatilho da retomada ("parou de
-- responder no meio da qualificação") cobre qualquer ponto da conversa, não só o começo. Perguntar o
-- que já foi ouvido faz o lead achar que o sistema não estava prestando atenção.
--
-- Em vez de perguntar, a mensagem **oferece ajuda** — e assim ela serve a qualquer ponto em que a
-- conversa parou, **sem** o progresso da qualificação, que ainda não está modelado (`conversa` guarda
-- o estado, não o passo). É a saída de custo zero, e não fecha a porta da outra: quando o progresso
-- existir (F1.4), a retomada pode voltar a perguntar — a próxima pendente, e não a primeira.

UPDATE mensagem_playbook
SET texto = 'Oi! Ficou alguma dúvida? Se eu puder ajudar com algo mais, é só me dizer 😊'
WHERE nome = 'retomada';

-- Quatro correções de cópia, e todas nascem da mesma pergunta de produto: **quem está do outro lado?**
--
-- 1) `boas_vindas_reels` perdeu, ao ser escrita, a cláusula que a `boas_vindas` tem. As duas saem
--    **antes de a idade existir**, então nenhuma pode presumir quem dança: sem o "se for para você, é
--    só dizer", o adulto que chega pelo Reels — e o adolescente que fala por si — ouve a pergunta como
--    se ela fosse sobre outra pessoa.
--
-- 2) As variantes de 12 anos ou mais (`confirmacao_teen`, `objecao_preco_teen`) falam com um
--    adolescente que **tem** um responsável: "os responsáveis podem ficar" e "se quem cuida disso é um
--    responsável" não valem para quem tem 30 anos. Elas servem a partir de 12, e a cópia passa a falar
--    com **quem vai fazer a aula** — o responsável só entra quando existe.
--
-- 3) "insegura" fala só com a menina, e a insegurança da primeira aula não tem gênero.
--
-- Cirúrgico: o trecho trocado, com guarda, para o que a escola já tiver reescrito em volta ficar como
-- está.

-- 1) A cláusula volta ao Reels, e só se ela ainda não estiver lá.
UPDATE mensagem_playbook
SET texto = replace(texto,
  'qual a idade de quem vai dançar?',
  'qual a idade de quem vai dançar? Se for para você, é só dizer.')
WHERE nome = 'boas_vindas_reels'
  AND texto LIKE '%qual a idade de quem vai dançar?%'
  AND texto NOT LIKE '%Se for para você%';

-- 2) O agendamento e o valor falam com quem vai fazer a aula.
UPDATE mensagem_playbook
SET texto = replace(texto,
  'Os responsáveis podem ficar, mas se preferir vir só você, também dá.',
  'Se quiser, venha com quem te acompanha — ou venha só você, também dá.')
WHERE nome = 'confirmacao_teen'
  AND texto LIKE '%Os responsáveis podem ficar%';

UPDATE mensagem_playbook
SET texto = replace(texto,
  'Se quem cuida disso é um responsável, me diz que eu falo com ele ou ela',
  'Se quem cuida disso não for você, me diga que eu falo com essa pessoa')
WHERE nome = 'objecao_preco_teen'
  AND texto LIKE '%Se quem cuida disso é um responsável%';

-- 3) A insegurança não tem gênero.
UPDATE mensagem_playbook
SET texto = replace(texto,
  'é normal ficar insegura na primeira aula — quase todo mundo fica',
  'é normal sentir insegurança na primeira aula — quase todo mundo sente')
WHERE nome = 'objecao_timidez_teen'
  AND texto LIKE '%é normal ficar insegura%';

-- +goose Down
-- Desfaz as três partes, da última para a primeira. O `CHECK` da `texto_da_escola` volta a doze **antes**
-- de as linhas voltarem: sem isso, o próprio `INSERT` da linha removida seria recusado pela constraint.

-- Devolve a forma da `0012` em cada um dos quatro textos.
UPDATE mensagem_playbook
SET texto = replace(texto,
  'qual a idade de quem vai dançar? Se for para você, é só dizer.',
  'qual a idade de quem vai dançar?')
WHERE nome = 'boas_vindas_reels'
  AND texto LIKE '%Se for para você%';

UPDATE mensagem_playbook
SET texto = replace(texto,
  'Se quiser, venha com quem te acompanha — ou venha só você, também dá.',
  'Os responsáveis podem ficar, mas se preferir vir só você, também dá.')
WHERE nome = 'confirmacao_teen';

UPDATE mensagem_playbook
SET texto = replace(texto,
  'Se quem cuida disso não for você, me diga que eu falo com essa pessoa',
  'Se quem cuida disso é um responsável, me diz que eu falo com ele ou ela')
WHERE nome = 'objecao_preco_teen';

UPDATE mensagem_playbook
SET texto = replace(texto,
  'é normal sentir insegurança na primeira aula — quase todo mundo sente',
  'é normal ficar insegura na primeira aula — quase todo mundo fica')
WHERE nome = 'objecao_timidez_teen';
-- Devolve a forma da `0012`, byte a byte.
UPDATE mensagem_playbook
SET texto = $txt$Oi! Fiquei com uma dúvida: qual a idade de quem vai dançar?

Com isso eu já vejo as turmas com vaga e seguro um horário para vocês 😊$txt$
WHERE nome = 'retomada';
-- Desfaz a consolidação: o `CHECK` volta a doze, as três linhas voltam, e os textos do seed voltam à
-- forma da `0012`. O par é **um dado só**, e o valor dele ficou com o nome curto — que continua
-- existindo depois do `down` —, então o valor não precisa voltar: quem desfaz a consolidação não divide
-- de novo o que já era um. O valor da sugestão sai com o marcador, e o `down` não o inventa.
ALTER TABLE texto_da_escola DROP CONSTRAINT ck_texto_da_escola_marcador;
ALTER TABLE texto_da_escola ADD CONSTRAINT ck_texto_da_escola_marcador CHECK (marcador IN (
  'ESCOLA',
  'ENDEREÇO',
  'COMO CHEGAR / PORTARIA',
  'INFORMAÇÃO DE ESTACIONAMENTO',
  'INFORMAÇÃO DE ESTACIONAMENTO E ACESSO',
  'DURAÇÃO',
  'ORIENTAÇÃO DE VESTIMENTA PARA A PRIMEIRA AULA',
  'SUGESTÃO DE ATIVIDADE',
  'DIFERENCIAL',
  'DIFERENCIAL DA ESCOLA',
  'FORMAS DE PAGAMENTO',
  'FAIXA DE PREÇO'
));

INSERT INTO texto_da_escola (playbook_id, marcador, valor)
SELECT id, 'INFORMAÇÃO DE ESTACIONAMENTO E ACESSO', '' FROM playbook
ON CONFLICT DO NOTHING;

INSERT INTO texto_da_escola (playbook_id, marcador, valor)
SELECT id, 'SUGESTÃO DE ATIVIDADE', '' FROM playbook
ON CONFLICT DO NOTHING;

INSERT INTO texto_da_escola (playbook_id, marcador, valor)
SELECT id, 'DIFERENCIAL DA ESCOLA', '' FROM playbook
ON CONFLICT DO NOTHING;

UPDATE mensagem_playbook
SET texto = replace(texto, '[DIFERENCIAL]', '[DIFERENCIAL DA ESCOLA]')
WHERE nome = 'followup_valor'
  AND texto LIKE '%[DIFERENCIAL]%';

UPDATE mensagem_playbook
SET texto = replace(texto, '[INFORMAÇÃO DE ESTACIONAMENTO]', '[INFORMAÇÃO DE ESTACIONAMENTO E ACESSO]')
WHERE nome = 'faq_estacionamento'
  AND texto LIKE '%[INFORMAÇÃO DE ESTACIONAMENTO]%';

UPDATE mensagem_playbook
SET texto = replace(texto,
  'Nossa sugestão é tentar de novo em [MÊS]. Quer que eu te avise',
  E'Nossa sugestão é tentar de novo em [MÊS]. Nesse meio tempo, [SUGESTÃO DE ATIVIDADE] pode ajudar bastante.\n\nQuer que eu te avise')
WHERE nome = 'nao_aprovada';
