import { useQuery } from "@tanstack/react-query";
import { quemSouEu } from "./api/client";

/**
 * useSessao é a pergunta "quem está aí?" — a fonte da guarda de rota. `data === null` é
 * **sem sessão**, e não erro: a tela manda para o login, e o `401` não melhora com nova
 * tentativa, então não há retry.
 */
export function useSessao() {
  return useQuery({
    queryKey: ["sessao"],
    queryFn: quemSouEu,
    retry: false,
    staleTime: 30_000,
  });
}
