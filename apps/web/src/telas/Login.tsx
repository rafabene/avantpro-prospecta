import { useState, type FormEvent } from "react";
import { useNavigate } from "react-router";
import { Aviso, useAviso } from "./Aviso";
import { useQueryClient } from "@tanstack/react-query";
import { entrar, quemSouEu } from "../api/client";

/**
 * A tela de entrada. O texto do erro é **um só** para e-mail inexistente e senha errada — a API
 * já responde igual de propósito (ADR-018), e a tela não pode desfazer isso com mensagem
 * diferente: seria dizer a quem sonda quais e-mails existem.
 */
export default function Login() {
  const navegar = useNavigate();
  const cache = useQueryClient();
  const { texto: aviso, severidade, limpar: limparAviso } = useAviso();
  const [email, setEmail] = useState("");
  const [senha, setSenha] = useState("");
  const [erro, setErro] = useState("");
  const [enviando, setEnviando] = useState(false);

  async function enviar(evento: FormEvent) {
    evento.preventDefault();
    limparAviso();
    setErro("");
    setEnviando(true);

    const resultado = await entrar(email, senha);
    setEnviando(false);

    if (!resultado.ok) {
      setErro(resultado.mensagem);
      return;
    }
    // A sessão mudou, e quem diz para onde ir é o `/me` — o login não tem corpo. Ele é buscado
    // **aqui**, antes de navegar: invalidar e sair navegando faz a guarda decidir com o valor
    // antigo do cache (que era "sem sessão") e devolver ao login antes de a resposta chegar.
    await cache.fetchQuery({ queryKey: ["sessao"], queryFn: quemSouEu });
    navegar("/", { replace: true });
  }

  return (
    <main className="flex min-h-screen items-center justify-center bg-neutral-950 p-8 text-neutral-100">
      <form onSubmit={enviar} className="w-full max-w-sm rounded-lg border border-neutral-800 p-6">
        <p className="text-xs uppercase tracking-widest text-neutral-500">Prospecta</p>
        <h1 className="mt-1 text-xl font-semibold">Entrar</h1>
        <p className="mt-1 text-sm text-neutral-400">Entre com seu e-mail e senha.</p>
        {/* O erro do formulário fica no **topo**, sob o título: logo abaixo do campo de senha ele
            leria como "senha errada", e a mensagem é sobre a credencial inteira (ADR-018). */}
        {erro && (
          <p role="alert" className="mt-3 text-sm text-red-400">
            {erro}
          </p>
        )}
        <Aviso texto={aviso} severidade={severidade} />

        <label className="mt-4 block text-sm" htmlFor="email">
          E-mail
        </label>
        <input
          id="email"
          type="email"
          autoComplete="username"
          required
          value={email}
          onChange={(e) => setEmail(e.target.value)}
          className="mt-1 w-full rounded border border-neutral-700 bg-neutral-900 px-3 py-2"
        />

        <label className="mt-3 block text-sm" htmlFor="senha">
          Senha
        </label>
        <input
          id="senha"
          type="password"
          autoComplete="current-password"
          required
          value={senha}
          onChange={(e) => setSenha(e.target.value)}
          className="mt-1 w-full rounded border border-neutral-700 bg-neutral-900 px-3 py-2"
        />

        <button
          type="submit"
          disabled={enviando}
          className="mt-4 w-full rounded bg-emerald-600 px-3 py-2 font-medium text-white disabled:opacity-60"
        >
          {enviando ? "Entrando…" : "Entrar"}
        </button>
      </form>
    </main>
  );
}
