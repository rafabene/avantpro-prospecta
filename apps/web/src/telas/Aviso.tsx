import { useEffect, useRef, useState } from "react";
import { useLocation, useNavigate } from "react-router";

/**
 * As três forças de uma mensagem. A cor é o **papel**, não o valor: o token é do app
 * (`standards/frontend.md`, Severidade).
 */
export type Severidade = "informacao" | "atencao" | "erro";

const ESTILO: Record<Severidade, string> = {
  informacao: "border-sky-800 bg-sky-950/60 text-sky-200",
  atencao: "border-amber-800/70 bg-amber-950/50 text-amber-200",
  erro: "border-red-900 bg-red-950/50 text-red-300",
};

/**
 * Aviso é a **mensagem do sistema**: algo que aconteceu antes desta tela e que ela só precisa
 * contar. É diferente do erro de campo, que fica junto do campo e diz o que corrigir.
 *
 * `role="status"` e não `alert`: leitor de tela anuncia o aviso sem interromper o que a pessoa
 * está digitando, e o `alert` fica reservado ao erro do formulário. A `severidade` muda a força
 * (a cor) e **nunca** o `role` — e o texto já diz o que aconteceu, então a cor não é o único sinal.
 */
export function Aviso({
  texto,
  severidade = "informacao",
}: {
  texto: string;
  severidade?: Severidade;
}) {
  if (!texto) {
    return null;
  }
  return (
    <p role="status" className={`mt-4 rounded border px-3 py-2 text-sm ${ESTILO[severidade]}`}>
      {texto}
    </p>
  );
}

/** O que a tela de destino recebe: o texto e a força dele. */
export type AvisoDoEstado = { texto: string; severidade: Severidade };

/**
 * O aviso viaja no **estado** da navegação, e é **texto**: quem navega sabe o que aconteceu (e com
 * que força) e escreve a frase; a tela de destino só conta. Não há chave nem dicionário de
 * mensagens — se houvesse, seria uma segunda fonte para o mesmo texto.
 */
export function avisoDe(estado: unknown): AvisoDoEstado {
  const e = (estado ?? {}) as { aviso?: unknown; severidade?: unknown };
  return {
    texto: typeof e.aviso === "string" ? e.aviso : "",
    severidade: e.severidade === "atencao" || e.severidade === "erro" ? e.severidade : "informacao",
  };
}

/**
 * useAviso lê a mensagem do sistema e a **consome**, que é a regra do padrão:
 *
 * - **apaga o estado do histórico** ao lê-la, para um `F5` não a ressuscitar — `location.state` é
 *   `history.state`, e o navegador o preserva entre recarregamentos (medido);
 * - devolve `limpar` para a tela tirá-la **quando age** (o primeiro envio), para o aviso não
 *   competir com o erro que acabou de aparecer.
 */
export function useAviso() {
  const local = useLocation();
  const navegar = useNavigate();
  const [aviso, setAviso] = useState<AvisoDoEstado>(() => avisoDe(local.state));
  const consumido = useRef(false);

  useEffect(() => {
    if (consumido.current) {
      return;
    }
    consumido.current = true;
    navegar(`${local.pathname}${local.search}`, { replace: true, state: null });
  }, [local.pathname, local.search, navegar]);

  return {
    texto: aviso.texto,
    severidade: aviso.severidade,
    limpar: () => setAviso({ texto: "", severidade: "informacao" }),
  };
}
