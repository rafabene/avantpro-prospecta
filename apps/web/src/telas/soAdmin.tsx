import type { ReactNode } from "react";
import { Link, useLocation } from "react-router";
import { useSessao } from "../sessao";
import { Mensagem } from "./Mensagem";

/**
 * As telas da administração. O menu é mínimo de propósito: a casca com navegação por papel é
 * trabalho próprio (o `shell` da F0.1), e este aqui só evita que as duas telas fiquem sem
 * caminho entre si.
 */
const SECOES = [
  { caminho: "/usuarios", rotulo: "Usuários" },
  { caminho: "/auditoria", rotulo: "Auditoria" },
];

/**
 * SoAdmin é a porteira das telas do administrador: quem não é admin **não chega** — e o que
 * ele vê não é erro, é o papel fazendo o seu trabalho (ADR-018: a UI só esconde o que já é
 * proibido). A decisão de verdade é do servidor; esta poupa a requisição e explica.
 */
export function SoAdmin({ titulo, children }: { titulo: string; children: ReactNode }) {
  const sessao = useSessao();
  if (sessao.isPending || sessao.isFetching) {
    return <Carregando />;
  }
  if (sessao.data?.role !== "admin") {
    return <SemPermissao titulo={titulo} />;
  }
  return (
    <main className="mx-auto min-h-screen max-w-5xl bg-neutral-950 p-8 text-neutral-100">
      <MenuDaAdministracao />
      <h1 className="text-2xl font-semibold">{titulo}</h1>
      {children}
    </main>
  );
}

function MenuDaAdministracao() {
  const { pathname } = useLocation();
  return (
    <nav aria-label="Administração" className="mb-6 flex gap-4 text-sm">
      {SECOES.map((secao) =>
        secao.caminho === pathname ? (
          // O item atual é texto, não link: apontar para a própria página não navega.
          <span key={secao.caminho} aria-current="page" className="font-medium">
            {secao.rotulo}
          </span>
        ) : (
          <Link key={secao.caminho} to={secao.caminho} className="text-emerald-400 underline">
            {secao.rotulo}
          </Link>
        ),
      )}
    </nav>
  );
}

function Carregando() {
  return (
    <main className="min-h-screen bg-neutral-950 p-8 text-neutral-400">
      <p>Carregando…</p>
    </main>
  );
}

function SemPermissao({ titulo }: { titulo: string }) {
  return (
    <main className="mx-auto min-h-screen max-w-4xl bg-neutral-950 p-8 text-neutral-100">
      <h1 className="text-2xl font-semibold">{titulo}</h1>
      <Mensagem
        ancora="tela"
        severidade="atencao"
        texto="Esta área é do administrador. Peça ao admin da escola para ver ou mudar os acessos."
      />
    </main>
  );
}
