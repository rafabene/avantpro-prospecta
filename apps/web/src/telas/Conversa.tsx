import { useEffect, useState } from "react";
import { Link, useParams } from "react-router";
import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  SEM_RESPOSTA,
  assumirConversa,
  encerrarConversa,
  lerConversa,
  liberarConversa,
  listarMensagens,
  renovarPosse,
  type ConversaDetalhe,
  type Mensagem,
  type ResultadoDaPosse,
} from "../api/client";
import { useSessao } from "../sessao";
import { ROTULO_DO_ESTADO, autorDaMensagem, marcasDaMensagem, quando, textoDaMensagem } from "./dicionario";
// O aviso da tela e a mensagem do contato se chamam `Mensagem`; na conversa, as duas aparecem, e
// quem perde o apelido é a caixa — "aviso" é a palavra que o resto do app já usa para ela.
import { Mensagem as Aviso, type Severidade } from "./Mensagem";

/**
 * A tela da conversa (F0.4): onde o atendente lê a thread e toma a posse. O histórico é do fim
 * para o começo — a página mais recente primeiro —, e a posse se renova enquanto a tela está
 * aberta; sem heartbeat, ela volta à fila pelo TTL (ADR-005).
 *
 * O **compositor** não está aqui: ele é a #81. O que está é a área dele, desabilitada com o
 * motivo, porque é isso que a conversa de outro atendente precisa mostrar — e quem manda de
 * verdade é o servidor, que recusa o envio de quem não tem a posse.
 *
 * O estado "tempo real desconectado" chega com o SSE do front (#82).
 */
export default function Conversa() {
  const { id = "" } = useParams();
  return (
    <>
      <Link to="/" className="text-sm text-emerald-400 underline">
        Voltar para a fila
      </Link>
      <Detalhe id={id} />
    </>
  );
}

function Detalhe({ id }: { id: string }) {
  const sessao = useSessao();
  const cache = useQueryClient();
  const [aviso, setAviso] = useState<{ texto: string; severidade: Severidade } | null>(null);
  const [confirmandoEncerrar, setConfirmandoEncerrar] = useState(false);

  // Link velho, conversa apagada: `404` e `403` não melhoram com nova tentativa, e insistir só
  // atrasa o que a tela tem a dizer.
  const conversa = useQuery({ queryKey: ["conversa", id], queryFn: () => lerConversa(id), retry: false });
  const dono = conversa.data?.dono ?? null;
  const souEu = dono !== null && dono.id === sessao.data?.id;

  useRenovacaoDaPosse(id, conversa.data?.posse_expira_em, souEu);

  const agir = useMutation({
    mutationFn: (pedido: PedidoDePosse) => pedido.acao(id),
    onSuccess: async (resultado, pedido) => {
      if (!resultado.ok) {
        // A recusa mais comum é a posse que mudou de mãos: o texto do corpo já diz quem chegou
        // antes, e reler a conversa faz a tela voltar a dizer a verdade sobre quem está com ela.
        setAviso({ texto: resultado.mensagem || SEM_RESPOSTA, severidade: "erro" });
        await cache.invalidateQueries({ queryKey: ["conversa", id] });
        return;
      }
      setAviso({ texto: pedido.confirmacao, severidade: "informacao" });
      // A resposta da posse traz a conversa **sem** a janela; o que já se sabe da janela fica.
      cache.setQueryData<ConversaDetalhe>(["conversa", id], (velha) =>
        velha ? { ...velha, ...resultado.conversa } : velha,
      );
      await cache.invalidateQueries({ queryKey: ["conversas"] });
    },
  });

  if (conversa.isPending) {
    return <Esqueleto rotulo="Carregando a conversa…" />;
  }
  if (conversa.isError) {
    return (
      <>
        <h1 className="text-2xl font-semibold">Conversa</h1>
        <Aviso
          ancora="area"
          severidade="erro"
          texto={conversa.error instanceof Error ? conversa.error.message : SEM_RESPOSTA}
        />
        <button
          onClick={() => void conversa.refetch()}
          className="mt-3 rounded border border-neutral-700 px-3 py-1 text-sm hover:bg-neutral-900"
        >
          Tentar de novo
        </button>
      </>
    );
  }

  const dados = conversa.data;
  const contato = dados.contato.nome || dados.contato.telefone || "Contato sem número";
  return (
    <>
      <header className="mt-3">
        <h1 className="text-2xl font-semibold">{contato}</h1>
        <p className="mt-1 text-sm text-neutral-400">
          {ROTULO_DO_ESTADO[dados.estado]} · {quemTemAConversa(dados, souEu)}
        </p>
      </header>

      <div className="mt-4 flex flex-wrap gap-3">
        {dados.estado === "encerrada" ? null : souEu ? (
          <>
            <BotaoDaPosse rotulo="Liberar" ocupado={agir.isPending} aoClicar={() => agir.mutate(PEDIDO_LIBERAR)} />
            {confirmandoEncerrar ? (
              <>
                <span className="text-sm text-neutral-300">
                  Encerrar tira a conversa da fila; as mensagens ficam no histórico, e a próxima
                  mensagem do contato abre outra.
                </span>
                <BotaoDaPosse
                  rotulo="Confirmar encerramento"
                  ocupado={agir.isPending}
                  aoClicar={() => {
                    setConfirmandoEncerrar(false);
                    agir.mutate(PEDIDO_ENCERRAR);
                  }}
                />
                <BotaoDaPosse rotulo="Cancelar" ocupado={false} aoClicar={() => setConfirmandoEncerrar(false)} />
              </>
            ) : (
              <BotaoDaPosse rotulo="Encerrar" ocupado={agir.isPending} aoClicar={() => setConfirmandoEncerrar(true)} />
            )}
          </>
        ) : (
          // Assumir a conversa de outro é permitido **tentar**: o servidor responde `409` dizendo
          // quem chegou antes, e é a tela que mostra isso, em vez de esconder a ação.
          <BotaoDaPosse rotulo="Assumir conversa" ocupado={agir.isPending} aoClicar={() => agir.mutate(PEDIDO_ASSUMIR)} />
        )}
      </div>

      {aviso && <Aviso ancora="area" severidade={aviso.severidade} texto={aviso.texto} />}

      <Thread id={id} contato={contato} />
      <Compositor conversa={dados} souEu={souEu} />
    </>
  );
}

/** O pedido de posse: a ação e o que a tela confirma quando ela dá certo. */
type PedidoDePosse = { acao: (id: string) => Promise<ResultadoDaPosse>; confirmacao: string };

const PEDIDO_ASSUMIR: PedidoDePosse = { acao: assumirConversa, confirmacao: "Você assumiu a conversa." };
const PEDIDO_LIBERAR: PedidoDePosse = { acao: liberarConversa, confirmacao: "A conversa voltou para a fila." };
const PEDIDO_ENCERRAR: PedidoDePosse = { acao: encerrarConversa, confirmacao: "Conversa encerrada." };

/**
 * quemTemAConversa é a frase da posse: quem está com ela, ou por que ninguém está. A conversa
 * humana **sem dono** é a respondida pelo app (ADR-016), e dizê-lo evita a leitura de que a
 * inbox perdeu alguma coisa.
 */
function quemTemAConversa(conversa: ConversaDetalhe, souEu: boolean): string {
  if (conversa.estado === "encerrada") {
    return "encerrada: ela saiu da fila, e ninguém a atende";
  }
  if (souEu) {
    return "você está com a conversa, e a posse se renova enquanto esta tela estiver aberta";
  }
  if (conversa.estado === "bot") {
    return "com o bot";
  }
  if (conversa.dono) {
    return `assumida por ${conversa.dono.email}`;
  }
  if (conversa.estado === "aguardando_humano") {
    return "ninguém assumiu ainda: ela está na fila";
  }
  return "sem dono na inbox — a resposta pode ter vindo pelo app";
}

/**
 * useRenovacaoDaPosse mantém a posse viva enquanto a tela está aberta (ADR-005), e para quando ela
 * deixa de ser nossa. O prazo **não** é constante de tela: sai da posse que o servidor devolveu, e
 * renova um quarto dela — é o que faz o mesmo código servir aos 2 minutos de produção (renovados a
 * cada 30 s, com folga para três heartbeats perdidos) e aos segundos do e2e.
 */
function useRenovacaoDaPosse(id: string, posseExpiraEm: string | null | undefined, souEu: boolean) {
  const cache = useQueryClient();
  useEffect(() => {
    if (!souEu || !posseExpiraEm) {
      return;
    }
    const restante = new Date(posseExpiraEm).getTime() - Date.now();
    const relogio = setTimeout(async () => {
      const resultado = await renovarPosse(id);
      if (!resultado.ok) {
        // A posse se foi: a varredura recolheu, ou outro assumiu. A tela relê a conversa, e passa a
        // mostrar quem está com ela — a recusa não vira aviso, porque a própria tela a explica.
        await cache.invalidateQueries({ queryKey: ["conversa", id] });
        return;
      }
      cache.setQueryData<ConversaDetalhe>(["conversa", id], (velha) =>
        velha ? { ...velha, ...resultado.conversa } : velha,
      );
    }, Math.max(1_000, Math.floor(restante / 4)));
    return () => clearTimeout(relogio);
  }, [id, posseExpiraEm, souEu, cache]);
}

function BotaoDaPosse({ rotulo, ocupado, aoClicar }: { rotulo: string; ocupado: boolean; aoClicar: () => void }) {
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

/**
 * Compositor é a área da resposta (#81), **desabilitada**: o envio ainda não existe, e quem olha a
 * tela precisa saber por que não consegue responder — não ter a posse, ou a conversa estar
 * encerrada. A área fica aqui para o lugar dela estar visível desde a #80.
 */
function Compositor({ conversa, souEu }: { conversa: ConversaDetalhe; souEu: boolean }) {
  return (
    <section className="mt-6 rounded-lg border border-neutral-800 p-4">
      <h2 className="text-sm font-medium">Resposta</h2>
      <textarea
        aria-label="Resposta"
        disabled
        rows={3}
        className="mt-2 w-full rounded border border-neutral-800 bg-neutral-900 px-3 py-2 text-sm disabled:opacity-60"
      />
      <p className="mt-2 text-sm text-neutral-400">{motivoDaRecusa(conversa, souEu)}</p>
      <button
        disabled
        className="mt-3 rounded bg-emerald-600 px-4 py-2 font-medium text-white disabled:opacity-40"
      >
        Enviar
      </button>
    </section>
  );
}

function motivoDaRecusa(conversa: ConversaDetalhe, souEu: boolean): string {
  if (conversa.estado === "encerrada") {
    return "A conversa está encerrada; nada mais sai por aqui.";
  }
  if (souEu) {
    return "A resposta entra com o compositor.";
  }
  if (conversa.dono) {
    return `Assumida por ${conversa.dono.email}: quem responde é quem tem a posse.`;
  }
  return "Assuma a conversa para responder.";
}

/** Thread é o histórico: as páginas vêm do fim para o começo, e a thread se lê do começo para o fim. */
function Thread({ id, contato }: { id: string; contato: string }) {
  const thread = useInfiniteQuery({
    queryKey: ["mensagens", id],
    queryFn: ({ pageParam }) => listarMensagens(id, pageParam ?? undefined),
    initialPageParam: null as string | null,
    getNextPageParam: (ultima) => ultima.anterior ?? undefined,
  });

  const paginas = thread.data?.pages ?? [];
  const mensagens = [...paginas].reverse().flatMap((pagina) => pagina.mensagens);

  return (
    <section className="mt-6">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <h2 className="text-sm font-medium">Histórico</h2>
        {thread.hasNextPage && (
          <button
            onClick={() => void thread.fetchNextPage()}
            disabled={thread.isFetchingNextPage}
            className="rounded border border-neutral-700 px-3 py-1 text-sm hover:bg-neutral-900 disabled:opacity-60"
          >
            {thread.isFetchingNextPage ? "Carregando…" : "Carregar anteriores"}
          </button>
        )}
      </div>

      {thread.isPending ? (
        <Esqueleto rotulo="Carregando o histórico…" />
      ) : thread.isError ? (
        <Aviso
          ancora="area"
          severidade="erro"
          texto={thread.error instanceof Error ? thread.error.message : SEM_RESPOSTA}
        />
      ) : mensagens.length === 0 ? (
        <Aviso ancora="area" severidade="informacao" texto="Nenhuma mensagem nesta conversa." />
      ) : (
        <ul className="mt-3 space-y-3">
          {mensagens.map((mensagem) => (
            <Bolha key={mensagem.id} mensagem={mensagem} contato={contato} />
          ))}
        </ul>
      )}
    </section>
  );
}

function Bolha({ mensagem, contato }: { mensagem: Mensagem; contato: string }) {
  const nossa = mensagem.direcao === "saida";
  const marcas = marcasDaMensagem(mensagem);
  return (
    <li className={nossa ? "flex flex-col items-end" : "flex flex-col items-start"}>
      <div
        className={`max-w-[75%] rounded-lg border px-3 py-2 ${
          nossa ? "border-emerald-900 bg-emerald-950/40" : "border-neutral-800 bg-neutral-900"
        }`}
      >
        {/* Conteúdo de terceiro é texto puro: quebra de linha preservada, e nada de HTML. */}
        <p className="text-sm whitespace-pre-wrap break-words">{textoDaMensagem(mensagem)}</p>
      </div>
      <p className="mt-1 text-xs text-neutral-500">
        {autorDaMensagem(mensagem, contato)} · {quando(mensagem.ocorrida_em)}
        {marcas.length > 0 ? ` · ${marcas.join(" · ")}` : ""}
      </p>
    </li>
  );
}

/** Esqueleto é a forma de um pedaço da tela antes de ele chegar, sem spinner de página inteira. */
function Esqueleto({ rotulo }: { rotulo: string }) {
  return (
    <>
      <p role="status" className="sr-only">
        {rotulo}
      </p>
      <div aria-hidden className="mt-3 space-y-2">
        {[0, 1, 2].map((linha) => (
          <div key={linha} className="h-8 animate-pulse rounded bg-neutral-900" />
        ))}
      </div>
    </>
  );
}
