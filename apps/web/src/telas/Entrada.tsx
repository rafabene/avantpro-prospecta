import { useLocation, useNavigate } from "react-router";
import { Aviso, avisoDe } from "./Aviso";
import { useQueryClient } from "@tanstack/react-query";
import { quemSouEu, sair } from "../api/client";
import { useSessao } from "../sessao";

/**
 * A área autenticada, por enquanto só a porta: diz quem entrou e encerra a sessão. A inbox é a
 * F0.4 — esta tela existe para o login ter **para onde** levar.
 */
export default function Entrada() {
  const navegar = useNavigate();
  const local = useLocation();
  const cache = useQueryClient();
  const sessao = useSessao();
  const aviso = avisoDe(local.state);

  async function encerrar() {
    await sair();
    // Sair encerra a sessão na hora. A pergunta é refeita **antes** de navegar, pelo mesmo motivo
    // do login: a guarda não pode decidir com o valor antigo.
    await cache.fetchQuery({ queryKey: ["sessao"], queryFn: quemSouEu });
    navegar("/login", { replace: true });
  }

  return (
    <main className="min-h-screen bg-neutral-950 p-8 text-neutral-100">
      <h1 className="text-2xl font-semibold">Prospecta</h1>
      <p className="mt-2 text-sm text-neutral-400">
        Você entrou como {sessao.data?.email} ({sessao.data?.role}).
      </p>
      <p className="mt-1 text-sm text-neutral-500">
        A inbox entra na F0.4 — esta tela é a porta, por enquanto.
      </p>
      <Aviso texto={aviso} />
      <button
        onClick={encerrar}
        className="mt-6 rounded border border-neutral-700 px-4 py-2 hover:bg-neutral-900"
      >
        Sair
      </button>
    </main>
  );
}
