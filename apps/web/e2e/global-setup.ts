import { execFileSync } from "node:child_process";
import { fileURLToPath } from "node:url";

// apps/web/e2e → raiz do monorepo
const raiz = fileURLToPath(new URL("../../..", import.meta.url));

function rodar(comando: string, args: string[]) {
  execFileSync(comando, args, { cwd: raiz, stdio: "inherit" });
}

/**
 * Banco recriado a cada execução: e2e que depende de dado que sobrou da rodada anterior
 * passa aqui e falha na CI. Sempre do zero, sempre migrado.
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
}
