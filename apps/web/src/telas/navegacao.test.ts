import { describe, expect, it } from "vitest";
import { alcanca, menuDe, SECOES } from "./navegacao";

describe("menuDe", () => {
  it("o admin alcança a casa e as duas telas de administração", () => {
    expect(menuDe("admin").map((secao) => secao.rotulo)).toEqual(["Início", "Usuários", "Auditoria"]);
  });

  it("o atendente alcança só a casa: o item de Usuários não aparece", () => {
    expect(menuDe("atendente").map((secao) => secao.rotulo)).toEqual(["Início"]);
  });

  it("a professora, por enquanto, também só alcança a casa", () => {
    expect(menuDe("professora").map((secao) => secao.rotulo)).toEqual(["Início"]);
  });

  it("sem papel, nada é oferecido", () => {
    expect(menuDe(undefined)).toEqual([]);
  });
});

describe("alcanca", () => {
  it("é a mesma lista que o menu usa: a seção diz quem entra", () => {
    expect(alcanca("admin", SECOES.usuarios)).toBe(true);
    expect(alcanca("atendente", SECOES.usuarios)).toBe(false);
    expect(alcanca("professora", SECOES.usuarios)).toBe(false);
  });

  it("a casa é de todo papel, e de ninguém sem papel", () => {
    expect(alcanca("atendente", SECOES.inicio)).toBe(true);
    expect(alcanca("professora", SECOES.inicio)).toBe(true);
    expect(alcanca(undefined, SECOES.inicio)).toBe(false);
  });
});
