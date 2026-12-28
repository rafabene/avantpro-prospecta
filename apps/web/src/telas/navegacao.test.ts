import { describe, expect, it } from "vitest";
import { alcanca, menuDe, MENU, SECAO_DA_CONVERSA, SECOES } from "./navegacao";

describe("menuDe", () => {
  it("o admin alcança a casa e as duas telas de administração", () => {
    expect(menuDe("admin").map((secao) => secao.rotulo)).toEqual(["Inbox", "Usuários", "Auditoria"]);
  });

  it("o atendente alcança a inbox: o item de Usuários e o de Auditoria não aparecem", () => {
    expect(menuDe("atendente").map((secao) => secao.rotulo)).toEqual(["Inbox"]);
  });

  it("a casa da professora é a tela de boas-vindas, e não a inbox", () => {
    expect(menuDe("professora").map((secao) => secao.rotulo)).toEqual(["Início"]);
  });

  it("sem papel, nada é oferecido", () => {
    expect(menuDe(undefined)).toEqual([]);
  });

  it("a tela da conversa não é item de menu: ela se alcança pela fila", () => {
    expect(MENU).not.toContain(SECAO_DA_CONVERSA);
    expect(menuDe("atendente").map((secao) => secao.caminho)).not.toContain(SECAO_DA_CONVERSA.caminho);
  });
});

describe("alcanca", () => {
  it("é a mesma lista que o menu usa: a seção diz quem entra", () => {
    expect(alcanca("admin", SECOES.usuarios)).toBe(true);
    expect(alcanca("atendente", SECOES.usuarios)).toBe(false);
    expect(alcanca("professora", SECOES.usuarios)).toBe(false);
  });

  it("a inbox é de quem atende, e a casa de boas-vindas é de quem não atende", () => {
    expect(alcanca("admin", SECOES.inbox)).toBe(true);
    expect(alcanca("atendente", SECOES.inbox)).toBe(true);
    expect(alcanca("professora", SECOES.inbox)).toBe(false);

    expect(alcanca("professora", SECOES.inicio)).toBe(true);
    expect(alcanca("atendente", SECOES.inicio)).toBe(false);
  });

  it("as duas seções da casa apontam para a mesma rota", () => {
    expect(SECOES.inbox.caminho).toBe("/");
    expect(SECOES.inicio.caminho).toBe("/");
  });
});
