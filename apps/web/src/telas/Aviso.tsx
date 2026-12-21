import { useEffect, useRef, useState } from "react";
import { useLocation, useNavigate } from "react-router";

/**
 * Aviso é a **mensagem do sistema**: algo que aconteceu antes desta tela e que ela só precisa
 * contar. É diferente do erro de campo, que fica junto do campo e diz o que corrigir.
 *
 * `role="status"` e não `alert`: leitor de tela anuncia o aviso sem interromper o que a pessoa
 * está digitando, e o `alert` fica reservado ao erro do formulário.
 */
export function Aviso({ texto }: { texto: string }) {
  if (!texto) {
    return null;
  }
  return (
    <p
      role="status"
      className="mt-4 rounded border border-sky-800 bg-sky-950/60 px-3 py-2 text-sm text-sky-200"
    >
      {texto}
    </p>
  );
}

/**
 * O aviso viaja no **estado** da navegação, e é **texto**: quem navega sabe o que aconteceu e
 * escreve a frase; a tela de destino só conta. Não há chave nem dicionário de mensagens — se
 * houvesse, seria uma segunda fonte para o mesmo texto (`standards/frontend.md`, Mensagens).
 */
export function avisoDe(estado: unknown): string {
  const texto = (estado as { aviso?: unknown } | null)?.aviso;
  return typeof texto === "string" ? texto : "";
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
  const [texto, setTexto] = useState(() => avisoDe(local.state));
  const consumido = useRef(false);

  useEffect(() => {
    if (consumido.current) {
      return;
    }
    consumido.current = true;
    navegar(`${local.pathname}${local.search}`, { replace: true, state: null });
  }, [local.pathname, local.search, navegar]);

  return { texto, limpar: () => setTexto("") };
}
