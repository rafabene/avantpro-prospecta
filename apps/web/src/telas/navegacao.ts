import type { Papel } from "../api/client";

/**
 * A navegação da área autenticada, em **dados**: uma linha por tela, com quem a alcança.
 *
 * A mesma lista serve ao menu e à porteira da rota. Duas listas dizendo a mesma verdade é o que faz
 * o item aparecer para quem não pode entrar — ou sumir para quem pode.
 *
 * O papel de cada tela vem da [ADR-018]: o atendimento é do admin e do atendente; turmas, playbook
 * e métricas, só do admin; a agenda do dia inclui a professora. As telas que ainda não existem
 * entram aqui quando existirem: item de menu sem tela é promessa, e não navegação.
 *
 * A **casa** é a única com duas linhas: quem atende abre na inbox, e quem não atende abre na tela
 * de boas-vindas. O papel decide qual delas o menu mostra e qual delas a rota renderiza.
 */
export type Secao = {
  /** A rota e o destino do item, num lugar só. */
  caminho: string;
  rotulo: string;
  /** Quem alcança: o menu mostra, e a rota confere. */
  papeis: Papel[];
};

export const SECOES = {
  // A casa de quem atende é a **inbox**: é a tela que o atendente olha o dia inteiro (F0.4), e a
  // que abre no login de quem atende. Quem não atende entra na casa de boas-vindas.
  inbox: { caminho: "/", rotulo: "Inbox", papeis: ["admin", "atendente"] },
  inicio: { caminho: "/", rotulo: "Início", papeis: ["professora"] },
  pendencias: { caminho: "/pendencias", rotulo: "Pendências", papeis: ["admin", "atendente"] },
  usuarios: { caminho: "/usuarios", rotulo: "Usuários", papeis: ["admin"] },
  auditoria: { caminho: "/auditoria", rotulo: "Auditoria", papeis: ["admin"] },
  // A política da escola (#228): o horário de atendimento e o SLA. É configuração da escola — o
  // destino de longo prazo do conjunto é o playbook (F1.1), que a ADR-018 reserva ao admin —, e
  // por isso o item é do admin. Quem atende **sente** o efeito (o SLA destacado, as pendências),
  // mas não decide o expediente.
  politica: { caminho: "/politica-de-atendimento", rotulo: "Política de atendimento", papeis: ["admin"] },
  // O playbook (#101, ADR-024): o roteiro da escola editado no lugar — as perguntas, os textos, as
  // palavras-chave e os textos da escola. É configuração da escola, e a ADR-018 a reserva ao admin,
  // como a política: quem atende sente o efeito, mas não edita o roteiro.
  playbook: { caminho: "/playbook", rotulo: "Playbook", papeis: ["admin"] },
} satisfies Record<string, Secao>;

/**
 * Seções que são **rota sem item de menu**: a tela da conversa se alcança pela fila, e não pelo
 * menu. Ficam fora de `SECOES` de propósito — o menu é o que se oferece, e uma tela de passagem
 * não se oferece.
 */
export const SECAO_DA_CONVERSA: Secao = {
  caminho: "/conversas/:id",
  rotulo: "Conversa",
  papeis: ["admin", "atendente"],
};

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
