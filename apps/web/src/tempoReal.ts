import { useEffect, useState } from "react";
import { useQueryClient, type QueryClient } from "@tanstack/react-query";
import type { components } from "./api/schema";

type EventoTempoReal = components["schemas"]["EventoDeTempoReal"];

/** O que a tela precisa saber da conexão do tempo real. */
export type EstadoDoTempoReal = "conectando" | "conectado" | "desconectado";

/**
 * O que cada tipo de evento invalida no cache. Fora do hook, e sobre a parte do `QueryClient` que
 * importa, para o teste cobrir a regra sem renderizar o `EventSource`.
 */
export function invalidarEvento(
  cache: Pick<QueryClient, "invalidateQueries">,
  evento: EventoTempoReal,
): void {
  switch (evento.tipo) {
    case "conversa.mensagem":
    case "conversa.posse":
    case "conversa.encerrada":
      // A fila muda de ordem e de conteúdo a cada evento de conversa.
      void cache.invalidateQueries({ queryKey: ["conversas"] });
      // As pendências são **derivadas** da fila: assumir ou encerrar tira o item da lista (F0.7),
      // e a tela aberta se atualiza sozinha em vez de esperar um recarregar.
      void cache.invalidateQueries({ queryKey: ["pendencias"] });
      if (evento.id) {
        void cache.invalidateQueries({ queryKey: ["conversa", evento.id] });
        void cache.invalidateQueries({ queryKey: ["mensagens", evento.id] });
      }
      break;
    case "auditoria.registro":
      // O evento da trilha não tem conversa: o que ele atualiza é a própria trilha (#209).
      void cache.invalidateQueries({ queryKey: ["auditoria"] });
      break;
    case "conversa.sla_estourando":
      // O alerta de SLA estourado é do admin (F0.7) e recarrega a fila: o destaque — o campo
      // `sla_estourando` da lista — vem do servidor, já derivado do relógio útil. O detalhe da
      // conversa não o mostra, mas a tela de Pendências lista a espera útil: sem invalidá-la, a
      // conversa **nova** que estoura não aparece sozinha lá.
      void cache.invalidateQueries({ queryKey: ["conversas"] });
      void cache.invalidateQueries({ queryKey: ["pendencias"] });
      break;
    case "evento.recarregar":
      // O servidor avisou que o que perdemos já foi apagado pela retenção: recarregar **tudo** é
      // mais honesto que manter uma tela furada — não é uma conversa só (#205).
      void cache.invalidateQueries();
      break;
  }
}

/** O atraso da primeira reconexão nossa; dobra a cada falha, até o teto. */
const ESPERA_INICIAL = 1000;
const ESPERA_MAXIMA = 30_000;

/**
 * useTempoReal abre o stream de eventos (SSE, ADR-006) e mantém o cache vivo: cada evento
 * **invalida** o que ele mudou, e a tela se atualiza sozinha — é o que aposenta o clicar em
 * "Atualizar".
 *
 * O `EventSource` reconecta sozinho quando a queda é passageira (rede, proxy) e manda o
 * `Last-Event-ID` do último evento visto, de modo que o servidor entrega o que se perdeu, sem
 * repetir. Quando o servidor **recusa** (sessão fora, papel perdido), a conexão fecha de vez e a
 * reconexão passa a ser nossa, com espera crescente. Enquanto está fora, o estado é
 * "desconectado", e a tela avisa que pode estar desatualizada.
 */
export function useTempoReal(): EstadoDoTempoReal {
  const cache = useQueryClient();
  const [estado, setEstado] = useState<EstadoDoTempoReal>("conectando");

  useEffect(() => {
    let parado = false;
    let espera = ESPERA_INICIAL;
    let temporizador: number | undefined;
    let fonte: EventSource | undefined;

    function abrir() {
      if (parado) {
        return;
      }
      fonte = new EventSource("/api/v1/eventos");
      fonte.onopen = () => {
        espera = ESPERA_INICIAL;
        setEstado("conectado");
      };
      fonte.onmessage = (mensagem) => {
        try {
          invalidarEvento(cache, JSON.parse(mensagem.data) as EventoTempoReal);
        } catch {
          // Evento que não é JSON não deveria acontecer: o produtor é o nosso servidor.
        }
      };
      fonte.onerror = () => {
        setEstado("desconectado");
        if (fonte?.readyState === EventSource.CLOSED) {
          // CLOSED é a queda definitiva (o servidor recusou): o navegador não volta sozinho.
          fonte.close();
          temporizador = window.setTimeout(abrir, espera);
          espera = Math.min(espera * 2, ESPERA_MAXIMA);
        }
        // CONNECTING é a queda passageira: o `EventSource` reconecta e reenvia o Last-Event-ID.
      };
    }

    abrir();
    return () => {
      parado = true;
      window.clearTimeout(temporizador);
      fonte?.close();
    };
  }, [cache]);

  return estado;
}
