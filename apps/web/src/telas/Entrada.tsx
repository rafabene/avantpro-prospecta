/**
 * A casa de quem **não** atende: a professora, e quem mais não tem a inbox. A casa de quem atende é
 * a inbox (F0.4), e é a mesma rota `/` — o papel decide.
 *
 * O que o papel alcança está no menu, e não aqui: repetir a lista em cada tela é como as duas
 * divergem.
 */
export default function Entrada() {
  return (
    <>
      <h1 className="text-2xl font-semibold">Início</h1>
      <p className="mt-2 text-sm text-neutral-400">
        Esta é a área autenticada do Prospecta. O que a sua conta alcança está no menu.
      </p>
      <p className="mt-1 text-sm text-neutral-500">
        O atendimento é de quem atende; a agenda do dia entra com a v0.75.
      </p>
    </>
  );
}
