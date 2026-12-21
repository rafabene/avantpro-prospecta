/**
 * Aviso é a **mensagem do sistema**: algo que aconteceu antes desta tela e que ela só precisa
 * contar. É diferente do erro de campo, que fica junto do campo e diz o que corrigir.
 *
 * `role="status"` e não `alert`: leitor de tela anuncia o aviso sem interromper o que a pessoa
 * está digitando, e o `alert` fica reservado ao erro do formulário.
 */
export function Aviso({ texto }: { texto: string }) {
  if (!texto) {
    return null;
  }
  return (
    <p
      role="status"
      className="mt-4 rounded border border-sky-800 bg-sky-950/60 px-3 py-2 text-sm text-sky-200"
    >
      {texto}
    </p>
  );
}

/**
 * O aviso viaja no **estado** da navegação, e é **texto**: quem navega sabe o que aconteceu e
 * escreve a frase; a tela de destino só conta. Não há chave nem dicionário de mensagens — se
 * houvesse, seria uma segunda fonte para o mesmo texto (`standards/frontend.md`, Mensagens).
 */
export function avisoDe(estado: unknown): string {
  const texto = (estado as { aviso?: unknown } | null)?.aviso;
  return typeof texto === "string" ? texto : "";
}
