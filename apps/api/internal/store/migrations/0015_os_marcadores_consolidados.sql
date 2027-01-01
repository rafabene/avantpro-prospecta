-- +goose Up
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
-- A `0012` não se edita: o texto que ela semeou neste banco é corrigido aqui, como a `0014` faz com o
-- dado da escola que ela preenche. A ordem é a do dado primeiro, o `CHECK` no fim — e o `down` desfaz
-- as três partes.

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

-- +goose Down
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
