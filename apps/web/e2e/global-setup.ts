import { execFileSync } from "node:child_process";
import { fileURLToPath } from "node:url";
import { EMAIL_DE_TESTE, guardarSenhaTemporaria } from "./usuario";

// apps/web/e2e → raiz do monorepo
const raiz = fileURLToPath(new URL("../../..", import.meta.url));

function rodar(comando: string, args: string[]) {
  execFileSync(comando, args, { cwd: raiz, stdio: "inherit" });
}

/**
 * Banco recriado a cada execução: e2e que depende de dado que sobrou da rodada anterior
 * passa aqui e falha na CI. Sempre do zero, sempre migrado, e com o usuário criado pelo
 * caminho de bootstrap — se o bootstrap quebrar, o e2e quebra junto.
 */
export default async function globalSetup() {
  try {
    execFileSync("docker", ["version"], { stdio: "ignore" });
  } catch {
    throw new Error(
      "e2e precisa de Docker (Postgres em container). Suba o Docker e rode 'make e2e' de novo.",
    );
  }

  rodar("docker", ["compose", "down", "-v"]);
  rodar("docker", ["compose", "up", "-d", "--wait", "postgres"]);
  rodar("make", ["migrate-up"]);

  const saida = execFileSync("make", ["user-create", `EMAIL=${EMAIL_DE_TESTE}`], {
    cwd: raiz,
    encoding: "utf8",
  });
  const senha = saida.match(/senha temporária \(aparece uma vez\): (\S+)/)?.[1];
  if (!senha) {
    throw new Error(`o bootstrap não devolveu a senha temporária:\n${saida}`);
  }
  guardarSenhaTemporaria(senha);
}
