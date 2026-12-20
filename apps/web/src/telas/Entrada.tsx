import { useNavigate } from "react-router";
import { useQueryClient } from "@tanstack/react-query";
import { sair } from "../api/client";
import { useSessao } from "../sessao";

/**
 * A área autenticada, por enquanto só a porta: diz quem entrou e encerra a sessão. A inbox é a
 * F0.4 — esta tela existe para o login ter **para onde** levar.
 */
export default function Entrada() {
  const navegar = useNavigate();
  const cache = useQueryClient();
  const sessao = useSessao();

  async function encerrar() {
    await sair();
    // Sair encerra a sessão na hora; a guarda de rota só sabe disso se a pergunta for refeita.
    await cache.invalidateQueries({ queryKey: ["sessao"] });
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
      <button
        onClick={encerrar}
        className="mt-6 rounded border border-neutral-700 px-4 py-2 hover:bg-neutral-900"
      >
        Sair
      </button>
    </main>
  );
}
