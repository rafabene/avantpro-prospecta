/**
 * A casa da área autenticada. O que o papel alcança está no menu, e não aqui: repetir a lista em
 * cada tela é como as duas divergem.
 *
 * As telas de atendimento entram com a F0.4 — esta existe para o login ter **para onde** levar.
 */
export default function Entrada() {
  return (
    <>
      <h1 className="text-2xl font-semibold">Início</h1>
      <p className="mt-2 text-sm text-neutral-400">
        Esta é a área autenticada do Prospecta. O que a sua conta alcança está no menu.
      </p>
      <p className="mt-1 text-sm text-neutral-500">
        A inbox e o atendimento entram com a F0.4.
      </p>
    </>
  );
}
