import { execFileSync } from "node:child_process";
import { readFileSync } from "node:fs";
import { arquivoDoContainer } from "./global-setup";

/**
 * Para o container **do e2e**, e só ele. O Postgres do `make dev` não é tocado — antes, o teardown
 * fazia `docker compose down -v` no mesmo projeto, e era isso que derrubava o banco (e o container)
 * de quem estava trabalhando.
 */
export default async function globalTeardown() {
  try {
    const id = readFileSync(arquivoDoContainer, "utf8").trim();
    execFileSync("docker", ["rm", "-f", id], { stdio: "inherit" });
  } catch {
    // Teardown não falha a suíte: o próximo globalSetup sobe um container novo de qualquer forma.
  }
}
