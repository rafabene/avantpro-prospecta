import { useEffect, useRef, useState } from "react";
import { Link, useParams } from "react-router";
import type { UseQueryResult } from "@tanstack/react-query";
import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  SEM_RESPOSTA,
  assumirConversa,
  catalogoDeTemplates,
  encerrarConversa,
  enviarMensagem,
  lerConversa,
  liberarConversa,
  listarMensagens,
  renovarPosse,
  type ConversaDetalhe,
  type ErroDeCampo,
  type Mensagem,
  type PedidoDeEnvio,
  type ResultadoDaPosse,
  type TemplateDoCatalogo,
} from "../api/client";
import { useSessao } from "../sessao";
import {
  ROTULO_DA_CATEGORIA,
  ROTULO_DO_ESTADO,
  ROTULO_DO_MOTIVO,
  autorDaMensagem,
  dinheiro,
  marcasDaMensagem,
  quando,
  restanteDaJanela,
  textoDaMensagem,
} from "./dicionario";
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
      {/* A chave por conversa remonta a tela ao trocar de conversa: sem ela, o texto digitado numa
          conversa apareceria na outra. */}
      <Detalhe key={id} id={id} />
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
 * Compositor é a resposta do dono da conversa (#81).
 *
 * O **modo é do servidor**, não da tela: com a janela de mensagem livre aberta, texto livre; fora
 * dela, template aprovado — e não existe campo de texto livre fora da janela. A escolha do template
 * mostra categoria e custo antes de confirmar, e a recusa **não perde o que foi digitado**: quando a
 * janela fecha no meio da digitação, o modo troca, o texto fica guardado à vista, e a tela diz por
 * quê.
 */
function Compositor({ conversa, souEu }: { conversa: ConversaDetalhe; souEu: boolean }) {
  const cache = useQueryClient();
  const [agora, setAgora] = useState(() => new Date());
  const [texto, setTexto] = useState("");
  const [escolhido, setEscolhido] = useState("");
  const [variaveis, setVariaveis] = useState<Record<string, string>>({});
  // A chave da mensagem composta: a mesma entre tentativas (o duplo clique repete a mesma mensagem),
  // e **nova** a cada envio aceito — a mensagem seguinte é outra mensagem. A recusa não a gasta,
  // porque só o aceite grava a chave no servidor.
  const [chave, setChave] = useState(() => crypto.randomUUID());
  const [aviso, setAviso] = useState<{ texto: string; severidade: Severidade } | null>(null);
  const [errosDeCampo, setErrosDeCampo] = useState<ErroDeCampo[]>([]);

  const aberta = conversa.janela_aberta;
  const encerrada = conversa.estado === "encerrada";
  const podeResponder = souEu && !encerrada;

  // O relógio anda para a janela ser **vista** fechando, e não descoberta na próxima recusa.
  useEffect(() => {
    const relogio = setInterval(() => setAgora(new Date()), 30_000);
    return () => clearInterval(relogio);
  }, []);
  useEffect(() => {
    if (!aberta || !conversa.janela_expira_em) {
      return;
    }
    if (new Date(conversa.janela_expira_em).getTime() <= agora.getTime()) {
      // Chegou a hora: quem sabe se a janela está aberta é o servidor, e é ele que a tela consulta.
      void cache.invalidateQueries({ queryKey: ["conversa", conversa.id] });
    }
  }, [aberta, conversa.janela_expira_em, conversa.id, agora, cache]);

  // A troca de modo do servidor para a tela avisa quem estava escrevendo: o campo de texto teria
  // sumido sem explicação.
  const eraAberta = useRef(aberta);
  useEffect(() => {
    if (eraAberta.current && !aberta && podeResponder) {
      setAviso({
        texto: "A janela de mensagem livre fechou. O texto que você escreveu ficou guardado aqui.",
        severidade: "atencao",
      });
    }
    eraAberta.current = aberta;
  }, [aberta, podeResponder]);

  const catalogo = useQuery({
    queryKey: ["templates"],
    queryFn: catalogoDeTemplates,
    enabled: podeResponder && !aberta,
  });
  const template = catalogo.data?.find((t) => t.nome === escolhido);

  const enviar = useMutation({
    mutationFn: (pedido: PedidoDeEnvio) => enviarMensagem(conversa.id, pedido, chave),
    onSuccess: async (resultado) => {
      if (!resultado.ok) {
        // A recusa é do servidor, e cada código diz o que a tela faz: a janela que fechou troca o
        // modo, e a posse que se foi faz a tela reler a conversa.
        setErrosDeCampo(resultado.campos);
        setAviso({ texto: resultado.mensagem || SEM_RESPOSTA, severidade: "erro" });
        if (["JANELA_FECHADA", "SEM_POSSE", "POSSE_DE_OUTRO", "CONVERSA_ENCERRADA"].includes(resultado.codigo)) {
          await cache.invalidateQueries({ queryKey: ["conversa", conversa.id] });
        }
        return;
      }
      setTexto("");
      setVariaveis({});
      setErrosDeCampo([]);
      setAviso(null);
      setChave(crypto.randomUUID());
      await cache.invalidateQueries({ queryKey: ["mensagens", conversa.id] });
    },
  });

  if (!podeResponder) {
    return (
      <section className="mt-6 rounded-lg border border-neutral-800 p-4">
        <h2 className="text-sm font-medium">Resposta</h2>
        <p className="mt-2 text-sm text-neutral-400">{motivoDaRecusa(conversa)}</p>
      </section>
    );
  }

  function enviarOQueFoiComposto() {
    setAviso(null);
    setErrosDeCampo([]);
    enviar.mutate(aberta ? { texto } : { template: { nome: escolhido, variaveis } });
  }

  return (
    <section className="mt-6 rounded-lg border border-neutral-800 p-4">
      <div className="flex flex-wrap items-baseline justify-between gap-2">
        <h2 className="text-sm font-medium">Resposta</h2>
        {aberta ? (
          <p className="text-xs text-neutral-400">
            A janela de mensagem livre fecha em {restanteDaJanela(conversa.janela_expira_em, agora)}.
          </p>
        ) : (
          <p className="text-xs text-neutral-400">A janela está fechada: fora dela, só template aprovado.</p>
        )}
      </div>

      {aberta ? (
        <label className="mt-2 block">
          <span className="sr-only">Mensagem</span>
          <textarea
            aria-label="Mensagem"
            rows={3}
            value={texto}
            onChange={(e) => setTexto(e.target.value)}
            className="w-full rounded border border-neutral-700 bg-neutral-900 px-3 py-2 text-sm"
          />
        </label>
      ) : (
        <EscolhaDeTemplate
          catalogo={catalogo}
          escolhido={escolhido}
          template={template}
          variaveis={variaveis}
          errosDeCampo={errosDeCampo}
          aoEscolher={(nome) => {
            setEscolhido(nome);
            setVariaveis({});
            setErrosDeCampo([]);
          }}
          aoPreencher={(nome, valor) => setVariaveis((antes) => ({ ...antes, [nome]: valor }))}
        />
      )}

      {/* O texto digitado sobrevive à troca de modo: fora da janela ele não sai, e sumir com ele
          seria perder o que o atendente escreveu. */}
      {!aberta && texto.trim() !== "" && (
        <p className="mt-3 rounded border border-neutral-700 bg-neutral-900 px-3 py-2 text-sm text-neutral-300">
          Guardei o que você escreveu: <span className="whitespace-pre-wrap">{texto}</span>
        </p>
      )}

      {aviso && <Aviso ancora="formulario" severidade={aviso.severidade} texto={aviso.texto} />}

      <button
        onClick={enviarOQueFoiComposto}
        disabled={enviar.isPending || (aberta ? texto.trim() === "" : escolhido === "")}
        className="mt-3 rounded bg-emerald-600 px-4 py-2 font-medium text-white disabled:opacity-40"
      >
        {enviar.isPending ? "Enviando…" : "Enviar"}
      </button>
    </section>
  );
}

/**
 * EscolhaDeTemplate é o modo de fora da janela: o catálogo do canal, com categoria e **custo** antes
 * de confirmar (#202), as variáveis que o template exige e o texto aprovado. O template que o canal
 * não deixa enviar aparece, e diz por quê — escondê-lo faria o atendente procurar o que não existe.
 */
function EscolhaDeTemplate({
  catalogo,
  escolhido,
  template,
  variaveis,
  errosDeCampo,
  aoEscolher,
  aoPreencher,
}: {
  catalogo: UseQueryResult<TemplateDoCatalogo[]>;
  escolhido: string;
  template: TemplateDoCatalogo | undefined;
  variaveis: Record<string, string>;
  errosDeCampo: ErroDeCampo[];
  aoEscolher: (nome: string) => void;
  aoPreencher: (nome: string, valor: string) => void;
}) {
  if (catalogo.isPending) {
    return <p className="mt-2 text-sm text-neutral-400">Carregando o catálogo de templates…</p>;
  }
  if (catalogo.isError) {
    return <Aviso ancora="formulario" severidade="erro" texto={(catalogo.error as Error).message} />;
  }
  const templates = catalogo.data ?? [];
  if (templates.length === 0) {
    return <Aviso ancora="formulario" severidade="informacao" texto="O canal não tem template aprovado." />;
  }

  return (
    <>
      <label className="mt-2 block text-sm" htmlFor="template">
        Template
      </label>
      <select
        id="template"
        value={escolhido}
        onChange={(e) => aoEscolher(e.target.value)}
        className="mt-1 w-full rounded border border-neutral-700 bg-neutral-900 px-3 py-2 text-sm"
      >
        <option value="">Escolha um template…</option>
        {templates.map((t) => (
          <option key={t.nome} value={t.nome} disabled={!t.enviavel}>
            {t.nome} · {ROTULO_DA_CATEGORIA[t.categoria]} · {dinheiro(t.custo_centavos)}
            {t.enviavel ? "" : ` — ${ROTULO_DO_MOTIVO[t.motivo ?? ""] ?? "não está aprovado"}`}
          </option>
        ))}
      </select>

      {template && (
        <>
          <p className="mt-2 text-sm text-neutral-400">
            {ROTULO_DA_CATEGORIA[template.categoria]} · custo estimado {dinheiro(template.custo_centavos)} ·{" "}
            {template.idioma}
          </p>
          {template.variaveis.map((nome) => {
            const erro = errosDeCampo.find((e) => e.field === `template.variaveis.${nome}`);
            return (
              <label key={nome} className="mt-2 block text-sm">
                {nome}
                <input
                  aria-label={nome}
                  aria-describedby={erro ? `erro-${nome}` : undefined}
                  value={variaveis[nome] ?? ""}
                  onChange={(e) => aoPreencher(nome, e.target.value)}
                  className="mt-1 w-full rounded border border-neutral-700 bg-neutral-900 px-3 py-2"
                />
                {erro && (
                  <span id={`erro-${nome}`} className="text-xs text-red-300">
                    {erro.message}
                  </span>
                )}
              </label>
            );
          })}
          <p className="mt-3 rounded border border-neutral-800 bg-neutral-950 px-3 py-2 text-sm whitespace-pre-wrap text-neutral-300">
            {template.corpo}
          </p>
        </>
      )}
    </>
  );
}

/**
 * motivoDaRecusa é por que a resposta está fora do ar: a conversa é de outro (quem responde é quem
 * tem a posse), ninguém a assumiu, ou ela está encerrada. Só é chamada quando a resposta **não** é
 * de quem está na tela.
 */
function motivoDaRecusa(conversa: ConversaDetalhe): string {
  if (conversa.estado === "encerrada") {
    return "A conversa está encerrada; nada mais sai por aqui.";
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
