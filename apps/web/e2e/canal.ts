import { createHmac, randomUUID } from "node:crypto";
import { expect, type APIRequestContext } from "@playwright/test";

/**
 * O canal no e2e: o envelope assinado que entra pela **mesma porta do provedor**
 * (`POST /webhooks/whatsapp`). Não há caminho de teste para criar conversa — a rota do webhook só
 * existe com o canal ligado, e é o `playwright.config.ts` que o liga para esta suíte.
 *
 * O provedor de verdade não é chamado: a fila não consulta janela. As telas que falam com o canal
 * (janela, envio e catálogo) precisam do provedor falso, que é a #83.
 */

/** A API do e2e, na porta própria do `playwright.config.ts` — fora do `make dev`. */
export const URL_DA_API = "http://localhost:8081";

/**
 * O provedor falso (`apps/api/cmd/provedor-falso`), que responde catálogo, janela e envio. É ele
 * que faz o envio ser **aceito** no e2e — o adaptador é o de verdade, e só o endereço muda.
 *
 * A porta é própria, como a da API (8081) e a do Vite (5174): o `make dev` sobe o falso na **8090**,
 * e reusar aquela porta obrigaria a derrubar o dev de quem está trabalhando.
 */
export const URL_DO_PROVEDOR_FALSO = "http://localhost:8091";

/**
 * O segredo combinado com a API de teste (`WA_HMAC_SECRETS`). **Não é credencial**: existe para o
 * envelope assinar aqui e a API conferir lá, e vale só no processo de teste.
 */
export const SEGREDO_DO_WEBHOOK = "segredo-do-webhook-no-e2e";

/** O id do número no provedor, declarado para a API pelo mesmo `playwright.config.ts`. */
export const ID_DO_NUMERO = "123456789012345";

/** O número da escola: é ele que manda o eco quando o atendente responde pelo app. */
const NUMERO_DA_ESCOLA = "5511888888888";

/** A conta WhatsApp Business do envelope. Fictícia, como todo dado do e2e. */
const WABA = "980198427658004";

function emSegundos(quando: Date): number {
  return Math.floor(quando.getTime() / 1000);
}

/** O que uma mensagem precisa para virar conversa no banco. */
export type MensagemDeTeste = {
  /** O telefone do contato, em E.164 — é a identidade dele (ADR-002). */
  telefone: string;
  /** O nome do perfil, quando o canal o informou. */
  nome?: string;
  /** O id da mensagem no provedor; é a chave de deduplicação. */
  wamid: string;
  texto: string;
  /** Quando o **contato** escreveu: é o início da espera que a fila ordena. */
  quando: Date;
};

/**
 * envelopeDeTexto é a mensagem que o contato manda. O `timestamp` é o instante de quem escreveu, e
 * a ingestão usa **ele** como início da espera — é assim que uma mensagem entregue atrasada não
 * ganha lugar melhor na fila.
 */
export function envelopeDeTexto({ telefone, nome, wamid, texto, quando }: MensagemDeTeste) {
  return {
    object: "whatsapp_business_account",
    entry: [
      {
        id: WABA,
        time: emSegundos(quando),
        changes: [
          {
            field: "messages",
            value: {
              messaging_product: "whatsapp",
              metadata: { display_phone_number: NUMERO_DA_ESCOLA, phone_number_id: ID_DO_NUMERO },
              contacts: [{ profile: { name: nome ?? "" }, wa_id: telefone }],
              messages: [
                {
                  from: telefone,
                  id: wamid,
                  timestamp: String(emSegundos(quando)),
                  type: "text",
                  text: { body: texto },
                },
              ],
            },
          },
        ],
      },
    ],
  };
}

/**
 * envelopeDeEco é a resposta que o atendente deu **pelo app**. O eco vira posse humana sem dono
 * conhecido (ADR-005): é o estado que o bot e a cadência consultam para se calar.
 */
export function envelopeDeEco({ telefone, wamid, texto, quando }: MensagemDeTeste) {
  return {
    object: "whatsapp_business_account",
    entry: [
      {
        id: WABA,
        time: emSegundos(quando),
        changes: [
          {
            field: "messages",
            value: {
              messaging_product: "whatsapp",
              metadata: { display_phone_number: NUMERO_DA_ESCOLA, phone_number_id: ID_DO_NUMERO },
              message_echoes: [
                {
                  from: NUMERO_DA_ESCOLA,
                  to: telefone,
                  id: wamid,
                  timestamp: String(emSegundos(quando)),
                  type: "text",
                  text: { body: texto },
                },
              ],
            },
          },
        ],
      },
    ],
  };
}

/**
 * entregar assina o corpo **como ele vai** — o HMAC é do corpo cru, e reserializar o JSON muda os
 * bytes e derruba a assinatura — e exige o `200`: o contrato do webhook só promete "guardado" com
 * esse status, e um `401` de assinatura ou um `500` de ingestão passariam em silêncio no teste.
 */
export async function entregar(request: APIRequestContext, envelope: unknown): Promise<void> {
  const corpo = JSON.stringify(envelope);
  const assinatura = createHmac("sha256", SEGREDO_DO_WEBHOOK).update(corpo).digest("hex");
  const resposta = await request.post(`${URL_DA_API}/webhooks/whatsapp`, {
    headers: {
      "Content-Type": "application/json",
      "x-pilot-status-signature": assinatura,
      // A chave da entrega, como o provedor a manda no cabeçalho (ADR-017).
      "Idempotency-Key": randomUUID(),
    },
    data: corpo,
  });
  expect(resposta.status(), `entrega recusada: ${await resposta.text()}`).toBe(200);
}

/** O que o provedor falso guardou de um envio aceito. */
export type EnvioRecebido = {
  destino: string;
  text?: string;
  template?: string;
  variables?: Record<string, string>;
  chaveDeIdempotencia: string;
  credencialPresente: boolean;
  numeroPresente: boolean;
};

/**
 * enviadosNoProvedor lê o que o provedor falso **aceitou** para aquele número. É a prova de que o
 * envio saiu de verdade: o adaptador é o de verdade, e o que muda no e2e é só o endereço dele.
 *
 * O número é obrigatório na leitura: os casos rodam em paralelo, e a lista de todo mundo faria um
 * caso afirmar o envio do outro.
 */
export async function enviadosNoProvedor(request: APIRequestContext, destino: string): Promise<EnvioRecebido[]> {
  const resposta = await request.get(`${URL_DO_PROVEDOR_FALSO}/controle/enviados?destino=${encodeURIComponent(destino)}`);
  expect(resposta.status(), await resposta.text()).toBe(200);
  const corpo = (await resposta.json()) as {
    data: {
      destinationNumber: string;
      text?: string;
      templateId?: string;
      variables?: Record<string, string>;
      chaveDeIdempotencia: string;
      credencialPresente: boolean;
      numeroPresente: boolean;
    }[];
  };
  return corpo.data.map((e) => ({
    destino: e.destinationNumber,
    text: e.text,
    template: e.templateId,
    variables: e.variables,
    chaveDeIdempotencia: e.chaveDeIdempotencia,
    credencialPresente: e.credencialPresente,
    numeroPresente: e.numeroPresente,
  }));
}

/**
 * limparProvedor zera o que ele recebeu **daquele número**, para o caso afirmar só o que ele mesmo
 * enviou — e sem apagar o que outro caso, em paralelo, ainda vai afirmar.
 */
export async function limparProvedor(request: APIRequestContext, destino: string): Promise<void> {
  const resposta = await request.post(
    `${URL_DO_PROVEDOR_FALSO}/controle/limpar?destino=${encodeURIComponent(destino)}`,
  );
  expect(resposta.status(), await resposta.text()).toBe(200);
}

/**
 * controlarJanela abre e fecha a janela de mensagem livre de **um número** no provedor falso. É o que
 * permite o caso que o produto precisa provar — a janela que fecha no meio da digitação —, e é por
 * número porque no provedor de verdade a janela é do número, não do processo: dois casos em paralelo
 * não podem fechar a janela um do outro.
 */
export async function controlarJanela(request: APIRequestContext, destino: string, aberta: boolean): Promise<void> {
  const resposta = await request.post(`${URL_DO_PROVEDOR_FALSO}/controle/janela`, { data: { destino, aberta } });
  expect(resposta.status(), await resposta.text()).toBe(200);
}
