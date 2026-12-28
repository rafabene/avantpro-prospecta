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

function usuarioFalso(email: string) {
  return { id: "0f3b6e5c-0000-4000-8000-000000000001", email, role: "atendente", active: true, last_login_at: null };
}

describe("administração", () => {
  it("listarUsuarios devolve a página, o total e o cursor do envelope", async () => {
    responder(200, {
      data: [
        {
          id: "0f3b6e5c-0000-4000-8000-000000000001",
          email: "ana@escola.test",
          role: "atendente",
          active: true,
          last_login_at: null,
        },
      ],
      meta: { per_page: 20, total: 1, proximo: null },
    });
    const { listarUsuarios } = await importarCliente();

    const pagina = await listarUsuarios({ role: "atendente" });

    expect(pagina.usuarios).toHaveLength(1);
    expect(pagina.usuarios[0]?.email).toBe("ana@escola.test");
    expect(pagina.total).toBe(1);
    expect(pagina.proximo).toBeNull();
  });

  it("listarUsuarios leva o filtro e o cursor na query", async () => {
    const fetchFalso = responder(200, { data: [], meta: { per_page: 20, total: 0, proximo: null } });
    const { listarUsuarios } = await importarCliente();

    await listarUsuarios({ role: "professora", ativo: false }, "cursor-da-pagina");

    const [requisicao] = fetchFalso.mock.calls[0] as unknown as [Request];
    const url = String(requisicao.url ?? requisicao);
    expect(url).toContain("/api/v1/users");
    expect(url).toContain("role=professora");
    expect(url).toContain("ativo=false");
    expect(url).toContain("apos=cursor-da-pagina");
  });

  it("listarUsuarios mostra o texto da API quando o papel não alcança", async () => {
    responder(403, { code: "FORBIDDEN", detail: "Você não tem permissão para esta ação." });
    const { listarUsuarios } = await importarCliente();

    await expect(listarUsuarios()).rejects.toThrow("Você não tem permissão para esta ação.");
  });

  it("criarUsuario devolve a senha temporária, que só aparece uma vez", async () => {
    // A senha é fixture de teste, e como constante: escrita como `temporary_password: "…"`, o
    // varredor de segredo a lê como se fosse uma credencial de verdade no repositório.
    const senhaTemporaria = "senha-temporaria-123";
    responder(201, {
      id: "0f3b6e5c-0000-4000-8000-000000000002",
      email: "nova@escola.test",
      role: "atendente",
      temporary_password: senhaTemporaria,
    });
    const { criarUsuario } = await importarCliente();

    await expect(criarUsuario("nova@escola.test", "atendente")).resolves.toEqual({
      ok: true,
      senhaTemporaria,
    });
  });

  it("criarUsuario devolve o código quando o e-mail já existe", async () => {
    responder(409, { code: "EMAIL_EM_USO", detail: "Este e-mail já está cadastrado." });
    const { criarUsuario } = await importarCliente();

    await expect(criarUsuario("dona@escola.test", "admin")).resolves.toMatchObject({
      ok: false,
      codigo: "EMAIL_EM_USO",
    });
  });

  it("atualizarUsuario manda PATCH na rota do usuário", async () => {
    const fetchFalso = responder(200, {
      id: "0f3b6e5c-0000-4000-8000-000000000001",
      email: "ana@escola.test",
      role: "professora",
      active: true,
      last_login_at: null,
    });
    const { atualizarUsuario } = await importarCliente();

    const resultado = await atualizarUsuario("0f3b6e5c-0000-4000-8000-000000000001", { role: "professora" });

    const [requisicao] = fetchFalso.mock.calls[0] as unknown as [Request];
    expect(requisicao.method).toBe("PATCH");
    expect(String(requisicao.url ?? requisicao)).toContain("/api/v1/users/0f3b6e5c-0000-4000-8000-000000000001");
    expect(resultado).toMatchObject({ ok: true, usuario: { role: "professora" } });
  });

  it("listarTodosOsUsuarios segue o cursor até ele secar, para o filtro da trilha oferecer todos", async () => {
    // A trilha filtra por ator, e oferecer só os vinte primeiros esconderia o resto: quem está
    // fora da primeira página não teria como ser filtrado (ADR-018).
    const paginas = [
      {
        data: Array.from({ length: 20 }, (_, i) => usuarioFalso(`a${i}@escola.test`)),
        meta: { per_page: 20, total: 25, proximo: "cursor-da-primeira-pagina" },
      },
      {
        data: Array.from({ length: 5 }, (_, i) => usuarioFalso(`b${i}@escola.test`)),
        meta: { per_page: 20, total: 25, proximo: null },
      },
    ];
    let chamadas = 0;
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => {
        const corpo = paginas[Math.min(chamadas++, paginas.length - 1)];
        return new Response(JSON.stringify(corpo), { status: 200, headers: { "Content-Type": "application/json" } });
      }),
    );
    const { listarTodosOsUsuarios } = await importarCliente();

    const todos = await listarTodosOsUsuarios();

    expect(todos).toHaveLength(25);
    expect(chamadas).toBe(2);
  });

  it("listarAuditoria leva ator, ação e o cursor na query, e devolve o total", async () => {
    const fetchFalso = responder(200, { data: [], meta: { per_page: 20, total: 45, proximo: null } });
    const { listarAuditoria } = await importarCliente();

    const pagina = await listarAuditoria(
      { ator_id: "0f3b6e5c-0000-4000-8000-000000000001", acao: "user_created" },
      "cursor-da-pagina",
    );

    const [requisicao] = fetchFalso.mock.calls[0] as unknown as [Request];
    const url = String(requisicao.url ?? requisicao);
    expect(url).toContain("/api/v1/auditoria");
    expect(url).toContain("acao=user_created");
    expect(url).toContain("ator_id=0f3b6e5c-0000-4000-8000-000000000001");
    // O cursor é explícito: a trilha não pode viver da primeira página do default.
    expect(url).toContain("apos=cursor-da-pagina");
    expect(pagina.total).toBe(45);
  });
});

describe("inbox", () => {
  const conversa = {
    id: "0190a000-0000-7000-8000-000000000001",
    contato_id: "0190a000-0000-7000-8000-000000000002",
    contato: { id: "0190a000-0000-7000-8000-000000000002", nome: "Maria", telefone: "+5511999999999" },
    estado: "aguardando_humano",
    dono_id: null,
    posse_expira_em: null,
    dono: null,
    ultima_mensagem_em: "2026-12-28T14:00:00Z",
    aguardando_desde: "2026-12-28T13:00:00Z",
  };

  it("listarConversas devolve a página e o total", async () => {
    responder(200, { data: [conversa], meta: { page: 1, per_page: 50, total: 61 } });
    const { listarConversas } = await importarCliente();

    const pagina = await listarConversas();

    expect(pagina.total).toBe(61);
    expect(pagina.conversas[0]?.contato.nome).toBe("Maria");
    expect(pagina.conversas[0]?.estado).toBe("aguardando_humano");
  });

  it("pede a página pedida, com o tamanho de página do front", async () => {
    const fetchFalso = responder(200, { data: [], meta: { page: 2, per_page: 50, total: 51 } });
    const { listarConversas } = await importarCliente();

    await listarConversas(2);

    const [requisicao] = fetchFalso.mock.calls[0] as unknown as [Request];
    const url = String(requisicao.url ?? requisicao);
    expect(url).toContain("/api/v1/conversas");
    expect(url).toContain("page=2");
    expect(url).toContain("per_page=50");
  });

  it("a recusa de papel chega com o código, e não só com o texto", async () => {
    // O `403` é **decisão** da tela — recusa, e não erro —, e a decisão sai do `code`: comparar o
    // texto seria acoplar a tela ao texto curado da API.
    responder(403, { code: "FORBIDDEN", detail: "Você não tem permissão para esta ação." });
    const { ErroDaApi, listarConversas } = await importarCliente();

    await expect(listarConversas()).rejects.toMatchObject({ codigo: "FORBIDDEN" });
    await expect(listarConversas()).rejects.toBeInstanceOf(ErroDaApi);
  });

  it("sem resposta, o código é nosso e o texto é o único genérico do app", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => {
        throw new TypeError("Failed to fetch");
      }),
    );
    const { listarConversas } = await importarCliente();

    await expect(listarConversas()).rejects.toMatchObject({ codigo: "SEM_RESPOSTA" });
  });
});
