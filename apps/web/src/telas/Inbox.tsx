import { useEffect, useState } from "react";
import { Link } from "react-router";
import { useInfiniteQuery } from "@tanstack/react-query";
import { ErroDaApi, SEM_RESPOSTA, listarConversas, type Conversa } from "../api/client";
import { esperaDesde, ROTULO_DO_ESTADO } from "./dicionario";
import { Mensagem } from "./Mensagem";
import { RecusaDePapel } from "./SoPapel";
import { SECOES } from "./navegacao";

/**
 * A fila da inbox (F0.4): o que o atendente olha o dia inteiro.
 *
 * A ordem é a do servidor — tempo de espera, e não chegada da mensagem —, e a tela **não reordena**:
 * duas ordens para a mesma fila é como elas passam a divergir.
 *
 * O estado "tempo real desconectado" não está aqui: ele chega com o SSE do front (#82), e até lá a
 * tela não tem como saber que pode estar desatualizada.
 */
export default function Inbox() {
  return (
    <>
      <h1 className="text-2xl font-semibold">Inbox</h1>
      <p className="mt-1 text-sm text-neutral-400">
        A fila espera em ordem de chegada à fila, não de chegada da última mensagem: quem espera
        calado não perde o lugar para quem insiste.
      </p>
      <Fila />
    </>
  );
}

function Fila() {
  // "Espera correndo": o relógio da tela anda sozinho, para a espera não congelar no minuto em que
  // a página abriu. O passo é do lado do minuto, que é a unidade que a fila mostra.
  const [agora, setAgora] = useState(() => new Date());
  useEffect(() => {
    const relogio = setInterval(() => setAgora(new Date()), 30_000);
    return () => clearInterval(relogio);
  }, []);

  const fila = useInfiniteQuery({
    queryKey: ["conversas"],
    queryFn: ({ pageParam }) => listarConversas(pageParam),
    initialPageParam: 1,
    // A próxima página existe enquanto o que já foi lido não alcança o total: a fila muda por
    // baixo, e o total é a resposta do servidor para "ainda há mais".
    getNextPageParam: (ultima, paginas) => {
      const lidas = paginas.reduce((total, pagina) => total + pagina.conversas.length, 0);
      return lidas < ultima.total ? paginas.length + 1 : undefined;
    },
  });

  const conversas = fila.data?.pages.flatMap((pagina) => pagina.conversas) ?? [];

  if (fila.isError) {
    // O `403` do papel que mudou no servidor não é falha: é a recusa, e ela diz o que a conta
    // alcança. O resto é erro de verdade, e a tela oferece tentar de novo.
    const falha = fila.error;
    const codigo = falha instanceof ErroDaApi ? falha.codigo : "";
    if (codigo === "FORBIDDEN") {
      return <RecusaDePapel secao={SECOES.inbox} />;
    }
    return (
      <>
        <Mensagem
          ancora="area"
          severidade="erro"
          texto={falha instanceof Error ? falha.message : SEM_RESPOSTA}
        />
        <BotaoDaFila rotulo="Tentar de novo" ocupado={fila.isFetching} aoClicar={() => void fila.refetch()} />
      </>
    );
  }

  if (fila.isPending) {
    return <EsqueletoDaFila />;
  }

  if (conversas.length === 0) {
    // O vazio diz **o que** está vazio e o que fazer: silêncio na tela é o que faz o atendente
    // recarregar a página para saber se ela está vazia ou quebrada.
    return (
      <>
        <Mensagem ancora="area" severidade="informacao" texto="Ninguém esperando na fila." />
        <BotaoDaFila rotulo="Atualizar" ocupado={fila.isFetching} aoClicar={() => void fila.refetch()} />
      </>
    );
  }

  return (
    <>
      <table className="mt-3 w-full border-collapse text-sm">
        <thead>
          <tr className="text-left text-neutral-400">
            <th className="border-b border-neutral-800 py-2">Contato</th>
            <th className="border-b border-neutral-800 py-2">Espera</th>
            <th className="border-b border-neutral-800 py-2">Estado</th>
            <th className="border-b border-neutral-800 py-2">Dono</th>
          </tr>
        </thead>
        <tbody>
          {conversas.map((conversa) => (
            <LinhaDaFila key={conversa.id} conversa={conversa} agora={agora} />
          ))}
        </tbody>
      </table>
      <div className="mt-3 flex flex-wrap gap-3">
        {/* Até o tempo real chegar (#82), quem olha a fila não tem como saber que ela mudou: o
            botão é o mínimo honesto, e continua útil depois, para não esperar o próximo evento. */}
        <BotaoDaFila rotulo="Atualizar" ocupado={fila.isFetching} aoClicar={() => void fila.refetch()} />
        {fila.hasNextPage && (
          <BotaoDaFila
            rotulo={fila.isFetchingNextPage ? "Carregando…" : "Carregar mais"}
            ocupado={fila.isFetchingNextPage}
            aoClicar={() => void fila.fetchNextPage()}
          />
        )}
      </div>
    </>
  );
}

/** BotaoDaFila é o controle que refaz a leitura: o mesmo na lista, no vazio e no erro. */
function BotaoDaFila({ rotulo, ocupado, aoClicar }: { rotulo: string; ocupado: boolean; aoClicar: () => void }) {
  return (
    <button
      onClick={aoClicar}
      disabled={ocupado}
      className="mt-3 rounded border border-neutral-700 px-3 py-1 text-sm hover:bg-neutral-900 disabled:opacity-60"
    >
      {rotulo}
    </button>
  );
}

function LinhaDaFila({ conversa, agora }: { conversa: Conversa; agora: Date }) {
  // O nome vem do perfil, quando o canal o informou; sem ele, o telefone é o que identifica quem
  // escreveu. Nunca os dois colados: a linha tem uma coluna.
  const quem = conversa.contato.nome || conversa.contato.telefone || "Contato sem número";
  // A espera só corre para quem está na fila: a conversa em atendimento já foi assumida, e a
  // última mensagem não é espera de ninguém.
  const naFila = conversa.estado === "aguardando_humano";
  return (
    <tr>
      <td className="border-b border-neutral-900 py-2">
        <Link to={`/conversas/${conversa.id}`} className="text-emerald-400 underline">
          {quem}
        </Link>
        {/* O SLA estourado é da lista, derivado no servidor; o destaque é texto, e não só cor, para
            quem não distingue o vermelho — ou para quem lê por leitor de tela. */}
        {conversa.sla_estourando && (
          <span
            className="ml-2 rounded border border-red-700 bg-red-950 px-1.5 py-0.5 align-middle text-xs font-medium text-red-200"
            title="A espera útil desta conversa passou do prazo de atendimento"
          >
            SLA estourado
          </span>
        )}
      </td>
      <td className="border-b border-neutral-900 py-2 whitespace-nowrap">
        {naFila ? esperaDesde(conversa.aguardando_desde, agora) : "—"}
      </td>
      <td className="border-b border-neutral-900 py-2">{ROTULO_DO_ESTADO[conversa.estado]}</td>
      {/* A posse é da pessoa, e não do papel: o e-mail diz de quem é a conversa agora. Sem dono, a
          conversa é da fila ou de quem respondeu pelo app. */}
      <td className="border-b border-neutral-900 py-2">{conversa.dono?.email ?? "—"}</td>
    </tr>
  );
}

/** Esqueleto da fila: a forma da lista antes de ela chegar, sem spinner de página inteira. */
function EsqueletoDaFila() {
  return (
    <>
      <p role="status" className="sr-only">
        Carregando a fila…
      </p>
      <div aria-hidden className="mt-3 space-y-2">
        {[0, 1, 2].map((linha) => (
          <div key={linha} className="h-8 animate-pulse rounded bg-neutral-900" />
        ))}
      </div>
    </>
  );
}
