## O que mudou

<!-- Uma frase. Se precisar de "e também", provavelmente são dois PRs. -->

## Como testar

<!-- Comando ou passo a passo. -->

## Issue

<!-- Mesmo repositório: `Closes #12` fecha no merge.
     Issue de outro repositório (board do produto): `Refs rafabene/avantpro-architecture#42`
     cria o vínculo, mas NÃO fecha — o fechamento é manual, com a evidência no comentário. -->

## Checklist

- [ ] teste cobre o caminho feliz **e** o caso de recusa
- [ ] rota declara permissão e autoriza o objeto (não só a ação)
- [ ] erro catalogado, se o PR cria um `code` novo
- [ ] migração com `down` testado, se mexeu no banco
- [ ] nenhum segredo, PII ou `mediaLink` em log
- [ ] título no padrão Conventional Commits (vira a mensagem do squash)
- [ ] corpo vincula a issue (`Closes` no mesmo repositório, `Refs owner/repo#N` no board)
