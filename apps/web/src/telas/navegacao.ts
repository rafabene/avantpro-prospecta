import type { Papel } from "../api/client";
import { PAPEIS } from "./dicionario";

/**
 * A navegação da área autenticada, em **dados**: uma linha por tela, com quem a alcança.
 *
 * A mesma lista serve ao menu e à porteira da rota. Duas listas dizendo a mesma verdade é o que faz
 * o item aparecer para quem não pode entrar — ou sumir para quem pode.
 *
 * O papel de cada tela vem da [ADR-018]: o atendimento é do admin e do atendente; turmas, playbook
 * e métricas, só do admin; a agenda do dia inclui a professora. As telas que ainda não existem
 * entram aqui quando existirem: item de menu sem tela é promessa, e não navegação.
 */
export type Secao = {
  /** A rota e o destino do item, num lugar só. */
  caminho: string;
  rotulo: string;
  /** Quem alcança: o menu mostra, e a rota confere. */
  papeis: Papel[];
};

export const SECOES = {
  inicio: { caminho: "/", rotulo: "Início", papeis: [...PAPEIS] },
  usuarios: { caminho: "/usuarios", rotulo: "Usuários", papeis: ["admin"] },
  auditoria: { caminho: "/auditoria", rotulo: "Auditoria", papeis: ["admin"] },
} satisfies Record<string, Secao>;

/** A ordem do menu é a ordem da declaração, e a casa vem primeiro. */
export const MENU: Secao[] = Object.values(SECOES);

/** alcanca diz se o papel entra na seção — sem papel, não entra. */
export function alcanca(papel: Papel | undefined, secao: Secao): boolean {
  return papel !== undefined && secao.papeis.includes(papel);
}

/** menuDe é o menu de quem entrou: só o que o papel alcança. */
export function menuDe(papel: Papel | undefined): Secao[] {
  return MENU.filter((secao) => alcanca(papel, secao));
}
