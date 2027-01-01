-- +goose Up
-- A `retomada` deixa de **repetir a pergunta**. O texto fixo perguntava a idade de quem já a tinha
-- respondido — a `boas_vindas` é quem a pergunta primeiro, e o gatilho da retomada ("parou de
-- responder no meio da qualificação") cobre qualquer ponto da conversa, não só o começo. Perguntar o
-- que já foi ouvido faz o lead achar que o sistema não estava prestando atenção.
--
-- Em vez de perguntar, a mensagem **oferece ajuda** — e assim ela serve a qualquer ponto em que a
-- conversa parou, **sem** o progresso da qualificação, que ainda não está modelado (`conversa` guarda
-- o estado, não o passo). É a saída de custo zero, e não fecha a porta da outra: quando o progresso
-- existir (F1.4), a retomada pode voltar a perguntar — a próxima pendente, e não a primeira.
--
-- A `0012` não se edita: o texto que ela semeou neste banco é corrigido aqui.

UPDATE mensagem_playbook
SET texto = 'Oi! Ficou alguma dúvida? Se eu puder ajudar com algo mais, é só me dizer 😊'
WHERE nome = 'retomada';

-- +goose Down
-- Devolve a forma da `0012`, byte a byte.
UPDATE mensagem_playbook
SET texto = $txt$Oi! Fiquei com uma dúvida: qual a idade de quem vai dançar?

Com isso eu já vejo as turmas com vaga e seguro um horário para vocês 😊$txt$
WHERE nome = 'retomada';
