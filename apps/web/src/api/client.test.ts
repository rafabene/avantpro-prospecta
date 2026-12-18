import { afterEach, describe, expect, it, vi } from "vitest";

/**
 * O cliente guarda a referência de `fetch` na criação, então o mock precisa existir antes
 * do import — daí o `resetModules` + import dinâmico em cada teste.
 */
async function importarCliente() {
  vi.resetModules();
  return await import("./client");
}

function responder(status: number, body: unknown) {
  const fetchFalso = vi.fn(async () =>
    new Response(JSON.stringify(body), {
      status,
      headers: { "Content-Type": "application/json" },
    }),
  );
  vi.stubGlobal("fetch", fetchFalso);
  return fetchFalso;
}

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("checkHealth", () => {
  it("devolve ok quando ready responde 200 com status ok", async () => {
    responder(200, { status: "ok", dependencies: { database: "ok", credential: "ok" } });
    const { checkHealth } = await importarCliente();

    await expect(checkHealth()).resolves.toBe("ok");
  });

  it("devolve unavailable quando ready responde 503", async () => {
    responder(503, { status: "fail", dependencies: { database: "fail", credential: "ok" } });
    const { checkHealth } = await importarCliente();

    await expect(checkHealth()).resolves.toBe("unavailable");
  });

  it("devolve unavailable quando a resposta vem sem corpo", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => new Response(null, { status: 200 })));
    const { checkHealth } = await importarCliente();

    await expect(checkHealth()).resolves.toBe("unavailable");
  });

  it("consulta a rota do contrato com cookie", async () => {
    const fetchFalso = responder(200, {
      status: "ok",
      dependencies: { database: "ok", credential: "ok" },
    });
    const { checkHealth } = await importarCliente();

    await checkHealth();

    const [requisicao] = fetchFalso.mock.calls[0] as unknown as [Request];
    expect(String(requisicao.url ?? requisicao)).toContain("/health/ready");
    expect(requisicao.credentials).toBe("include");
  });
});
