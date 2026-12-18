/** Cliente HTTP mínimo. O cliente gerado do contrato entra em src/api/schema.d.ts. */

export type HealthStatus = "ok" | "unavailable";

export async function checkHealth(): Promise<HealthStatus> {
  const response = await fetch("/health/ready", { credentials: "include" });
  return response.ok ? "ok" : "unavailable";
}
