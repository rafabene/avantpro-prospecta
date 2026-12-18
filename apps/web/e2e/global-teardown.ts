import { execFileSync } from "node:child_process";
import { fileURLToPath } from "node:url";

const raiz = fileURLToPath(new URL("../../..", import.meta.url));

// Derruba o volume: banco de e2e não sobrevive à execução, nem na sua máquina.
export default async function globalTeardown() {
  try {
    execFileSync("docker", ["compose", "down", "-v"], { cwd: raiz, stdio: "inherit" });
  } catch {
    // Teardown não falha a suíte: o próximo globalSetup recria o banco de qualquer forma.
  }
}
