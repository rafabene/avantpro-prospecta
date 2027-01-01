-- +goose Up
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
-- A `0012` não se edita: os textos que ela semeou neste banco são corrigidos aqui, e **cirurgicamente**
-- — o trecho trocado, com guarda, para o que a escola já tiver reescrito em volta ficar como está.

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
