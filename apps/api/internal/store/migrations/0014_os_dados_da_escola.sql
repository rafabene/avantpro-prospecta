-- +goose Up
-- Os **dados da escola** que já existem: o nome (o `[ESCOLA]`) e o endereço (o `[ENDEREÇO]`). Os outros
-- dez textos ficam vazios — o dado é dela e não o temos (é o que o seed da 0012 deixou dito).
--
-- É a **mesma dívida assumida** do roteiro e do horário: dado da escola no código, e quem a paga é a
-- tela, que o torna editável. A diferença é o motivo: o roteiro é dívida de *onde* o dado mora; estes
-- são dívida de *quando ele chegou* — a escola os escreveria na tela de qualquer forma, e semeá-los faz
-- o banco novo nascer com a escola se apresentando.
--
-- O nome entra **com o artigo** que combina com ele, como o roteiro manda ("`[ESCOLA]` é o nome com o
-- artigo definido que combina com ele — *o Ballet Exemplo*, *a Escola X*"): é assim que ele aparece no
-- texto, e artigo errado soa pior que nome omitido.
--
-- Só preenche **se ainda estiver vazio**: num banco de desenvolvimento em que a escola já escreveu pela
-- tela, a palavra é dela, e a migração não a sobrescreve.
UPDATE texto_da_escola
SET valor = 'o Ballet Cynthia Ramos', updated_at = now()
WHERE marcador = 'ESCOLA' AND valor = '';

UPDATE texto_da_escola
SET valor = 'Rua L3, QD 3, Jardim Europa, Anápolis, Brazil 75094-580', updated_at = now()
WHERE marcador = 'ENDEREÇO' AND valor = '';

-- +goose Down
-- Devolve o vazio do seed — são dados da escola, e reverter a migração é desfazer o que ela escreveu.
UPDATE texto_da_escola
SET valor = '', updated_at = now()
WHERE (marcador = 'ESCOLA'   AND valor = 'o Ballet Cynthia Ramos')
   OR (marcador = 'ENDEREÇO' AND valor = 'Rua L3, QD 3, Jardim Europa, Anápolis, Brazil 75094-580');
