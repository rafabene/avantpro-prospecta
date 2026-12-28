import { describe, expect, it, vi } from "vitest";
import type { QueryClient } from "@tanstack/react-query";
import { invalidarEvento } from "./tempoReal";

/** O pedaço do `QueryClient` que a invalidação usa, sem montar o React. */
function cacheFalso() {
  return { invalidateQueries: vi.fn() } as unknown as Pick<QueryClient, "invalidateQueries">;
}

describe("invalidarEvento", () => {
  it("o aviso de recarregar invalida o cache inteiro, sem filtro", () => {
    const cache = cacheFalso();

    invalidarEvento(cache, { tipo: "evento.recarregar" });

    expect(cache.invalidateQueries).toHaveBeenCalledWith();
  });

  it("o evento de conversa invalida a fila e a conversa que ele traz", () => {
    const cache = cacheFalso();

    invalidarEvento(cache, { tipo: "conversa.mensagem", id: "c1" });

    expect(cache.invalidateQueries).toHaveBeenCalledWith({ queryKey: ["conversas"] });
    expect(cache.invalidateQueries).toHaveBeenCalledWith({ queryKey: ["conversa", "c1"] });
    expect(cache.invalidateQueries).toHaveBeenCalledWith({ queryKey: ["mensagens", "c1"] });
  });

  it("o evento de auditoria invalida só a trilha", () => {
    const cache = cacheFalso();

    invalidarEvento(cache, { tipo: "auditoria.registro" });

    expect(cache.invalidateQueries).toHaveBeenCalledTimes(1);
    expect(cache.invalidateQueries).toHaveBeenCalledWith({ queryKey: ["auditoria"] });
  });

  it("o alerta de SLA estourado invalida a fila e as pendências, que também listam a espera útil", () => {
    const cache = cacheFalso();

    invalidarEvento(cache, { tipo: "conversa.sla_estourando", id: "c1" });

    expect(cache.invalidateQueries).toHaveBeenCalledTimes(2);
    expect(cache.invalidateQueries).toHaveBeenCalledWith({ queryKey: ["conversas"] });
    expect(cache.invalidateQueries).toHaveBeenCalledWith({ queryKey: ["pendencias"] });
  });
});
