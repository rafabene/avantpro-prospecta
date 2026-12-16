/** Cliente HTTP mínimo. O cliente gerado do contrato entra em src/api/schema.d.ts. */

export type ResultadoSaude = "ok" | "indisponivel";

export async function verificarSaude(): Promise<ResultadoSaude> {
  const resposta = await fetch("/health/ready", { credentials: "include" });
  return resposta.ok ? "ok" : "indisponivel";
}
