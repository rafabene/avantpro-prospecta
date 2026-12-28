import { Link } from "react-router";

/**
 * A tela da conversa (F0.4) — **ainda não**: aqui é só o lugar dela, para a fila ter para onde
 * levar quem clica numa linha. O histórico, a posse e o compositor entram na #80 e na #81, e é
 * então que esta tela passa a buscar a conversa.
 *
 * Ela não busca nada de propósito: o detalhe da conversa pergunta a janela ao canal, e uma tela de
 * passagem não deve depender do provedor para abrir.
 */
export default function Conversa() {
  return (
    <>
      <h1 className="text-2xl font-semibold">Conversa</h1>
      <p className="mt-1 text-sm text-neutral-400">
        O histórico, a posse e o compositor entram com a tela da conversa (#80).
      </p>
      <Link to="/" className="mt-4 inline-block text-emerald-400 underline">
        Voltar para a fila
      </Link>
    </>
  );
}
