import { defineConfig } from "@playwright/test";
import { DSN_DO_E2E } from "./e2e/global-setup";
import { ID_DO_NUMERO, SEGREDO_DO_WEBHOOK, URL_DO_PROVEDOR_FALSO } from "./e2e/canal";

const CI = Boolean(process.env.CI);

/**
 * A porta da API do e2e — **própria**, como o banco (5433). O `make dev` fica na 8080, e sem isto
 * rodar o e2e exigia derrubar a API de quem está trabalhando.
 */
const PORTA_DA_API = "8081";

/**
 * A stack do e2e é o que está em produção: front, API e Postgres. O `globalSetup` recria o
 * banco e aplica migrações antes de qualquer teste; sem isso o e2e passaria com metade da
 * stack desligada, que é pior que não ter e2e.
 */
export default defineConfig({
  testDir: "./e2e",
  globalSetup: "./e2e/global-setup.ts",
  globalTeardown: "./e2e/global-teardown.ts",
  timeout: 30_000,
  expect: { timeout: 10_000 },
  retries: CI ? 1 : 0,
  // O paralelismo é por **arquivo**, e não por caso: dentro de cada arquivo a ordem é preservada,
  // que é o que a fila da inbox precisa, e os arquivos rodam juntos — a exceção é o
  // `conversa.spec.ts`, que declara os próprios casos paralelos. O banco é um só, e quem se
  // isola é o teste — e-mail e contato próprios —, então a concorrência não pede cuidado extra.
  // Quatro é o que o runner da CI tem de núcleo; acima disso o ganho some no barulho da máquina.
  workers: 4,
  reporter: CI ? [["list"], ["html", { open: "never" }]] : "list",
  // Três projetos, e não um: o vazio da fila e o vazio das pendências esperam os outros
  // terminarem. Ambos precisam do banco **sem ninguém criando conversa** — o da fila porque, em
  // paralelo, uma conversa na posse de outro teste responderia `409` no meio do esvaziamento; o das
  // pendências porque a fila que outros casos deixam aberta seria uma pendência dentro do
  // expediente, e o vazio seria corrida com o relógio de parede. A ordem é serial: o `fila-vazia`
  // esvazia a fila, e o `pendencias-vazia` só então assere que nada espera ninguém — depois dele, a
  // lista derivada é vazia por construção.
  projects: [
    { name: "e2e", testIgnore: [/fila-vazia\.spec\.ts/, /pendencias-vazia\.spec\.ts/] },
    { name: "fila-vazia", testMatch: /fila-vazia\.spec\.ts/, dependencies: ["e2e"] },
    { name: "pendencias-vazia", testMatch: /pendencias-vazia\.spec\.ts/, dependencies: ["fila-vazia"] },
  ],
  use: {
    // O front do e2e também tem porta própria (5174): reusar o Vite do `make dev` faria o teste
    // bater na API de desenvolvimento — o acoplamento que a #61 descreve.
    baseURL: "http://localhost:5174",
    trace: "on-first-retry",
    screenshot: "only-on-failure",
    video: "retain-on-failure",
  },
  webServer: [
    {
      // API sobe sem banco (ADR-022): /health/live responde mesmo antes do Postgres aceitar
      // conexão, então o e2e não depende da ordem de inicialização.
      command: "cd ../../apps/api && go run ./cmd/api",
      url: `http://localhost:${PORTA_DA_API}/health/live`,
      // **Sem** reusar: a API de um `make dev` de pé aponta para o banco de desenvolvimento, e o
      // e2e rodaria contra ele — o acoplamento que a #61 descreve.
      reuseExistingServer: false,
      timeout: 90_000,
      // O banco (5433) e a porta (8081) são do e2e, e não do `make dev` (5432 e 8080).
      //
      // O canal é ligado aqui por **um** motivo: sem ele a rota do webhook não existe, e não há
      // como o teste criar conversa. O provedor de verdade não é chamado — a fila não consulta
      // janela —, e o segredo é o combinado com `e2e/canal.ts`. O provedor falso, para as telas que
      // falam com o canal, vem com a #83.
      env: {
        DATABASE_URL: DSN_DO_E2E,
        PORT: PORTA_DA_API,
        WA_PROVIDER: "pilot",
        WA_PHONE_NUMBER_ID: ID_DO_NUMERO,
        WA_WABA_ID: "980198427658004",
        WA_TOKEN: "token-do-canal-no-e2e",
        WA_HMAC_SECRETS: SEGREDO_DO_WEBHOOK,
        // O provedor de verdade é substituído pelo falso: é o único jeito de o envio ser aceito e
        // de o catálogo responder.
        WA_BASE_URL: URL_DO_PROVEDOR_FALSO,
        // O preço do template (#202), para o compositor mostrar o custo antes de confirmar.
        TEMPLATE_COST_MARKETING_CENTS: "35",
        TEMPLATE_COST_UTILITY_CENTS: "8",
        TEMPLATE_COST_AUTHENTICATION_CENTS: "8",
        // A posse da conversa em segundos, e não nos 2 minutos de produção (ADR-005): é o que deixa
        // o e2e provar o TTL e a varredura sem esperar minutos por execução. O front renova um
        // quarto do prazo que recebe, então ele se adapta aos dois valores sem constante de tela —
        // e um caso de posse que dependa de tempo tem margem de sobra sobre os 6 s.
        POSSE_TTL: "5s",
        POSSE_VARREDURA_INTERVALO: "500ms",
      },
    },
    {
      // O provedor falso: o envio precisa de quem **aceite**, e o catálogo e a janela, de quem
      // responda. O adaptador é o de verdade — o que muda é o endereço.
      //
      // A porta é **própria** (8091), como a da API (8081) e a do Vite (5174): o `make dev` sobe o
      // falso na 8090, e as duas na mesma porta exigiriam derrubar o dev para rodar o e2e.
      command: "cd ../../apps/api && go run ./cmd/provedor-falso -porta 8091",
      url: `${URL_DO_PROVEDOR_FALSO}/health`,
      reuseExistingServer: false,
      timeout: 90_000,
    },
    {
      // Porta própria e `strictPort`: se a 5174 estiver ocupada, falhar é melhor do que o Vite
      // escolher outra e o teste bater numa tela que não é a dele.
      command: "npm run dev -- --port 5174 --strictPort",
      url: "http://localhost:5174",
      reuseExistingServer: false,
      timeout: 90_000,
      // O proxy do Vite (vite.config.ts) aponta para a API **do e2e**.
      env: { API_URL: `http://localhost:${PORTA_DA_API}` },
    },
  ],
});
