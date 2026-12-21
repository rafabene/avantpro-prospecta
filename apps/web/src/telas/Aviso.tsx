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

/** O que a tela pode receber de quem navegou para ela. */
export const AVISOS: Record<string, string> = {
  "sessao-expirada": "Sua sessão expirou. Entre de novo.",
  "senha-trocada": "Senha atualizada.",
};

export function avisoDe(estado: unknown): string {
  const chave = (estado as { aviso?: string } | null)?.aviso ?? "";
  return AVISOS[chave] ?? "";
}
