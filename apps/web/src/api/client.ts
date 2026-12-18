import createClient from "openapi-fetch";
import type { paths } from "./schema";

/**
 * Cliente tipado do contrato: URL, método e resposta saem de `schema.d.ts`, gerado de
 * `packages/contracts/openapi.yaml`. Nenhum caminho é digitado à mão aqui.
 *
 * `credentials: "include"` porque a sessão é cookie; em dev o Vite faz proxy de `/api` e
 * `/health`, em produção o binário serve tudo na mesma origem.
 */
const api = createClient<paths>({
  // URL absoluta da própria origem: em dev o Vite faz proxy, em produção o binário serve
  // tudo junto. Absoluta também deixa o cliente testável fora do navegador (Node não
  // resolve URL relativa).
  baseUrl: typeof window === "undefined" ? "http://localhost" : window.location.origin,
  credentials: "include",
});

export type HealthStatus = "ok" | "unavailable";

export async function checkHealth(): Promise<HealthStatus> {
  const { data, response } = await api.GET("/health/ready");
  if (!response.ok || !data) {
    return "unavailable";
  }
  return data.status === "ok" ? "ok" : "unavailable";
}
