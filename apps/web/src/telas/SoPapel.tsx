import type { ReactNode } from "react";
import { useSessao } from "../sessao";
import { ROTULO_DO_PAPEL } from "./dicionario";
import { Mensagem } from "./Mensagem";
import { alcanca, type Secao } from "./navegacao";

/**
 * SoPapel é a porteira de uma tela: quem não alcança vê **a recusa**, e não um erro.
 *
 * É a ADR-018 na prática. A UI esconde o que já é proibido — o item nem aparece no menu —, e esta
 * porteira cobre quem chega pela URL. A decisão de verdade continua sendo do servidor: a rota da
 * API responde `403` se alguém chamar direto, e a tela não é a barreira.
 */
export function SoPapel({ secao, children }: { secao: Secao; children: ReactNode }) {
  const sessao = useSessao();
  if (!alcanca(sessao.data?.role, secao)) {
    return <RecusaDePapel secao={secao} />;
  }
  return <>{children}</>;
}

/**
 * RecusaDePapel é a recusa de quem chegou sem alcançar. Ela também serve à tela que descobre a
 * recusa **depois** de montada — o papel que mudou no servidor com a página aberta: a API responde
 * `403`, e o que a pessoa vê é a mesma recusa, e não um erro.
 */
export function RecusaDePapel({ secao }: { secao: Secao }) {
  return (
    <>
      <h1 className="text-2xl font-semibold">{secao.rotulo}</h1>
      <Mensagem
        ancora="tela"
        severidade="atencao"
        texto={`Esta área é ${deQuem(secao.papeis)}. A sua conta não alcança.`}
      />
    </>
  );
}

/** deQuem nomeia os papéis por extenso: "do papel Administrador", "dos papéis Atendente e ...". */
function deQuem(papeis: Secao["papeis"]): string {
  const rotulos = papeis.map((papel) => ROTULO_DO_PAPEL[papel]);
  if (rotulos.length === 1) {
    return `do papel ${rotulos[0]}`;
  }
  return `dos papéis ${rotulos.slice(0, -1).join(", ")} e ${rotulos[rotulos.length - 1]}`;
}
