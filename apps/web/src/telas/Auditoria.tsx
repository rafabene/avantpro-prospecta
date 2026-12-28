import { useState } from "react";
import { Link } from "react-router";
import { useInfiniteQuery, useQuery } from "@tanstack/react-query";
import { listarAuditoria, listarTodosOsUsuarios, type EventoDaTrilha } from "../api/client";
import { ACOES_ORDENADAS, caminhoDoAlvo, quando, rotuloDaAcao, rotuloDoAlvo, rotuloDoDetalhe } from "./dicionario";
import { Mensagem } from "./Mensagem";

/**
 * A tela de Auditoria (F0.1): a trilha append-only da ADR-018, só para leitura. Antes dela,
 * ver o que foi feito só se fazia por `curl` — e a prova existia sem leitor.
 *
 * A casca e a porteira do papel não estão aqui: são da área autenticada, e valem para toda tela.
 */
export default function Auditoria() {
  return (
    <>
      <h1 className="text-2xl font-semibold">Auditoria</h1>
      <Trilha />
    </>
  );
}

function Trilha() {
  const [atorId, setAtorId] = useState("");
  const [acao, setAcao] = useState("");

  // A lista de usuários alimenta o filtro por ator, e aqui ela lê **todas** as páginas: o filtro que
  // só oferecesse os vinte primeiros esconderia o resto — e a trilha é a ferramenta de auditoria.
  // A leitura é sempre "todos", inclusive os desativados: a trilha tem eventos deles.
  const usuarios = useQuery({ queryKey: ["usuarios", "todos"], queryFn: () => listarTodosOsUsuarios({}) });
  // A trilha é **paginada**: a mais recente primeiro, e o total diz se há mais atrás. Sem isso, um
  // dia movimentado esconderia o resto em silêncio — na ferramenta que existe para auditar.
  const trilha = useInfiniteQuery({
    queryKey: ["auditoria", atorId, acao],
    queryFn: ({ pageParam }) =>
      listarAuditoria({ ator_id: atorId || undefined, acao: acao || undefined }, pageParam),
    initialPageParam: 1,
    getNextPageParam: (ultima, paginas) => {
      const lidos = paginas.reduce((total, pagina) => total + pagina.eventos.length, 0);
      return lidos < ultima.total ? paginas.length + 1 : undefined;
    },
  });
  const eventos = trilha.data?.pages.flatMap((pagina) => pagina.eventos) ?? [];
  const total = trilha.data?.pages[0]?.total ?? 0;

  return (
    <>
      <p className="mt-1 text-sm text-neutral-400">
        Quem fez (ator), o que fez (ação), sobre o que foi (alvo) e o que mudou (detalhe). O alvo é
        um usuário, um caminho pedido, o número da escola ou uma mensagem; o detalhe é o que a
        linha não diz sozinha — a troca de papel, a reação do contato e, no número, o evento do
        provedor. A trilha não carrega conteúdo de conversa nem dado de contato, e não pode ser
        editada nem apagada.
      </p>

      <div className="mt-4 flex flex-wrap items-end gap-3">
        <div className="flex flex-col">
          <label className="text-sm" htmlFor="filtro-ator">
            Ator
          </label>
          <select
            id="filtro-ator"
            value={atorId}
            onChange={(e) => setAtorId(e.target.value)}
            className="mt-1 rounded border border-neutral-700 bg-neutral-900 px-3 py-2"
          >
            <option value="">Todos</option>
            {(usuarios.data ?? []).map((u) => (
              <option key={u.id} value={u.id}>
                {u.email}
              </option>
            ))}
          </select>
        </div>
        <div className="flex flex-col">
          <label className="text-sm" htmlFor="filtro-acao">
            Ação
          </label>
          <select
            id="filtro-acao"
            value={acao}
            onChange={(e) => setAcao(e.target.value)}
            className="mt-1 rounded border border-neutral-700 bg-neutral-900 px-3 py-2"
          >
            <option value="">Todas</option>
            {ACOES_ORDENADAS.map(([codigo, rotulo]) => (
              <option key={codigo} value={codigo}>
                {rotulo}
              </option>
            ))}
          </select>
        </div>
      </div>

      <TabelaDaTrilha
        eventos={eventos}
        total={total}
        carregando={trilha.isPending}
        carregandoMais={trilha.isFetchingNextPage}
        temMais={trilha.hasNextPage}
        aoCarregarMais={() => void trilha.fetchNextPage()}
        erro={trilha.isError ? (trilha.error as Error).message : ""}
      />
    </>
  );
}

/**
 * AlvoDaTrilha é **sobre quem o ato foi** — e vira link quando há para onde ir. Na ação de conversa
 * o alvo **é** o id dela; na de mensagem o alvo é o wamid, e o link sai da conversa resolvida na
 * leitura (`conversa_id`). Os demais (caminho pedido, número) ficam texto: não há tela.
 */
function AlvoDaTrilha({ evento }: { evento: EventoDaTrilha }) {
  const texto = rotuloDoAlvo(evento.action, evento.alvo_email, evento.target);
  const caminho = caminhoDoAlvo(evento.action, evento.target, evento.conversa_id);
  if (!caminho) {
    return <>{texto}</>;
  }
  return (
    <Link to={caminho} className="text-emerald-400 underline">
      {texto}
    </Link>
  );
}

function TabelaDaTrilha({
  eventos,
  total,
  carregando,
  carregandoMais,
  temMais,
  aoCarregarMais,
  erro,
}: {
  eventos: EventoDaTrilha[];
  total: number;
  carregando: boolean;
  carregandoMais: boolean;
  temMais: boolean;
  aoCarregarMais: () => void;
  erro: string;
}) {
  if (erro) {
    return <Mensagem ancora="area" severidade="erro" texto={erro} />;
  }
  if (carregando) {
    return <Mensagem ancora="area" severidade="informacao" texto="Carregando a trilha…" />;
  }
  if (eventos.length === 0) {
    return <Mensagem ancora="area" severidade="informacao" texto="Nada registrado para este filtro." />;
  }

  return (
    <>
      <table className="mt-3 w-full border-collapse text-sm">
        <thead>
          <tr className="text-left text-neutral-400">
            <th className="border-b border-neutral-800 py-2">Quando</th>
            <th className="border-b border-neutral-800 py-2">Ator</th>
            <th className="border-b border-neutral-800 py-2">Ação</th>
            <th className="border-b border-neutral-800 py-2">Alvo</th>
            <th className="border-b border-neutral-800 py-2">Detalhe</th>
          </tr>
        </thead>
        <tbody>
          {eventos.map((e) => (
            <tr key={e.id}>
              <td className="border-b border-neutral-900 py-2 whitespace-nowrap">{quando(e.created_at)}</td>
              {/* Falha de login não tem ator: quem falhou não chegou a ser ninguém. */}
              <td className="border-b border-neutral-900 py-2">{e.ator_email ?? "—"}</td>
              <td className="border-b border-neutral-900 py-2">{rotuloDaAcao(e.action)}</td>
              {/* O alvo é sobre quem o ato foi: o e-mail do usuário, ou a referência rotulada —
                  e, quando é a conversa, a linha leva até ela. */}
              <td className="border-b border-neutral-900 py-2">
                <AlvoDaTrilha evento={e} />
              </td>
              {/* O detalhe é o que a linha não diz sozinha: a troca de papel, a reação do contato,
                  e — no número — o evento do próprio provedor, que vem no vocabulário dele. */}
              <td className="border-b border-neutral-900 py-2">{rotuloDoDetalhe(e.reason, e.motivo_email)}</td>
            </tr>
          ))}
        </tbody>
      </table>
      {/* O total diz que a trilha é maior do que a página: sem ele, quem chegasse ao fim acharia que
          viu tudo o que aconteceu. */}
      <div className="mt-3 flex flex-wrap items-center gap-3 text-sm text-neutral-400">
        <p>
          {eventos.length} de {total}
        </p>
        {temMais && (
          <button
            onClick={aoCarregarMais}
            disabled={carregandoMais}
            className="rounded border border-neutral-700 px-3 py-1 hover:bg-neutral-900 disabled:opacity-60"
          >
            {carregandoMais ? "Carregando…" : "Carregar mais"}
          </button>
        )}
      </div>
    </>
  );
}
