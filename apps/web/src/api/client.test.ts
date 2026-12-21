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
  // `204` não aceita corpo: `new Response("null", { status: 204 })` estoura.
  const corpo = body === null ? null : JSON.stringify(body);
  const fetchFalso = vi.fn(async () =>
    new Response(corpo, { status, headers: { "Content-Type": "application/json" } }),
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

describe("CSRF", () => {
  it("manda o token da sessão na mutação", async () => {
    vi.stubGlobal("document", { cookie: "__Host-csrf=token_1; outra=2" });
    const fetchFalso = responder(204, null);
    const { sair } = await importarCliente();

    await sair();

    const [requisicao] = fetchFalso.mock.calls[0] as unknown as [Request];
    expect(new Headers(requisicao.headers).get("X-CSRF-Token")).toBe("token_1");
  });

  it("não manda o token em leitura, que não passa por CSRF", async () => {
    vi.stubGlobal("document", { cookie: "__Host-csrf=token_1" });
    const fetchFalso = responder(200, {
      status: "ok",
      dependencies: { database: "ok", credential: "ok" },
    });
    const { checkHealth } = await importarCliente();

    await checkHealth();

    const [requisicao] = fetchFalso.mock.calls[0] as unknown as [Request];
    expect(new Headers(requisicao.headers).get("X-CSRF-Token")).toBeNull();
  });

  it("manda sem o cabeçalho quando ainda não há cookie, que é o caso do login", async () => {
    vi.stubGlobal("document", { cookie: "" });
    const fetchFalso = responder(201, null);
    const { entrar } = await importarCliente();

    await entrar("ana@escola.test", "senha-de-teste-123");

    const [requisicao] = fetchFalso.mock.calls[0] as unknown as [Request];
    expect(new Headers(requisicao.headers).get("X-CSRF-Token")).toBeNull();
  });

  it("devolve o texto do corpo quando o login é recusado", async () => {
    vi.stubGlobal("document", { cookie: "" });
    responder(429, {
      code: "TOO_MANY_ATTEMPTS",
      detail: "Muitas tentativas. Espere um pouco e tente de novo.",
    });
    const { entrar } = await importarCliente();

    await expect(entrar("ana@escola.test", "senha-de-teste-123")).resolves.toEqual({
      ok: false,
      codigo: "TOO_MANY_ATTEMPTS",
      mensagem: "Muitas tentativas. Espere um pouco e tente de novo.",
      campos: [],
    });
  });

  it("traz o erro de campo com onde e o que dizer", async () => {
    vi.stubGlobal("document", { cookie: "" });
    responder(400, {
      code: "VALIDATION_FAILED",
      title: "Dados inválidos",
      errors: [{ field: "email", code: "REQUIRED", message: "Informe o e-mail" }],
    });
    const { entrar } = await importarCliente();

    const resultado = await entrar("ana@escola.test", "senha-de-teste-123");
    expect(resultado).toMatchObject({
      ok: false,
      campos: [{ field: "email", message: "Informe o e-mail" }],
    });
  });

  it("sem resposta, o texto e a marca são nossos", async () => {
    vi.stubGlobal("document", { cookie: "" });
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => {
        throw new TypeError("Failed to fetch");
      }),
    );
    const { entrar } = await importarCliente();

    const resultado = await entrar("ana@escola.test", "senha-de-teste-123");
    expect(resultado).toMatchObject({ ok: false, codigo: "SEM_RESPOSTA" });
    if (!resultado.ok) {
      expect(resultado.mensagem).toContain("Não foi possível falar com a API");
    }
  });
});

describe("quemSouEu", () => {
  it("devolve null sem sessão, porque isso é estado e não erro", async () => {
    responder(401, { code: "UNAUTHENTICATED" });
    const { quemSouEu } = await importarCliente();

    await expect(quemSouEu()).resolves.toBeNull();
  });

  it("devolve quem entrou, com a marca de senha temporária", async () => {
    responder(200, {
      id: "0f3b6e5c-0000-4000-8000-000000000001",
      email: "ana@escola.test",
      role: "atendente",
      must_change_password: true,
    });
    const { quemSouEu } = await importarCliente();

    await expect(quemSouEu()).resolves.toEqual({
      id: "0f3b6e5c-0000-4000-8000-000000000001",
      email: "ana@escola.test",
      role: "atendente",
      must_change_password: true,
    });
  });
});
