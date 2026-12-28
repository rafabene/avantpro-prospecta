import { execFileSync } from "node:child_process";
import { fileURLToPath } from "node:url";
import { expect, type Page } from "@playwright/test";
import { DSN_DO_E2E } from "./global-setup";

// apps/web/e2e → raiz do monorepo
const raiz = fileURLToPath(new URL("../../..", import.meta.url));

/** A senha que os testes usam depois de vencer o primeiro acesso. */
export const SENHA_DEFINITIVA = "senha-definitiva-do-e2e";
/** A senha de quem troca a senha pela segunda vez, já fora do primeiro acesso. */
export const SENHA_TROCADA = "senha-trocada-do-e2e";

export type Papel = "admin" | "atendente" | "professora";

/**
 * criarUsuarioDeOperacao cria o usuário pelo **caminho de operação** — o comando de bootstrap —,
 * e não por SQL direto: se o caminho quebrar, o teste quebra, que é o ponto. A senha temporária
 * não fica em lugar nenhum (o banco guarda o hash), então ela é lida da saída do comando, que é
 * onde ela aparece uma única vez.
 *
 * O comando é chamado **direto**, e não pelo alvo `make user-create`: o alvo arrasta `db-up` (pelo
 * `com-banco`), que é o Postgres de **desenvolvimento** — nenhum teste o usa, porque o banco do e2e
 * é o container do `globalSetup`. Com a suíte em paralelo, subir um container que ninguém usa a
 * cada caso é uma corrida de `docker compose up`: os quatro trabalhadores colidem no nome do
 * container, e o `make` sai com erro no meio do teste.
 */
export function criarUsuarioDeOperacao(email: string, papel: Papel = "admin"): string {
  const saida = execFileSync("go", ["run", "./cmd/useradd", "-email", email, "-role", papel], {
    cwd: `${raiz}/apps/api`,
    encoding: "utf8",
    // O DSN vai por ambiente: o comando lê o `.env`, e o `godotenv` não sobrescreve o que já
    // está no ambiente — então o banco do e2e ganha.
    env: { ...process.env, DATABASE_URL: DSN_DO_E2E },
  });
  const senha = saida.match(/senha temporária \(aparece uma vez\): (\S+)/)?.[1];
  if (!senha) {
    throw new Error(`o comando de operação não devolveu a senha temporária:\n${saida}`);
  }
  return senha;
}

/** entrar preenche o login e envia. Sem sessão, a guarda leva para cá. */
export async function entrar(page: Page, email: string, senha: string): Promise<void> {
  await page.goto("/");
  await page.getByLabel("E-mail").fill(email);
  await page.getByLabel("Senha").fill(senha);
  await page.getByRole("button", { name: "Entrar" }).click();
}

/**
 * preencherTroca preenche a tela de troca. `repetida` existe para o caso em que as duas novas não
 * batem — é regra só da tela, e o teste precisa poder provocá-la.
 */
export async function preencherTroca(page: Page, atual: string, nova: string, repetida = nova): Promise<void> {
  await page.getByLabel("Senha atual").fill(atual);
  await page.getByLabel("Senha nova (mínimo 12 caracteres)").fill(nova);
  await page.getByLabel("Repita a senha nova").fill(repetida);
}

/** trocarSenha aperta o botão e espera o resultado. */
export async function trocarSenha(page: Page): Promise<void> {
  await page.getByRole("button", { name: "Trocar senha" }).click();
}

/**
 * expectSenhaAtualizada espera a confirmação do sistema da troca de senha. O texto vai
 * **filtrado** porque a casa de quem atende é a inbox, e ela tem mensagens próprias com o mesmo
 * `role="status"`: sem o filtro, a asserção acharia duas, e quebraria por ambiguidade em vez de
 * por defeito.
 */
export async function expectSenhaAtualizada(page: Page): Promise<void> {
  await expect(page.getByRole("status").filter({ hasText: "Senha atualizada." })).toHaveText("Senha atualizada.");
}

/**
 * sessaoDeAdmin abre uma sessão de admin **do zero**: cria o usuário pelo comando de operação,
 * entra com a senha temporária e vence a troca obrigatória do primeiro acesso.
 *
 * Cada teste tem o seu admin, e é isto que o deixa independente: ninguém depende da ordem de
 * execução nem do estado que outro teste deixou. O custo é um comando de operação por teste.
 */
export async function sessaoDeAdmin(page: Page, email: string): Promise<void> {
  const temporaria = criarUsuarioDeOperacao(email, "admin");
  await entrar(page, email, temporaria);
  await expect(page.getByRole("heading", { name: "Troca de senha" })).toBeVisible();
  await preencherTroca(page, temporaria, SENHA_DEFINITIVA);
  await trocarSenha(page);
  await expectSenhaAtualizada(page);
}

/** sair encerra a sessão pela tela e espera o login. */
export async function sair(page: Page): Promise<void> {
  await page.getByRole("button", { name: "Sair" }).click();
  await expect(page.getByRole("heading", { name: "Entrar" })).toBeVisible();
}

/**
 * chamarComASessao chama a API **com a sessão da página**, como a tela faria: o `fetch` sai da
 * própria origem (o proxy do Vite manda para a API do e2e) e leva o token de CSRF, que o front lê
 * do cookie que a API escreveu para isso. A escrita sem o token responde `INVALID_CSRF`, e a
 * recusa que o teste quer provar é outra — daí o cuidado estar aqui, num lugar só.
 *
 * Serve ao caso que precisa montar o pedido **à mão**, com a sessão da página, em vez de passar pela
 * tela. `cabecalhos` é o que o pedido precisa além do CSRF — hoje, a `Idempotency-Key` do envio, sem
 * a qual a API recusaria por validação antes de olhar a posse, e o teste provaria a recusa errada.
 */
export async function chamarComASessao(
  page: Page,
  metodo: string,
  caminho: string,
  corpo?: unknown,
  cabecalhos?: Record<string, string>,
): Promise<{ status: number; corpo: unknown }> {
  return page.evaluate(
    async ({ metodo, caminho, corpo, cabecalhos }) => {
      const csrf = document.cookie
        .split("; ")
        .find((parte) => parte.startsWith("__Host-csrf="))
        ?.slice("__Host-csrf=".length);
      const resposta = await fetch(caminho, {
        method: metodo,
        headers: {
          "Content-Type": "application/json",
          "X-CSRF-Token": csrf ? decodeURIComponent(csrf) : "",
          ...cabecalhos,
        },
        body: corpo === undefined ? undefined : JSON.stringify(corpo),
      });
      const texto = await resposta.text();
      return { status: resposta.status, corpo: texto ? JSON.parse(texto) : null };
    },
    { metodo, caminho, corpo, cabecalhos },
  );
}
