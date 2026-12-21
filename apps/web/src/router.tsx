import { createBrowserRouter, Navigate, Outlet, RouterProvider } from "react-router";
import { useSessao } from "./sessao";
import Login from "./telas/Login";
import TrocaDeSenha from "./telas/TrocaDeSenha";
import Entrada from "./telas/Entrada";

/**
 * A guarda lê **estado**, e não o resultado de uma requisição que falhou:
 *
 * - sem sessão (`/me` respondeu `401`) → login;
 * - com senha temporária → a troca, e nada mais, que é o que a API exige das outras rotas;
 * - sessão resolvida → a área autenticada.
 *
 * Enquanto a pergunta não responde, a tela mostra "carregando" em vez de decidir pelo caminho
 * mais provável: piscar o login para quem já está logado é pior que esperar.
 */
function Guarda() {
  const sessao = useSessao();

  // Enquanto a resposta **não é fresca**, não se decide: decidir com o valor antigo foi o que
  // devolveu ao login logo depois de entrar. `isPending` cobre a primeira pergunta; `isFetching`,
  // a repetição.
  if (sessao.isPending || sessao.isFetching) {
    return <TelaDeEspera />;
  }
  if (sessao.isError) {
    return (
      <main className="flex min-h-screen items-center justify-center bg-neutral-950 p-8 text-neutral-100">
        <p role="alert" className="text-red-400">
          Não foi possível falar com a API. Tente de novo em instantes.
        </p>
      </main>
    );
  }
  if (!sessao.data) {
    // Navegar com o motivo: cair no login sem explicação foi o que fez o aceite da #56 ("sessão
    // expirada devolve ao login **dizendo por quê**") não ser cumprido até aqui.
    return <Navigate to="/login" replace state={{ aviso: "sessao-expirada" }} />;
  }
  if (sessao.data.must_change_password) {
    return <Navigate to="/troca-de-senha" replace />;
  }
  return <Outlet />;
}

function TelaDeEspera() {
  return (
    <main className="flex min-h-screen items-center justify-center bg-neutral-950 p-8 text-neutral-400">
      Carregando…
    </main>
  );
}

const rotas = createBrowserRouter([
  { path: "/login", element: <Login /> },
  { path: "/troca-de-senha", element: <TrocaDeSenha /> },
  {
    path: "/",
    element: <Guarda />,
    children: [{ index: true, element: <Entrada /> }],
  },
]);

export default function Rotas() {
  return <RouterProvider router={rotas} />;
}
