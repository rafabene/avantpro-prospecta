import { Link, useRouteError } from "react-router";
import { Mensagem } from "./Mensagem";

/**
 * TelaDeErro é o que a pessoa vê quando algo **quebra** na tela: um erro de render, e não uma falha
 * de consulta — essa cada tela já trata, com o texto da API. Sem ela, quem aparece é a tela de
 * desenvolvedor do React Router: em inglês, com pilha, e sem dizer o que fazer; em produção, um
 * "Unexpected Application Error!".
 *
 * Ela é `errorElement` de um layout **sem caminho** dentro da área autenticada, então o cabeçalho e o
 * menu continuam de pé quando o que quebrou foi só a tela — e o erro de uma delas não leva a casca
 * junto. Também é a rota de `*`: o endereço que não existe merece a nossa tela, e não o 404 do
 * router.
 */
export default function TelaDeErro() {
  // Rota que não existe chega como `Response` de 404 — ou sem erro nenhum, quando a tela é a própria
  // rota de `*`. São o mesmo caso para quem lê: a página não está aqui.
  const erro = useRouteError();
  const naoExiste = erro === undefined || erro === null || (erro instanceof Response && erro.status === 404);
  if (naoExiste) {
    return (
      <>
        <h1 className="text-2xl font-semibold">Página não encontrada</h1>
        <Mensagem
          ancora="tela"
          severidade="atencao"
          texto="Esta página não existe. Confira o endereço, ou volte para a fila."
        />
        <Link to="/" className="mt-3 inline-block text-emerald-400 underline">
          Voltar para a fila
        </Link>
      </>
    );
  }

  return (
    <>
      <h1 className="text-2xl font-semibold">Algo deu errado</h1>
      <Mensagem
        ancora="tela"
        severidade="erro"
        texto="Esta tela não carregou. Recarregue a página e tente de novo."
      />
      <button
        onClick={() => window.location.reload()}
        className="mt-3 rounded border border-neutral-700 px-3 py-1 text-sm hover:bg-neutral-900"
      >
        Recarregar a página
      </button>
    </>
  );
}
