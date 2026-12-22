import { useCallback, useEffect, useRef, useState } from "react";
import { useLocation, useNavigate } from "react-router";

/**
 * As três forças de uma mensagem. A cor é o **papel**, não o valor: o token é do app
 * (`standards/frontend.md`, Severidade).
 */
export type Severidade = "informacao" | "atencao" | "erro";

/**
 * Onde a mensagem mora. É a **âncora** que decide o `role`, nunca a severidade: o que se ancora
 * num formulário **interrompe**; o que se ancora na tela ou numa área **espera**
 * (`standards/frontend.md`, Mensagens).
 */
export type Ancora = "formulario" | "tela" | "area";

const ESTILO: Record<Severidade, string> = {
  informacao: "border-sky-800 bg-sky-950/60 text-sky-200",
  atencao: "border-amber-800/70 bg-amber-950/50 text-amber-200",
  erro: "border-red-900 bg-red-950/50 text-red-300",
};

const PAPEL: Record<Ancora, "alert" | "status"> = {
  formulario: "alert",
  tela: "status",
  area: "status",
};

/**
 * Mensagem é a mensagem **de bloco**: o erro do formulário, a mensagem do sistema e a faixa de
 * degradação. A `ancora` decide onde ela mora e se interrompe; a `severidade`, a força (a cor).
 *
 * O erro de **campo** não passa por aqui: ele é descrito pelo próprio input
 * (`aria-describedby`), colado no campo que falhou. E o texto já diz o que aconteceu, então a cor
 * nunca é o único sinal.
 */
export function Mensagem({
  texto,
  ancora,
  severidade = "informacao",
}: {
  texto: string;
  ancora: Ancora;
  severidade?: Severidade;
}) {
  if (!texto) {
    return null;
  }
  return (
    <p role={PAPEL[ancora]} className={`mt-4 rounded border px-3 py-2 text-sm ${ESTILO[severidade]}`}>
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
  // A rota onde a pessoa **chegou**: a mensagem é daquela tela, e sair dela termina a mensagem.
  const rotaDaChegada = useRef(local.pathname);

  useEffect(() => {
    if (consumido.current) {
      return;
    }
    consumido.current = true;
    navegar(`${local.pathname}${local.search}`, { replace: true, state: null });
  }, [local.pathname, local.search, navegar]);

  const limpar = useCallback(() => setAviso({ texto: "", severidade: "informacao" }), []);

  // Sem isto, a mensagem fica no topo da área pelo resto da sessão: quem trocou a senha continua
  // lendo "Senha atualizada." depois de navegar para outra tela. Ela morre ao sair da tela onde a
  // pessoa chegou — e `limpar` é estável para o efeito não rodar a cada render.
  useEffect(() => {
    if (local.pathname !== rotaDaChegada.current) {
      limpar();
    }
  }, [local.pathname, limpar]);

  return { texto: aviso.texto, severidade: aviso.severidade, limpar };
}
