import { useQuery } from "@tanstack/react-query";
import { verificarSaude } from "./api/client";

export default function App() {
  const saude = useQuery({ queryKey: ["saude"], queryFn: verificarSaude });

  return (
    <main className="min-h-screen bg-neutral-950 p-8 text-neutral-100">
      <h1 className="text-2xl font-semibold">Prospecta</h1>
      <p className="mt-2 text-neutral-400">
        Esqueleto da inbox. As telas entram a partir da feature F0.4.
      </p>

      <section className="mt-6 rounded-lg border border-neutral-800 p-4">
        <h2 className="text-sm uppercase tracking-wide text-neutral-400">API</h2>
        {saude.isLoading && <p className="mt-1">verificando…</p>}
        {saude.isError && <p className="mt-1 text-red-400">falha ao consultar a API</p>}
        {saude.data === "ok" && <p className="mt-1 text-emerald-400">pronta</p>}
        {saude.data === "indisponivel" && (
          <p className="mt-1 text-amber-400">banco indisponível</p>
        )}
      </section>
    </main>
  );
}
