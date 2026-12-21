import { readFileSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

/**
 * O usuário do e2e nasce pelo **caminho de operação** — o comando de bootstrap —, e não por SQL
 * direto: se o caminho quebrar, o e2e quebra, que é o ponto. A senha temporária passa do
 * `globalSetup` para o teste por arquivo, porque ela não é gravada em lugar nenhum (o banco
 * guarda o hash) e o processo do teste não a veria de outro jeito.
 */
export const EMAIL_DE_TESTE = "e2e@escola.test";
export const SENHA_DEFINITIVA = "senha-definitiva-do-e2e";

const arquivoDaTemporaria = join(tmpdir(), "prospecta-e2e-senha-temporaria");

export function guardarSenhaTemporaria(senha: string) {
  writeFileSync(arquivoDaTemporaria, senha, { mode: 0o600 });
}

export function lerSenhaTemporaria(): string {
  return readFileSync(arquivoDaTemporaria, "utf8").trim();
}
