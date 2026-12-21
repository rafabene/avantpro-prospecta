import { useState, type FormEvent } from "react";
import { useNavigate } from "react-router";
import { useQueryClient } from "@tanstack/react-query";
import { quemSouEu, sair, trocarSenha } from "../api/client";
import { Aviso, useAviso } from "./Aviso";

/**
 * A troca obrigatória do primeiro acesso. A guarda de rota não deixa **nada** mais aparecer
 * enquanto a senha for temporária — é o que a API exige (`TEMPORARY_PASSWORD_EXPIRED` nas outras
 * rotas) e o que a tela precisa mostrar antes de a pessoa tentar qualquer outra coisa.
 *
 * Trocar a senha revoga **todas** as sessões, inclusive a de quem trocou (a API decide assim):
 * então o caminho depois do sucesso é o login, e não a área autenticada.
 */
export default function TrocaDeSenha() {
  const navegar = useNavigate();
  const cache = useQueryClient();
  const { texto: aviso, severidade, limpar: limparAviso } = useAviso();
  const [atual, setAtual] = useState("");
  const [nova, setNova] = useState("");
  const [novaDeNovo, setNovaDeNovo] = useState("");
  const [erro, setErro] = useState("");
  const [enviando, setEnviando] = useState(false);

  async function enviar(evento: FormEvent) {
    evento.preventDefault();
    limparAviso();
    setErro("");

    // A confirmação é da **tela**, e não da API: as duas precisam bater antes de gastar a
    // requisição — um dedo escorregado na senha nova trancaria a pessoa do lado de fora.
    if (nova !== novaDeNovo) {
      setErro("As duas senhas novas não são iguais.");
      return;
    }

    setEnviando(true);
    const resultado = await trocarSenha(atual, nova);
    setEnviando(false);

    if (!resultado.ok) {
      setErro(resultado.mensagem);
      return;
    }
    await cache.fetchQuery({ queryKey: ["sessao"], queryFn: quemSouEu });
    navegar("/", { replace: true, state: { aviso: "Senha atualizada.", severidade: "informacao" } });
  }

  // Sair encerra a sessão na hora, e o destino é o login — não há o que contar lá. A pergunta é
  // refeita antes de navegar para a guarda não decidir com o valor antigo (que ainda diria
  // "senha temporária").
  async function sairDaTela() {
    await sair();
    await cache.fetchQuery({ queryKey: ["sessao"], queryFn: quemSouEu });
    navegar("/login", { replace: true });
  }

  return (
    <main className="flex min-h-screen items-center justify-center bg-neutral-950 p-8 text-neutral-100">
      <form onSubmit={enviar} className="w-full max-w-sm rounded-lg border border-amber-800/70 p-6">
        <p className="text-xs uppercase tracking-widest text-amber-500">Primeiro acesso</p>
        <h1 className="mt-1 text-xl font-semibold">Troca de senha</h1>
        <p className="mt-1 text-sm text-neutral-400">
          Sua senha é temporária. Escolha uma nova para continuar.
        </p>
        {/* O erro do formulário fica no **topo**, sob o título — a confirmação que falhou e a
            recusa da API são sobre o conjunto, não sobre o campo logo acima do botão. */}
        {erro && (
          <p role="alert" className="mt-3 text-sm text-red-400">
            {erro}
          </p>
        )}
        <Aviso texto={aviso} severidade={severidade} />

        <label className="mt-4 block text-sm" htmlFor="atual">
          Senha atual
        </label>
        <input
          id="atual"
          type="password"
          autoComplete="current-password"
          required
          value={atual}
          onChange={(e) => setAtual(e.target.value)}
          className="mt-1 w-full rounded border border-neutral-700 bg-neutral-900 px-3 py-2"
        />

        <label className="mt-3 block text-sm" htmlFor="nova">
          Senha nova (mínimo 12 caracteres)
        </label>
        <input
          id="nova"
          type="password"
          autoComplete="new-password"
          minLength={12}
          required
          value={nova}
          onChange={(e) => setNova(e.target.value)}
          className="mt-1 w-full rounded border border-neutral-700 bg-neutral-900 px-3 py-2"
        />

        <label className="mt-3 block text-sm" htmlFor="nova-de-novo">
          Repita a senha nova
        </label>
        <input
          id="nova-de-novo"
          type="password"
          autoComplete="new-password"
          minLength={12}
          required
          value={novaDeNovo}
          onChange={(e) => setNovaDeNovo(e.target.value)}
          className="mt-1 w-full rounded border border-neutral-700 bg-neutral-900 px-3 py-2"
        />

        <button
          type="submit"
          disabled={enviando}
          className="mt-4 w-full rounded bg-emerald-600 px-3 py-2 font-medium text-white disabled:opacity-60"
        >
          {enviando ? "Trocando…" : "Trocar senha"}
        </button>

        <button
          type="button"
          onClick={sairDaTela}
          className="mt-3 w-full rounded border border-neutral-700 px-3 py-2 hover:bg-neutral-900"
        >
          Sair
        </button>
      </form>
    </main>
  );
}
