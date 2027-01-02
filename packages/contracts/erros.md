# Catálogo de erros

A lista dos `code` da API. A **convenção** — formato `DOMINIO_MOTIVO`, idioma do identificador,
regra de rename e como adicionar — vive no padrão
[`standards/catalogo-de-erros.md`](https://github.com/rafabene/avantpro-architecture/blob/main/standards/catalogo-de-erros.md),
do repositório de arquitetura.

O que **esta** tabela decide: o `code`, o status HTTP e se vale tentar de novo. O front faz
`switch` no `code`; a coluna `Do provedor` é a tradução, e vale só depois que a ingestão existir.

## Acesso

| Código | HTTP | Retry | Quando | Do provedor |
| --- | --- | --- | --- | --- |
| `UNAUTHENTICATED` | 401 | não | sem sessão ou sessão expirada | — |
| `INVALID_PASSWORD` | 401 | não | troca de senha com a senha atual errada | — |
| `FORBIDDEN` | 403 | não | papel sem a ação | — |
| `TEMPORARY_PASSWORD_EXPIRED` | 403 | não | primeiro acesso vencido, senha temporária ainda em uso | — |
| `INVALID_CSRF` | 403 | não | token de formulário inválido | — |
| `INVALID_ORIGIN` | 403 | não | mutação vinda de origem fora da allowlist | — |
| `TOO_MANY_ATTEMPTS` | 429 | sim, após espera | limite de login atingido | — |
| `EMAIL_EM_USO` | 409 | não | criar usuário com e-mail já cadastrado | — |
| `AUTO_DESATIVACAO` | 422 | não | admin tentando desativar a própria conta | — |
| `ULTIMO_ADMIN` | 409 | não | a mudança deixaria o sistema sem nenhum admin ativo | — |

## Conversa e atendimento

| Código | HTTP | Retry | Quando | Do provedor |
| --- | --- | --- | --- | --- |
| `POSSE_DE_OUTRO` | 409 | não | outro atendente assumiu a conversa, ou ela está com o bot | — |
| `SEM_POSSE` | 409 | não | liberar, renovar ou enviar em conversa que ninguém tem — a posse expirou ou não foi assumida | — |
| `CONVERSA_ENCERRADA` | 409 | não | assumir ou enviar em conversa encerrada | — |
| `JANELA_FECHADA` | 409 | não | fora da janela de 24h — é preciso usar template | `META_OUTSIDE_24H_WINDOW`, `FLOW_WINDOW_CLOSED`, `SERVICE_WINDOW_CLOSED` |
| `TEMPLATE_NAO_APROVADO` | 422 | não | template fora do catálogo enviável, ou sem aprovação do provedor | `META_TEMPLATE_NOT_APPROVED`, `TEMPLATE_NOT_FOUND` |
| `OPT_OUT_ATIVO` | 409 | não | contato pediu para não receber | — |
| `CLIENTE_SEM_OPT_IN` | 422 | não | marketing sem evidência de consentimento | — |

## Política da escola

| Código | HTTP | Retry | Quando | Do provedor |
| --- | --- | --- | --- | --- |
| `HORARIO_INVALIDO` | 422 | não | faixa de atendimento que não começa antes de terminar, ou fora de 0..1440 | — |
| `HORARIO_SOBREPOSTO` | 422 | não | duas faixas do mesmo dia se sobrepõem — o expediente seria ambíguo | — |

## Playbook

| Código | HTTP | Retry | Quando | Do provedor |
| --- | --- | --- | --- | --- |
| `PLAYBOOK_INVALIDO` | 422 | não | invariante do roteiro ferida — palavra-chave ambígua, marcador desconhecido, categoria ausente ou inválida, ordem ou nome repetidos, fonte/tipo incoerentes, alternativa indevida, faixa, prazo ou mapa —, com os campos em `errors[]` | — |

## Qualificação

| Código | HTTP | Retry | Quando | Do provedor |
| --- | --- | --- | --- | --- |
| `QUEM_ESCREVE_INVALIDO` | 422 | não | `quem_escreve` fora do conjunto fechado (`aluno`, `responsavel`) — o valor de fora do domínio, com os campos em `errors[]` | — |
| `DONO_INVALIDO` | 422 | não | dono do lead que não existe, está desativado ou não atende, com o campo em `errors[]` | — |

## Agenda

| Código | HTTP | Retry | Quando | Do provedor |
| --- | --- | --- | --- | --- |
| `TURMA_SEM_VAGA` | 409 | não | capacidade esgotada | — |
| `ALUNO_JA_AGENDADO` | 409 | não | já existe agendamento ativo | — |
| `TRANSICAO_INVALIDA` | 422 | não | mudança de estado que a máquina não permite | — |
| `DATA_NO_PASSADO` | 422 | não | agendamento retroativo | — |
| `AVALIACAO_OBRIGATORIA` | 422 | não | faixa etária que exige avaliação de adaptação | — |

## Cadência

| Código | HTTP | Retry | Quando | Do provedor |
| --- | --- | --- | --- | --- |
| `IDEMPOTENCY_CONFLICT` | 409 | não | mesma chave de idempotência com corpo diferente | — |
| `JOB_ALREADY_RUN` | 409 | não | follow-up já enviado para esta janela | — |
| `TETO_DE_TEMPLATE` | 429 | sim, no próximo dia | limite diário de template atingido | — |

## Integração

| Código | HTTP | Retry | Quando | Do provedor |
| --- | --- | --- | --- | --- |
| `CHANNEL_UNAVAILABLE` | 503 | sim | número desconectado, ou canal não ligado | `number.disconnected`, `WHATSAPP_INSTANCE_NOT_CONNECTED`, `NUMBER_NOT_FOUND_REMOVED` |
| `PROVIDER_UNAVAILABLE` | 503 | sim | timeout ou 5xx do provedor; também a recusa definitiva sem tradução, que vai para o log | `timeout`, `5xx` |
| `INVALID_SIGNATURE` | 401 | não | assinatura do webhook não confere | — |
| `MEDIA_UNREACHABLE` | 422 | não | download falhou ou o tipo não é permitido | — |

## Dados e validação

| Código | HTTP | Retry | Quando | Do provedor |
| --- | --- | --- | --- | --- |
| `VALIDATION_FAILED` | 400 | não | JSON inválido ou tipo errado | — |
| `REQUIRED_FIELD` | 422 | não | falta campo exigido pelo domínio | — |
| `NOT_FOUND` | 404 | não | inexistente ou invisível ao papel | — |
| `VERSION_CONFLICT` | 409 | não | registro mudou desde a leitura | — |
| `PAYLOAD_TOO_LARGE` | 413 | não | corpo acima do limite que a rota aceita | — |

## Falha interna

| Código | HTTP | Retry | Quando | Do provedor |
| --- | --- | --- | --- | --- |
| `INTERNAL` | 500 | não | bug do servidor; a resposta não carrega detalhe interno | — |

## O que não é erro

Código do provedor que **não** vira erro nosso: é esperado, e tratá-lo como falha marcaria a
conversa errada. A entrega responde `200` com `warn`.

| Código do provedor | Quando |
| --- | --- |
| `131060` | mensagem não suportada; esperada na primeira mensagem de um contato novo, e a Meta reenvia |

## Notas de tradução

- A coluna `Do provedor` carrega **códigos e eventos** — dois espaços de nome. Quem traduz decide o
  que fazer com cada um: recusa vira resposta, evento vira estado e alerta.
- **A mesma causa tem um código por capacidade.** O envio livre, o Flow e a lista/carrossel batem
  na mesma janela de 24h e voltam com nomes diferentes — por isso `JANELA_FECHADA` lista três. A
  lista é explícita de propósito: oito códigos do provedor têm `WINDOW` no nome e significam outra
  coisa (prazo para apagar, reenviar, restaurar; janela de consulta de mensagens), então prefixo
  não serve.
- **Código genérico do provedor não basta para traduzir**: `NUMBER_BLOCKED` é "não dá para enviar
  agora" e o `reason` diz por quê. Cobrança não paga (`extra_charge_unpaid`) não melhora com
  repetição, ao contrário do `CHANNEL_UNAVAILABLE`, que é retentável — então ele entra na coluna
  quando o motivo for tratado, e não antes.
