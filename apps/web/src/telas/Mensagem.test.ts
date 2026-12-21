import { describe, expect, it } from "vitest";
import { avisoDe } from "./Mensagem";

/**
 * `avisoDe` é a regra de leitura do estado da navegação: o texto vem de quem navegou, e a força
 * dele também. O que não vier é **informação** — a severidade não se inventa do texto.
 */
describe("avisoDe", () => {
  it("lê o texto e a severidade que quem navegou escreveu", () => {
    expect(avisoDe({ aviso: "Sua sessão expirou. Entre de novo.", severidade: "atencao" })).toEqual({
      texto: "Sua sessão expirou. Entre de novo.",
      severidade: "atencao",
    });
  });

  it("cai em informação quando a severidade falta ou é desconhecida", () => {
    expect(avisoDe({ aviso: "Senha atualizada." }).severidade).toBe("informacao");
    expect(avisoDe({ aviso: "x", severidade: "roxo" }).severidade).toBe("informacao");
  });

  it("estado ausente devolve vazio, e não 'undefined' na tela", () => {
    expect(avisoDe(null)).toEqual({ texto: "", severidade: "informacao" });
  });
});
