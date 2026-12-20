import { useState, type FormEvent } from "react";
import { useNavigate } from "react-router";
import { useQueryClient } from "@tanstack/react-query";
import { quemSouEu, trocarSenha } from "../api/client";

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
  const [atual, setAtual] = useState("");
  const [nova, setNova] = useState("");
  const [erro, setErro] = useState("");
  const [enviando, setEnviando] = useState(false);

  async function enviar(evento: FormEvent) {
    evento.preventDefault();
    setErro("");
    setEnviando(true);
    const resultado = await trocarSenha(atual, nova);
    setEnviando(false);

    if (!resultado.ok) {
      setErro(textoDoErro(resultado.codigo));
      return;
    }
    await cache.fetchQuery({ queryKey: ["sessao"], queryFn: quemSouEu });
    navegar("/login", { replace: true });
  }

  return (
    <main className="flex min-h-screen items-center justify-center bg-neutral-950 p-8 text-neutral-100">
      <form onSubmit={enviar} className="w-full max-w-sm rounded-lg border border-neutral-800 p-6">
        <h1 className="text-xl font-semibold">Troca de senha</h1>
        <p className="mt-1 text-sm text-neutral-400">
          Sua senha é temporária. Escolha uma nova para continuar.
        </p>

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

        {erro && (
          <p role="alert" className="mt-3 text-sm text-red-400">
            {erro}
          </p>
        )}

        <button
          type="submit"
          disabled={enviando}
          className="mt-4 w-full rounded bg-emerald-600 px-3 py-2 font-medium text-white disabled:opacity-60"
        >
          {enviando ? "Trocando…" : "Trocar senha"}
        </button>
      </form>
    </main>
  );
}

function textoDoErro(codigo: string): string {
  switch (codigo) {
    case "VALIDATION_FAILED":
      return "A senha nova precisa de 12 caracteres ou mais.";
    case "UNAUTHENTICATED":
      return "Sessão expirada. Entre de novo.";
    case "INVALID_CSRF":
      return "A sessão perdeu a validade. Entre de novo.";
    default:
      return "Não foi possível trocar a senha agora. Tente de novo.";
  }
}
