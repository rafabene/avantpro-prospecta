import createClient, { type Middleware } from "openapi-fetch";
import type { components, paths } from "./schema";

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

export type Sessao = components["schemas"]["Me"];

/**
 * O synchronizer token vive na sessão, no servidor, e o front o reenvia em claro. O valor é
 * lido do cookie que a API escreve para isso — o `__Host-csrf` **não** é HttpOnly justamente
 * para o front poder lê-lo. Mutação autenticada sem este cabeçalho responde `403 INVALID_CSRF`.
 *
 * Leitura não passa por CSRF, e o login também não: ele é público, e contra login CSRF quem
 * protege é a conferência de `Origin`, que o navegador manda sozinho (ADR-018).
 */
const comCSRF: Middleware = {
  onRequest({ request }) {
    if (request.method !== "GET" && request.method !== "HEAD") {
      const token = lerCookie("__Host-csrf");
      if (token) {
        request.headers.set("X-CSRF-Token", token);
      }
    }
    return request;
  },
};
api.use(comCSRF);

/** lerCookie devolve o valor do cookie pelo nome, ou vazio. Fora do navegador (teste em Node) não há cookie. */
export function lerCookie(nome: string): string {
  if (typeof document === "undefined") {
    return "";
  }
  for (const parte of document.cookie.split(";")) {
    const [chave, ...resto] = parte.trim().split("=");
    if (chave === nome) {
      return decodeURIComponent(resto.join("="));
    }
  }
  return "";
}

export type HealthStatus = "ok" | "unavailable";

export async function checkHealth(): Promise<HealthStatus> {
  const { data, response } = await api.GET("/health/ready");
  if (!response.ok || !data) {
    return "unavailable";
  }
  return data.status === "ok" ? "ok" : "unavailable";
}

/**
 * quemSouEu pergunta quem está na sessão. `null` para `401` porque "sem sessão" é **estado**,
 * e não falha: é o que a guarda de rota lê para decidir entre a tela e o login.
 */
export async function quemSouEu(): Promise<Sessao | null> {
  const { data, response } = await api.GET("/api/v1/users/me");
  if (response.status === 401) {
    return null;
  }
  if (!response.ok || !data) {
    throw new Error("não foi possível consultar a sessão");
  }
  return data;
}

/** entrar cria a sessão. Em falha devolve o `code` do catálogo, para a tela decidir o texto. */
export async function entrar(email: string, password: string) {
  const { error, response } = await api.POST("/api/v1/login", { body: { email, password } });
  if (response.ok) {
    return { ok: true as const };
  }
  return { ok: false as const, codigo: codigoDoErro(error) };
}

export async function sair(): Promise<void> {
  await api.DELETE("/api/v1/logout");
}

export async function trocarSenha(current_password: string, password: string) {
  const { error, response } = await api.PUT("/api/v1/users/me/password", {
    body: { current_password, password },
  });
  if (response.ok) {
    return { ok: true as const };
  }
  return { ok: false as const, codigo: codigoDoErro(error) };
}

/**
 * codigoDoErro lê o `code` do corpo que o cliente **já** desserializou. Ler a `Response` de novo
 * não funciona — o corpo é consumido uma vez só —, e o sintoma seria cruel: todo erro viraria
 * "não foi possível agora", inclusive "muitas tentativas" e "senha inválida".
 */
function codigoDoErro(error: unknown): string {
  if (error && typeof error === "object" && "code" in error) {
    const codigo = (error as { code?: unknown }).code;
    if (typeof codigo === "string") {
      return codigo;
    }
  }
  return "INTERNAL";
}
