import { execFileSync } from "node:child_process";
import { writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { fileURLToPath } from "node:url";
import { PostgreSqlContainer } from "@testcontainers/postgresql";
import { EMAIL_DE_TESTE, guardarSenhaTemporaria } from "./usuario";

// apps/web/e2e → raiz do monorepo
const raiz = fileURLToPath(new URL("../../..", import.meta.url));

/**
 * O banco do e2e é um **container descartável**, como o dos testes de integração — e **não** o
 * Postgres do `make dev`. Antes era o mesmo projeto docker, com `docker compose down -v`: rodar o
 * e2e apagava o banco de desenvolvimento e ainda derrubava o container de quem estava trabalhando.
 *
 * A porta é **fixa** porque o Playwright carrega esta config antes de rodar o setup: o `webServer`
 * precisa do DSN no momento em que é lido, e um container em porta aleatória não teria como
 * informá-lo a tempo.
 */
export const DSN_DO_E2E = "postgres://prospecta:prospecta@localhost:5433/prospecta";

/** Onde o teardown (outro processo) acha o container que este setup subiu. */
export const arquivoDoContainer = join(tmpdir(), "prospecta-e2e-container");

/**
 * O DSN vai por **ambiente**: `make migrate-up` e `make user-create` leem o `.env`, e o
 * `godotenv` não sobrescreve o que já está no ambiente — então o container ganha, sem que a
 * configuração local precise mudar.
 */
function rodar(comando: string, args: string[]) {
  execFileSync(comando, args, {
    cwd: raiz,
    stdio: "inherit",
    env: { ...process.env, DATABASE_URL: DSN_DO_E2E },
  });
}

export default async function globalSetup() {
  try {
    execFileSync("docker", ["version"], { stdio: "ignore" });
  } catch {
    throw new Error(
      "e2e precisa de Docker (Postgres em container). Suba o Docker e rode 'make test-e2e' de novo.",
    );
  }

  // A mesma imagem do `docker-compose.yml`: o e2e exercita a stack de produção, e só quem monta o
  // banco muda.
  const container = await new PostgreSqlContainer("postgres:17-alpine")
    .withDatabase("prospecta")
    .withUsername("prospecta")
    .withPassword("prospecta")
    .withExposedPorts({ container: 5432, host: 5433 })
    // O label é o que permite o alvo tirar este container no Ctrl-C: o `globalTeardown` não roda
    // num SIGINT, e sem isso o UI deixaria o Postgres de pé e a porta 5433 presa.
    .withLabels({ "prospecta.e2e": "1" })
    .start();
  writeFileSync(arquivoDoContainer, container.getId());

  rodar("make", ["migrate-up"]);

  const saida = execFileSync("make", ["user-create", `EMAIL=${EMAIL_DE_TESTE}`], {
    cwd: raiz,
    encoding: "utf8",
    env: { ...process.env, DATABASE_URL: DSN_DO_E2E },
  });
  const senha = saida.match(/senha temporária \(aparece uma vez\): (\S+)/)?.[1];
  if (!senha) {
    throw new Error(`o bootstrap não devolveu a senha temporária:\n${saida}`);
  }
  guardarSenhaTemporaria(senha);
}
