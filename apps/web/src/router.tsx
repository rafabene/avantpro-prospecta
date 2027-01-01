import { createBrowserRouter, Navigate, Outlet, RouterProvider } from "react-router";
import { SEM_RESPOSTA } from "./api/client";
import { Mensagem } from "./telas/Mensagem";
import { useSessao } from "./sessao";
import Login from "./telas/Login";
import TrocaDeSenha from "./telas/TrocaDeSenha";
import AreaAutenticada from "./telas/AreaAutenticada";
import Entrada from "./telas/Entrada";
import Inbox from "./telas/Inbox";
import Conversa from "./telas/Conversa";
import TelaDeErro from "./telas/TelaDeErro";
import Usuarios from "./telas/Usuarios";
import Auditoria from "./telas/Auditoria";
import Pendencias from "./telas/Pendencias";
import PoliticaDeAtendimento from "./telas/PoliticaDeAtendimento";
import Playbook from "./telas/Playbook";
import { SoPapel } from "./telas/SoPapel";
import { SECAO_DA_CONVERSA, SECOES, alcanca } from "./telas/navegacao";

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
    // O texto vem da API quando houve resposta; `SEM_RESPOSTA` cobre a falha de transporte.
    const mensagem = sessao.error instanceof Error ? sessao.error.message : SEM_RESPOSTA;
    return (
      <main className="flex min-h-screen items-center justify-center bg-neutral-950 p-8 text-neutral-100">
        <Mensagem ancora="tela" severidade="erro" texto={mensagem} />
      </main>
    );
  }
  if (!sessao.data) {
    // Navegar com o motivo: cair no login sem explicação foi o que fez o aceite da #56 ("sessão
    // expirada devolve ao login **dizendo por quê**") não ser cumprido até aqui. O aviso é
    // **texto** — quem navega sabe o que aconteceu e escreve a frase.
    return <Navigate to="/login" replace state={{ aviso: "Sua sessão expirou. Entre de novo.", severidade: "atencao" }} />;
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

/**
 * A casa (`/`) é **duas** seções na mesma rota: a inbox de quem atende, e a tela de boas-vindas de
 * quem não atende. A escolha sai da mesma lista que o menu lê — duas listas é como o menu e a
 * tela passam a discordar sobre quem entra onde.
 */
function Casa() {
  const sessao = useSessao();
  return alcanca(sessao.data?.role, SECOES.inbox) ? <Inbox /> : <Entrada />;
}

const rotas = createBrowserRouter([
  // Cada rota carrega a própria barreira: o que quebra numa tela não derruba o resto, e o erro
  // sempre aparece com o nosso texto, e não com a tela de desenvolvedor do React Router.
  { path: "/login", element: <Login />, errorElement: <TelaDeErro /> },
  { path: "/troca-de-senha", element: <TrocaDeSenha />, errorElement: <TelaDeErro /> },
  {
    path: "/",
    element: <Guarda />,
    // A guarda em si quebrada não tem casca a preservar: a barreira entra no lugar dela.
    errorElement: <TelaDeErro />,
    children: [
      // A casca é uma rota sem caminho: tudo abaixo dela entra na área autenticada, com o mesmo
      // cabeçalho, o mesmo menu e o mesmo "Sair" — e a casa é o índice.
      {
        element: <AreaAutenticada />,
        children: [
          {
            // A barreira é um layout **sem caminho**: o erro de uma tela aparece dentro da casca, e o
            // cabeçalho e o menu continuam de pé. O `*` é o endereço que não existe.
            errorElement: <TelaDeErro />,
            children: [
              { index: true, element: <Casa /> },
              // Cada rota declara a **seção** de onde a porteira e o menu tiram o papel: um lugar só
              // para o caminho, o rótulo e quem alcança.
              {
                path: SECAO_DA_CONVERSA.caminho,
                element: (
                  <SoPapel secao={SECAO_DA_CONVERSA}>
                    <Conversa />
                  </SoPapel>
                ),
              },
              {
                path: SECOES.pendencias.caminho,
                element: (
                  <SoPapel secao={SECOES.pendencias}>
                    <Pendencias />
                  </SoPapel>
                ),
              },
              {
                path: SECOES.politica.caminho,
                element: (
                  <SoPapel secao={SECOES.politica}>
                    <PoliticaDeAtendimento />
                  </SoPapel>
                ),
              },
              {
                path: SECOES.playbook.caminho,
                element: (
                  <SoPapel secao={SECOES.playbook}>
                    <Playbook />
                  </SoPapel>
                ),
              },
              {
                path: SECOES.usuarios.caminho,
                element: (
                  <SoPapel secao={SECOES.usuarios}>
                    <Usuarios />
                  </SoPapel>
                ),
              },
              {
                path: SECOES.auditoria.caminho,
                element: (
                  <SoPapel secao={SECOES.auditoria}>
                    <Auditoria />
                  </SoPapel>
                ),
              },
              { path: "*", element: <TelaDeErro /> },
            ],
          },
        ],
      },
    ],
  },
]);

export default function Rotas() {
  return <RouterProvider router={rotas} />;
}
