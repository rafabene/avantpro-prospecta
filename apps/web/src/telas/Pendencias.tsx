import { useInfiniteQuery } from "@tanstack/react-query";
import { Link } from "react-router";
import { ErroDaApi, SEM_RESPOSTA, listarPendencias, type Pendencia } from "../api/client";
import { agruparPorTipo, esperaUtil, rotuloDoTipoDePendencia } from "./dicionario";
import { Mensagem } from "./Mensagem";
import { RecusaDePapel } from "./SoPapel";
import { SECOES } from "./navegacao";

/**
 * A tela de Pendências (F0.7): o que o sistema espera de alguém.
 *
 * A lista é **derivada** pelo servidor — cada item nasce de uma condição que já existe e some
 * sozinho quando ela deixa de valer; não há criar nem fechar pendência à mão, e não existe rota de
 * escrita. A ordem também é do servidor (a maior espera útil primeiro), e a tela **não a
 * recalcula**: o relógio útil depende de fuso, almoço e fim de semana (ADR-005), e acertá-lo no
 * navegador é impossível. A tela formata e linka o item que chegou pronto.
 *
 * O agrupamento é por `tipo` (catálogo aberto): um grupo por tipo, na ordem em que o servidor os
 * devolveu.
 */
export default function Pendencias() {
  return (
    <>
      <h1 className="text-2xl font-semibold">Pendências</h1>
      <p className="mt-1 text-sm text-neutral-400">
        O que o sistema espera de alguém. Cada item some sozinho quando a condição deixa de valer —
        assumir a conversa o tira da lista. Não há como criar nem fechar pendência à mão.
      </p>
      <Lista />
    </>
  );
}

function Lista() {
  // A lista é **paginada por chave**: a mais grave primeiro, e o cursor diz se há mais atrás. Sem
  // isso, um dia cheio esconderia o resto em silêncio — na tela que existe para não deixar ninguém
  // esperando à toa.
  const pendencias = useInfiniteQuery({
    queryKey: ["pendencias"],
    queryFn: ({ pageParam }) => listarPendencias(pageParam),
    initialPageParam: null as string | null,
    getNextPageParam: (ultima) => ultima.proximo ?? undefined,
  });

  const itens = pendencias.data?.pages.flatMap((pagina) => pagina.pendencias) ?? [];
  const total = pendencias.data?.pages[0]?.total ?? 0;

  if (pendencias.isError) {
    // O `403` do papel que mudou no servidor não é falha: é a recusa, e ela diz o que a conta
    // alcança. O resto é erro de verdade, e a tela oferece tentar de novo.
    const falha = pendencias.error;
    const codigo = falha instanceof ErroDaApi ? falha.codigo : "";
    if (codigo === "FORBIDDEN") {
      return <RecusaDePapel secao={SECOES.pendencias} />;
    }
    return (
      <>
        <Mensagem
          ancora="area"
          severidade="erro"
          texto={falha instanceof Error ? falha.message : SEM_RESPOSTA}
        />
        <div className="mt-3">
          <Botao rotulo="Tentar de novo" ocupado={pendencias.isFetching} aoClicar={() => void pendencias.refetch()} />
        </div>
      </>
    );
  }

  if (pendencias.isPending) {
    return <Esqueleto />;
  }

  if (itens.length === 0) {
    // Aqui o vazio é o **estado bom**: nada esperando ninguém é notícia boa. O texto tem de dizer
    // isso — silêncio na tela faria o atendente recarregar para saber se está vazia ou quebrada.
    return (
      <>
        <Mensagem
          ancora="area"
          severidade="informacao"
          texto="Nada esperando ninguém. Nenhuma conversa passou do tempo de espera em horário de atendimento."
        />
        <div className="mt-3">
          <Botao rotulo="Atualizar" ocupado={pendencias.isFetching} aoClicar={() => void pendencias.refetch()} />
        </div>
      </>
    );
  }

  return (
    <>
      {agruparPorTipo(itens).map((grupo) => (
        <section key={grupo.tipo} className="mt-5">
          <h2 className="text-lg font-semibold">{rotuloDoTipoDePendencia(grupo.tipo)}</h2>
          <ul className="mt-2 space-y-2">
            {grupo.itens.map((pendencia) => (
              <Item key={pendencia.id} pendencia={pendencia} />
            ))}
          </ul>
        </section>
      ))}
      {/* O total diz que a lista é maior do que a página: sem ele, quem chegasse ao fim acharia que
          viu tudo o que espera por alguém. */}
      <div className="mt-4 flex flex-wrap items-center gap-3 text-sm text-neutral-400">
        <p>
          {itens.length} de {total}
        </p>
        <Botao rotulo="Atualizar" ocupado={pendencias.isFetching} aoClicar={() => void pendencias.refetch()} />
        {pendencias.hasNextPage && (
          <Botao
            rotulo={pendencias.isFetchingNextPage ? "Carregando…" : "Carregar mais"}
            ocupado={pendencias.isFetchingNextPage}
            aoClicar={() => void pendencias.fetchNextPage()}
          />
        )}
      </div>
    </>
  );
}

/**
 * ItemDaPendencia é a linha que leva à conversa que resolve, com o texto que a resolve
 * (`o_que_fazer`). Na v0.1 o fazer é assumir; a tela age pelo código (`acao`) quando agir, e o
 * texto é do servidor — ela não guarda cópia dele. A espera é a **útil** que o servidor calculou.
 */
function Item({ pendencia }: { pendencia: Pendencia }) {
  // O nome vem do perfil, quando o canal o informou; sem ele, o telefone é o que identifica quem
  // espera. Nunca os dois colados: a linha tem um lugar só.
  const quem =
    pendencia.conversa.contato.nome || pendencia.conversa.contato.telefone || "Contato sem número";
  return (
    <li className="rounded border border-neutral-800">
      <Link
        to={`/conversas/${pendencia.conversa.id}`}
        className="flex flex-wrap items-baseline gap-x-3 gap-y-1 px-3 py-2 hover:bg-neutral-900"
      >
        <span className="font-medium text-emerald-400 underline">{quem}</span>
        <span>{pendencia.o_que_fazer}</span>
        <span className="text-sm text-neutral-400">
          esperando {esperaUtil(pendencia.espera_util_segundos)} em horário de atendimento
        </span>
      </Link>
    </li>
  );
}

/** Botao é o controle que refaz a leitura: o mesmo na lista, no vazio e no erro. */
function Botao({ rotulo, ocupado, aoClicar }: { rotulo: string; ocupado: boolean; aoClicar: () => void }) {
  return (
    <button
      onClick={aoClicar}
      disabled={ocupado}
      className="rounded border border-neutral-700 px-3 py-1 text-sm hover:bg-neutral-900 disabled:opacity-60"
    >
      {rotulo}
    </button>
  );
}

/** Esqueleto da lista: a forma dela antes de chegar, sem spinner de página inteira. */
function Esqueleto() {
  return (
    <>
      <p role="status" className="sr-only">
        Carregando as pendências…
      </p>
      <div aria-hidden className="mt-3 space-y-2">
        {[0, 1, 2].map((linha) => (
          <div key={linha} className="h-10 animate-pulse rounded bg-neutral-900" />
        ))}
      </div>
    </>
  );
}
