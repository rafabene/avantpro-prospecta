import { Link, Outlet, useLocation, useNavigate } from "react-router";
import { useQueryClient } from "@tanstack/react-query";
import { quemSouEu, sair } from "../api/client";
import { useSessao } from "../sessao";
import { ROTULO_DO_PAPEL } from "./dicionario";
import { menuDe } from "./navegacao";
import { Mensagem, useAviso } from "./Mensagem";

/**
 * A área autenticada: o que toda tela da v0.1 compartilha depois do login — o cabeçalho, o menu com
 * o que o papel alcança, o "Sair" e a mensagem do sistema.
 *
 * O menu sai de `navegacao.ts`, a **mesma** lista que a porteira da rota lê: o item que não serve
 * não aparece, e a rota confere de novo (ADR-018). É a casca da F0.1.
 */
export default function AreaAutenticada() {
  const sessao = useSessao();
  const navegar = useNavigate();
  const cache = useQueryClient();
  const { pathname } = useLocation();
  const { texto: aviso, severidade } = useAviso();

  async function encerrar() {
    // Sair encerra a sessão **no servidor** — apagar o cookie no navegador não encerraria nada.
    await sair();
    // E a pergunta é refeita **antes** de navegar, pelo mesmo motivo do login: a guarda não pode
    // decidir com o valor antigo do cache, que era "tem sessão".
    await cache.fetchQuery({ queryKey: ["sessao"], queryFn: quemSouEu });
    navegar("/login", { replace: true });
  }

  return (
    <div className="min-h-screen bg-neutral-950 text-neutral-100">
      <header className="border-b border-neutral-800">
        <div className="mx-auto flex max-w-5xl flex-wrap items-center gap-x-6 gap-y-2 p-4">
          <p className="font-semibold">Prospecta</p>
          <nav aria-label="Área autenticada" className="flex flex-1 flex-wrap gap-4 text-sm">
            {menuDe(sessao.data?.role).map((secao) =>
              secao.caminho === pathname ? (
                // O item atual é texto, não link: apontar para a própria página não navega.
                <span key={secao.caminho} aria-current="page" className="font-medium">
                  {secao.rotulo}
                </span>
              ) : (
                <Link key={secao.caminho} to={secao.caminho} className="text-emerald-400 underline">
                  {secao.rotulo}
                </Link>
              ),
            )}
          </nav>
          <p className="text-sm text-neutral-400">
            {sessao.data?.email}
            {sessao.data ? ` · ${ROTULO_DO_PAPEL[sessao.data.role]}` : ""}
          </p>
          <button
            onClick={encerrar}
            className="rounded border border-neutral-700 px-3 py-1 text-sm hover:bg-neutral-900"
          >
            Sair
          </button>
        </div>
        <div className="mx-auto max-w-5xl px-4 pb-4">
          <Mensagem ancora="tela" severidade={severidade} texto={aviso} />
        </div>
      </header>
      <main className="mx-auto max-w-5xl p-4">
        <Outlet />
      </main>
    </div>
  );
}
