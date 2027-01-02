import { useEffect, useRef, useState, type ReactNode } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  ErroDaApi,
  SEM_RESPOSTA,
  lerPlaybook,
  salvarPlaybook,
  type CategoriaDeEnvio,
  type Falha,
  type FonteDeAlternativas,
  type MarcadorDaEscola,
  type TipoDeResposta,
} from "../api/client";
import {
  CATEGORIAS_DE_ENVIO,
  FONTES_DE_ALTERNATIVAS,
  GRUPOS_DE_MENSAGENS,
  GRUPOS_DE_TEXTO_DA_ESCOLA,
  GRUPO_DAS_DESCONHECIDAS,
  ONDE_NASCEM_AS_ALTERNATIVAS,
  O_QUE_A_CATEGORIA_SIGNIFICA,
  ROTULO_DA_CATEGORIA_DE_ENVIO,
  ROTULO_DA_FONTE_DE_ALTERNATIVAS,
  ROTULO_DO_TIPO_DE_RESPOSTA,
  TIPOS_DE_RESPOSTA,
  grupoDaMensagem,
  oQueAconteceNoEnvio,
  perguntaDoMarcador,
  quandoSai,
  rotuloDaMensagem,
  textoDaEscolaDoMarcador,
} from "./dicionario";
import {
  MARCADORES_DA_ESCOLA,
  alternativaVazia,
  marcadoresEmBranco,
  marcadoresNoTexto,
  pendenciasDaMensagem,
  perguntaVazia,
  playbookDoRascunho,
  porQueNaoSai,
  porQueNaoSaiCurto,
  rascunhoDoPlaybook,
  rascunhoNovo,
  semAcento,
  situacaoDoTemplate,
  type PendenciaDaMensagem,
  type RascunhoDeMensagem,
  type RascunhoDePergunta,
  type RascunhoDePlaybook,
  type RascunhoDeTextoDaEscola,
} from "./rascunhoDoPlaybook";
import { Mensagem } from "./Mensagem";
import { RecusaDePapel } from "./SoPapel";
import { SECOES } from "./navegacao";

/**
 * A tela do **playbook** (#101, ADR-024): o roteiro da escola como dado, editado no lugar.
 *
 * Ela edita o **conjunto** e o salva de uma vez — o `PUT` do playbook inteiro, no padrão da tela da
 * política de atendimento —: a configuração, as perguntas, os textos com a categoria de envio, as
 * palavras-chave, os números de teste e os textos da escola. **Salvar vale na hora**: não há rascunho
 * nem publicar, e cada edição é um **ato auditado** (ADR-024, regra 3).
 *
 * ## O que a tela esconde, e por quê
 *
 * A tela não é o contrato. O contrato fala `nome`, `escolha_id`, `ordem`, `fonte_alternativas`,
 * `utility` e nove marcadores em caixa alta; a dona da escola fala turma, aula experimental, matrícula
 * e responsável. Aqui, o **encanamento sai da mão dela** e passa a ser derivado ou a viver num
 * "detalhe técnico":
 *
 * - a **ordem** da pergunta e da alternativa é a **posição na lista** — a escola reordena, não digita;
 * - a **chave** (`q_nome`, `lembrete_d_menos_1`) e o **id da escolha** existem e não se digitam: os que
 *   já existem são preservados, e os novos saem de um *slug* do que ela escreveu. A chave do texto
 *   **é** o nome do template no provedor (ADR-025), e por isso ela aparece — mas em segundo plano;
 * - o **marcador** (`[ENDEREÇO]`) é o outro lado do dado da escola, e a tela mostra as duas pontas
 *   juntas: *este campo aparece nestas mensagens*, e *esta mensagem espera este campo*.
 *
 * ## A tripa, e o que a resolve
 *
 * São quarenta e tantos textos. A resposta **não** é esconder o formulário em abas: o `PUT` é do
 * **conjunto**, e uma recusa pode estar na parte que a aba escondeu — longe dos olhos de quem salvou.
 * O que a tela faz é o inverso: **agrupa** as mensagens pelo momento do atendimento, **fecha** o que
 * está pronto, **abre** o que falta e mostra, no topo, **o que falta** — que é a pergunta com que a
 * escola chega. O que fica escondido **abre sozinho** quando o servidor recusa um campo lá dentro
 * (`data-erro`), e a tela rola até ele.
 */
export default function Playbook() {
  return (
    <>
      <h1 className="text-2xl font-semibold">Playbook</h1>
      <p className="mt-1 text-sm text-neutral-400">
        O roteiro da conversa: as perguntas que o bot faz, o que ele escreve em cada momento, os
        textos da escola e as palavras que começam a conversa. <strong>Salvar vale na hora</strong> — a
        conversa passa a usar o que está aqui na mensagem seguinte —, e cada edição fica registrada na
        auditoria.
      </p>
      <Editor />
    </>
  );
}

/**
 * De que parte do roteiro um campo do contrato é — o eixo "onde" do erro do servidor. O `field` vem
 * como o contrato o nomeia (`mensagens[3].categoria`), e é ele que leva a recusa até o cartão que a
 * causou, mesmo que a tela o mantenha fechado.
 */
function parteDoCampo(campo: string): { parte: string; indice: number } {
  const comIndice = /^([a-z_]+)\[(\d+)\]/.exec(campo);
  if (comIndice) {
    return { parte: comIndice[1] ?? "", indice: Number(comIndice[2]) };
  }
  return { parte: campo.split(/[.[]/)[0] ?? "", indice: -1 };
}

/** O id da seção da tela em que cada parte do roteiro mora — é o que marca e para onde a tela rola. */
const SECAO_DA_PARTE: Record<string, string> = {
  avaliacao_idade_min: "ajustes",
  avaliacao_idade_max: "ajustes",
  retorno_meses: "ajustes",
  latitude: "ajustes",
  longitude: "ajustes",
  link_mapa: "ajustes",
  perguntas: "perguntas",
  mensagens: "mensagens",
  palavras_chave: "como-comeca",
  numeros_teste: "numeros-de-teste",
  textos_da_escola: "textos-da-escola",
};

/** secaoDoCampo diz em que seção da tela o campo recusado aparece. */
function secaoDoCampo(campo: string): string {
  return SECAO_DA_PARTE[parteDoCampo(campo).parte] ?? "";
}

function Editor() {
  const cache = useQueryClient();
  const playbook = useQuery({ queryKey: ["playbook"], queryFn: lerPlaybook });
  const [rascunho, setRascunho] = useState<RascunhoDePlaybook | null>(null);
  const [falha, setFalha] = useState<Falha | null>(null);
  const [aviso, setAviso] = useState("");
  const [alterado, setAlterado] = useState(false);
  // O que a escola abriu e fechou à mão. O que não está aqui segue o padrão: aberto quando **falta**
  // algo ali, fechado quando está pronto.
  const [abertos, setAbertos] = useState<Record<string, boolean>>({});
  const [busca, setBusca] = useState("");
  const [soOQueFalta, setSoOQueFalta] = useState(false);
  const formulario = useRef<HTMLFormElement>(null);

  // O rascunho nasce da leitura e se refaz quando ela muda (depois de salvar, o playbook relido vem do
  // servidor, com o `template_aprovado` já recalculado). O admin edita o rascunho, e é ele que o botão
  // envia.
  useEffect(() => {
    if (playbook.data) {
      setRascunho(rascunhoDoPlaybook(playbook.data));
      setAlterado(false);
    }
  }, [playbook.data]);

  const salvar = useMutation({
    mutationFn: salvarPlaybook,
    onSuccess: (resultado) => {
      setAviso("");
      if (!resultado.ok) {
        setFalha(resultado);
        return;
      }
      setFalha(null);
      setAlterado(false);
      setAviso("Playbook salvo. A mudança já vale — a conversa lê o playbook como ele está.");
      // O servidor passa a ler o novo roteiro na próxima requisição; o cache, aqui, é que precisa
      // saber. A auditoria muda junto, e é ela que prova o ato.
      void cache.invalidateQueries({ queryKey: ["playbook"] });
      void cache.invalidateQueries({ queryKey: ["auditoria"] });
    },
  });

  // A recusa do `PUT` é do **conjunto**: o campo recusado pode estar num grupo fechado, ou a três
  // seções de onde a escola estava. Depois de o React abrir o que o esconde, a tela **leva** até o
  // primeiro deles: sem isto, a recusa vira o pior tipo de mistério — *"não salvou e eu não vejo por
  // quê"*. O foco não se move sozinho (o padrão de acessibilidade o proíbe); a rolagem, sim.
  useEffect(() => {
    if (!falha) {
      return;
    }
    const alvo = formulario.current?.querySelector<HTMLElement>("[data-erro]");
    alvo?.scrollIntoView?.({ block: "center" });
  }, [falha]);

  if (playbook.isError && rascunho === null) {
    const codigo = playbook.error instanceof ErroDaApi ? playbook.error.codigo : "";
    // O `403` do papel que mudou no servidor não é falha: é a recusa (ADR-018).
    if (codigo === "FORBIDDEN") {
      return <RecusaDePapel secao={SECOES.playbook} />;
    }
    // O `404` é **estado**, não falha: não existe playbook. A escola nunca o configurou, e a tela
    // convida a começar — o valor vazio é permitido, e é o seed que normalmente traz o roteiro.
    if (codigo === "NOT_FOUND") {
      return <NaoConfigurado aoComecar={() => setRascunho(rascunhoNovo())} />;
    }
    return (
      <>
        <Mensagem
          ancora="area"
          severidade="erro"
          texto={playbook.error instanceof Error ? playbook.error.message : SEM_RESPOSTA}
        />
        <div className="mt-3">
          <button
            onClick={() => void playbook.refetch()}
            disabled={playbook.isFetching}
            className="rounded border border-neutral-700 px-3 py-1 text-sm hover:bg-neutral-900 disabled:opacity-60"
          >
            Tentar de novo
          </button>
        </div>
      </>
    );
  }

  if (!rascunho) {
    return <Esqueleto />;
  }

  const emBranco = marcadoresEmBranco(rascunho.textosDaEscola);
  const secoesComErro = new Set(
    (falha?.campos ?? []).map((c) => secaoDoCampo(c.field ?? "")).filter((secao) => secao !== ""),
  );

  /** erroDoCampo acha a mensagem que o servidor mandou para um campo do contrato. */
  function erroDoCampo(campo: string): string | undefined {
    return falha?.campos.find((c) => c.field === campo)?.message;
  }

  /** erroNoItem diz se o servidor recusou algum campo **deste** item — o que o abre e o destaca. */
  function erroNoItem(parte: string, indice: number): boolean {
    return (falha?.campos ?? []).some((c) => {
      const campo = parteDoCampo(c.field ?? "");
      return campo.parte === parte && campo.indice === indice;
    });
  }

  /**
   * erroDaParte é o erro da **parte** e não de um item dela: a configuração (que não é lista) e o que
   * o servidor recusou na lista sem apontar a linha. Filtrar por `indice === -1` é o que impede a
   * mesma mensagem de aparecer duas vezes — colada no campo e de novo no rodapé da lista.
   */
  function erroDaParte(parte: string): string | undefined {
    return (falha?.campos ?? []).find((c) => {
      const campo = parteDoCampo(c.field ?? "");
      return campo.parte === parte && campo.indice === -1;
    })?.message;
  }

  /** editar aplica a mudança ao rascunho e marca que a tela deixou de refletir o banco. */
  function editar(mudar: (atual: RascunhoDePlaybook) => RascunhoDePlaybook) {
    setAviso("");
    setAlterado(true);
    setRascunho((atual) => (atual ? mudar(atual) : atual));
  }

  function editarPergunta(i: number, mudar: (q: RascunhoDePergunta) => RascunhoDePergunta) {
    editar((r) => ({ ...r, perguntas: r.perguntas.map((q, k) => (k === i ? mudar(q) : q)) }));
  }

  /** mover troca a pergunta de lugar na lista. É o **único** jeito de mudar a ordem do fluxo: a
   * ordem que o servidor guarda é a posição que ela ocupa aqui. */
  function moverPergunta(i: number, passo: number) {
    editar((r) => {
      const destino = i + passo;
      if (destino < 0 || destino >= r.perguntas.length) {
        return r;
      }
      const perguntas = [...r.perguntas];
      const [movida] = perguntas.splice(i, 1);
      perguntas.splice(destino, 0, movida!);
      return { ...r, perguntas };
    });
  }

  function editarMensagem(i: number, mudanca: Partial<RascunhoDeMensagem>) {
    editar((r) => ({ ...r, mensagens: r.mensagens.map((m, k) => (k === i ? { ...m, ...mudanca } : m)) }));
  }

  function editarTextoDaEscola(i: number, valor: string) {
    editar((r) => ({
      ...r,
      textosDaEscola: r.textosDaEscola.map((t, k) => (k === i ? { ...t, valor } : t)),
    }));
  }

  function enviar() {
    if (!rascunho) {
      return;
    }
    setAviso("");
    salvar.mutate(playbookDoRascunho(rascunho));
  }

  // O `422` do playbook não traz `detail` — a falha é do roteiro inteiro, e o motivo mora no campo —,
  // então o resumo do topo é nosso quando ele falta.
  const resumoDaFalha = falha ? falha.mensagem || "O playbook não foi salvo. Corrija os campos destacados." : "";

  return (
    <>
      <ResumoDoPlaybook rascunho={rascunho} secoesComErro={secoesComErro} />

      <form
        ref={formulario}
        className="mt-4 max-w-3xl"
        onSubmit={(evento) => {
          evento.preventDefault();
          enviar();
        }}
      >
        {falha && <Mensagem ancora="formulario" severidade="erro" texto={resumoDaFalha} />}
        {aviso && <Mensagem ancora="area" severidade="informacao" texto={aviso} />}

        <SecaoDosTextosDaEscola
          textosDaEscola={rascunho.textosDaEscola}
          mensagens={rascunho.mensagens}
          emBranco={emBranco}
          temErro={secoesComErro.has("textos-da-escola")}
          erroDoCampo={erroDoCampo}
          erroDaParte={erroDaParte}
          editarTextoDaEscola={editarTextoDaEscola}
        />
        <SecaoDasPerguntas
          perguntas={rascunho.perguntas}
          temErro={secoesComErro.has("perguntas")}
          erroDoCampo={erroDoCampo}
          erroNoItem={erroNoItem}
          erroDaParte={erroDaParte}
          editarPergunta={editarPergunta}
          editar={editar}
          moverPergunta={moverPergunta}
        />
        <SecaoDasMensagens
          mensagens={rascunho.mensagens}
          emBranco={emBranco}
          temErro={secoesComErro.has("mensagens")}
          busca={busca}
          aoBuscar={setBusca}
          soOQueFalta={soOQueFalta}
          aoFiltrar={setSoOQueFalta}
          abertos={abertos}
          aoAlternar={(chave, padrao) =>
            setAbertos((atual) => ({ ...atual, [chave]: !(atual[chave] ?? padrao) }))
          }
          erroDoCampo={erroDoCampo}
          erroNoItem={erroNoItem}
          editarMensagem={editarMensagem}
        />
        <SecaoDasPalavrasChave
          rascunho={rascunho}
          temErro={secoesComErro.has("como-comeca")}
          erroDoCampo={erroDoCampo}
          erroDaParte={erroDaParte}
          editar={editar}
        />
        <SecaoDosNumerosDeTeste
          rascunho={rascunho}
          temErro={secoesComErro.has("numeros-de-teste")}
          erroDoCampo={erroDoCampo}
          erroDaParte={erroDaParte}
          editar={editar}
        />
        <SecaoDosAjustes
          rascunho={rascunho}
          temErro={secoesComErro.has("ajustes")}
          erroDoCampo={erroDoCampo}
          editar={editar}
        />

        {/* A barra fica colada no rodapé: com o roteiro inteiro numa página, o botão não pode depender
            de a escola ter rolado até o fim para encontrá-lo. */}
        <div className="sticky bottom-0 z-10 mt-6 flex flex-wrap items-center gap-3 border-t border-neutral-800 bg-neutral-950/95 py-3">
          <button
            type="submit"
            disabled={salvar.isPending}
            className="rounded bg-emerald-700 px-3 py-1 text-sm font-medium hover:bg-emerald-600 disabled:opacity-60"
          >
            {salvar.isPending ? "Salvando…" : "Salvar"}
          </button>
          <span className="text-sm text-neutral-500">
            {alterado
              ? "Há alterações que ainda não foram salvas."
              : "As mudanças valem na hora, sem rascunho nem publicar — e ficam na auditoria."}
          </span>
        </div>
      </form>
    </>
  );
}

/**
 * As palavras-chave valem mais **ditas** do que contadas: a linha do resumo responde "como a conversa
 * começa", e "BALLET · JAZZ" responde — "2 palavras-chave" só informa que existem duas. A partir de
 * quatro o número volta, porque a linha é um mapa da tela, e não a lista.
 */
const PALAVRAS_NA_LINHA = 4;

function resumoDasPalavrasChave(palavras: string[]): string {
  if (palavras.length === 0) return "nenhuma palavra";
  if (palavras.length > PALAVRAS_NA_LINHA) return `${palavras.length} palavras-chave`;
  return palavras.join(" · ");
}

/**
 * ResumoDoPlaybook é o que a escola abre a tela para ver: **o que falta**. Ele não é um índice
 * decorativo — cada linha leva à seção, e cada pendência é a pergunta que ela veio responder.
 *
 * A conta é do **rascunho**, e não do banco: o que está na tela é o que ela acabou de escrever, e é
 * ele que vai ser salvo.
 */
function ResumoDoPlaybook({
  rascunho,
  secoesComErro,
}: {
  rascunho: RascunhoDePlaybook;
  secoesComErro: Set<string>;
}) {
  const emBranco = marcadoresEmBranco(rascunho.textosDaEscola);
  const naoSaem = rascunho.mensagens.filter((m) => pendenciasDaMensagem(m, emBranco).length > 0).length;
  const semTexto = rascunho.perguntas.filter((q) => q.texto.trim() === "").length;

  const linhas: { secao: string; titulo: string; estado: string; alerta: boolean }[] = [
    {
      secao: "textos-da-escola",
      titulo: "O que a escola escreve sobre si",
      estado: emBranco.size
        ? `${emBranco.size} de ${rascunho.textosDaEscola.length} ainda em branco`
        : `${rascunho.textosDaEscola.length} preenchidos`,
      alerta: emBranco.size > 0,
    },
    {
      secao: "perguntas",
      titulo: "Perguntas do atendimento",
      estado: semTexto ? `${semTexto} sem texto` : `${rascunho.perguntas.length} perguntas`,
      alerta: semTexto > 0,
    },
    {
      secao: "mensagens",
      titulo: "Mensagens do roteiro",
      estado: naoSaem
        ? `${naoSaem} de ${rascunho.mensagens.length} ainda não saem`
        : `${rascunho.mensagens.length} mensagens`,
      alerta: naoSaem > 0,
    },
    {
      secao: "como-comeca",
      titulo: "Como a conversa começa",
      estado: resumoDasPalavrasChave(rascunho.palavrasChave),
      alerta: false,
    },
    {
      secao: "numeros-de-teste",
      titulo: "Números de teste",
      estado: `${rascunho.numerosTeste.length} números`,
      alerta: false,
    },
    {
      secao: "ajustes",
      titulo: "Ajustes do atendimento",
      estado: "idade, prazo e mapa",
      alerta: false,
    },
  ];

  return (
    <nav aria-label="O que há nesta tela" className="mt-4 rounded border border-neutral-800 p-3">
      <ul className="space-y-1 text-sm">
        {linhas.map((linha) => (
          <li key={linha.secao} className="flex flex-wrap items-baseline gap-x-2">
            <a href={`#${linha.secao}`} className="text-emerald-400 underline">
              {linha.titulo}
            </a>
            <span className={linha.alerta ? "text-amber-300" : "text-neutral-500"}>{linha.estado}</span>
            {secoesComErro.has(linha.secao) && (
              <span className="rounded border border-red-800 bg-red-950/60 px-1.5 text-xs text-red-200">
                corrija aqui
              </span>
            )}
          </li>
        ))}
      </ul>
    </nav>
  );
}

/**
 * Secao é o casco de cada parte da tela: título de verdade (`h2`, para o documento ter estrutura e
 * para a âncora do resumo ter onde chegar), e a marca de "corrija aqui" quando o servidor recusou
 * algum campo dela.
 */
function Secao({
  id,
  titulo,
  descricao,
  temErro,
  children,
}: {
  id: string;
  titulo: string;
  descricao: ReactNode;
  temErro: boolean;
  children: ReactNode;
}) {
  const idDoTitulo = `titulo-${id}`;
  return (
    <section id={id} aria-labelledby={idDoTitulo} className="mt-6 rounded border border-neutral-800 p-3">
      <h2 id={idDoTitulo} className="flex flex-wrap items-baseline gap-2 text-base font-medium">
        {titulo}
        {temErro && (
          <span className="rounded border border-red-800 bg-red-950/60 px-1.5 text-xs font-normal text-red-200">
            corrija aqui
          </span>
        )}
      </h2>
      <p className="mt-1 text-xs text-neutral-400">{descricao}</p>
      {children}
    </section>
  );
}

/** CampoDeTexto é o campo rotulado simples: rótulo visível, ajuda e o erro do servidor colado nele. */
function CampoDeTexto({
  id,
  rotulo,
  ajuda,
  erro,
  valor,
  aoMudar,
  tipo = "text",
  minimo,
  placeholder,
}: {
  id: string;
  rotulo: string;
  ajuda?: string;
  erro?: string;
  valor: string;
  aoMudar: (valor: string) => void;
  tipo?: "text" | "number";
  minimo?: number;
  placeholder?: string;
}) {
  return (
    <div>
      <label htmlFor={id} className="block text-sm font-medium">
        {rotulo}
      </label>
      {ajuda && <p className="mt-1 text-xs text-neutral-400">{ajuda}</p>}
      <input
        id={id}
        type={tipo}
        min={minimo}
        step={tipo === "number" ? "any" : undefined}
        placeholder={placeholder}
        value={valor}
        onChange={(evento) => aoMudar(evento.target.value)}
        aria-describedby={erro ? `${id}-erro` : undefined}
        className="mt-2 w-full rounded border border-neutral-700 bg-neutral-900 px-2 py-1 text-sm"
      />
      <ErroDeCampo id={`${id}-erro`} texto={erro} />
    </div>
  );
}

/**
 * ErroDeCampo é o erro de campo: ele mora colado no campo que o causou, e não no topo do formulário.
 * O `data-erro` é o que a tela procura para **rolar até o primeiro** quando o conjunto é recusado.
 */
function ErroDeCampo({ id, texto }: { id: string; texto?: string }) {
  if (!texto) {
    return null;
  }
  return (
    <p id={id} data-erro="1" className="mt-1 text-sm text-red-400">
      {texto}
    </p>
  );
}

/**
 * DetalheTecnico é onde vive o encanamento: o nome que o contrato exige e a escola não digita. Ele
 * fica visível para quem precisa dele — o suporte, a auditoria, a aprovação do template —, e fora do
 * caminho de quem só quer escrever o texto. Em telas de 40 itens, isso é a diferença entre ler e
 * desistir.
 */
function DetalheTecnico({ children }: { children: ReactNode }) {
  return (
    <details className="mt-3">
      <summary className="cursor-pointer text-xs text-neutral-500 hover:text-neutral-300">
        Detalhe técnico
      </summary>
      <div className="mt-2 text-xs text-neutral-400">{children}</div>
    </details>
  );
}

/** NomeInterno é a chave crua, como o contrato a guarda: `q_nome`, `lembrete_d_menos_1`. */
function NomeInterno({ nome }: { nome: string }) {
  return (
    <code className="rounded bg-neutral-900 px-1 py-0.5 text-neutral-300">{nome || "criado ao salvar"}</code>
  );
}

type ErroDoCampo = (campo: string) => string | undefined;

/**
 * SecaoDosTextosDaEscola são os **nove campos** que o roteiro lê: o outro lado dos marcadores. Antes,
 * cada um era um retângulo com o nome do dado em caixa alta — `DIFERENCIAL` —, que é
 * vocabulário do produto e não pergunta de ninguém. Aqui cada campo é a **pergunta** que a escola
 * entende, com o marcador (`[DIFERENCIAL]`) e as mensagens que o usam no "detalhe técnico".
 *
 * Eles vêm **primeiro** de propósito: é o que a escola tem de escrever, e é o que hoje mantém a maior
 * parte das mensagens parada (o valor vazio cancela a mensagem — ADR-024, regra 8).
 */
function SecaoDosTextosDaEscola({
  textosDaEscola,
  mensagens,
  emBranco,
  temErro,
  erroDoCampo,
  erroDaParte,
  editarTextoDaEscola,
}: {
  textosDaEscola: RascunhoDeTextoDaEscola[];
  mensagens: RascunhoDeMensagem[];
  emBranco: Set<string>;
  temErro: boolean;
  erroDoCampo: ErroDoCampo;
  erroDaParte: (parte: string) => string | undefined;
  editarTextoDaEscola: (i: number, valor: string) => void;
}) {
  // A ordem da tela é a do dicionário (identidade → acesso → aula → diferencial → valores), e o que o
  // produto não conhece vem depois: nunca sumir com uma linha que o contrato mandou.
  const ordem = [
    ...MARCADORES_DA_ESCOLA.filter((m) => textosDaEscola.some((t) => t.marcador === m)),
    ...textosDaEscola.map((t) => t.marcador).filter((m) => !MARCADORES_DA_ESCOLA.includes(m)),
  ];
  const indiceDe = (marcador: MarcadorDaEscola) => textosDaEscola.findIndex((t) => t.marcador === marcador);

  return (
    <Secao
      id="textos-da-escola"
      titulo="O que a escola escreve sobre si"
      temErro={temErro}
      descricao={
        <>
          O endereço, a duração da aula, os valores: o que o roteiro preenche no lugar dos marcadores.
          Enquanto um campo estiver em branco, <strong>as mensagens que o usam não saem</strong> — o bot
          prefere ficar quieto a mandar a frase com o buraco.
        </>
      }
    >
      {GRUPOS_DE_TEXTO_DA_ESCOLA.map((grupo) => {
        const doGrupo = ordem.filter((m) => (textoDaEscolaDoMarcador(m)?.grupo ?? "Outros") === grupo);
        if (doGrupo.length === 0) {
          return null;
        }
        return (
          <div key={grupo} className="mt-4">
            <h3 className="text-sm font-medium text-neutral-300">{grupo}</h3>
            <div className="mt-2 space-y-4">
              {doGrupo.map((marcador) => {
                const i = indiceDe(marcador);
                const entrada = textoDaEscolaDoMarcador(marcador);
                const usam = mensagensQueUsam(mensagens, marcador);
                return (
                  <div key={marcador}>
                    <label htmlFor={`texto-${i}-valor`} className="block text-sm font-medium">
                      {perguntaDoMarcador(marcador)}
                    </label>
                    <p className="mt-1 text-xs text-neutral-400">
                      {entrada?.ajuda ?? "O roteiro preenche este dado no lugar do marcador."}{" "}
                      {/* A consequência pelo **número que ela vê**: dizer a frase inteira nove vezes
                          vira ruído, e o que importa é quantas mensagens param por causa do campo. */}
                      {emBranco.has(marcador) && (
                        <strong className="text-amber-300">
                          Em branco: {usam.length} {usam.length === 1 ? "mensagem fica parada" : "mensagens ficam paradas"}.
                        </strong>
                      )}
                    </p>
                    <textarea
                      id={`texto-${i}-valor`}
                      rows={2}
                      value={textosDaEscola[i]?.valor ?? ""}
                      placeholder={entrada?.exemplo}
                      onChange={(evento) => editarTextoDaEscola(i, evento.target.value)}
                      aria-describedby={erroDoCampo(`textos_da_escola[${i}].valor`) ? `texto-${i}-valor-erro` : undefined}
                      className="mt-2 w-full rounded border border-neutral-700 bg-neutral-900 px-2 py-1 text-sm"
                    />
                    <ErroDeCampo id={`texto-${i}-valor-erro`} texto={erroDoCampo(`textos_da_escola[${i}].valor`)} />
                    <ErroDeCampo
                      id={`texto-${i}-marcador-erro`}
                      texto={erroDoCampo(`textos_da_escola[${i}].marcador`)}
                    />
                    <DetalheTecnico>
                      <p>
                        O roteiro usa este texto onde escreve <NomeInterno nome={`[${marcador}]`} />.
                      </p>
                      {usam.length > 0 && <p className="mt-1">Aparece em: {usam.join(", ")}.</p>}
                    </DetalheTecnico>
                  </div>
                );
              })}
            </div>
          </div>
        );
      })}

      <ErroDeCampo id="textos-da-escola-erro" texto={erroDaParte("textos_da_escola")} />
    </Secao>
  );
}

/** mensagensQueUsam é a outra ponta do marcador: em que mensagens ele aparece, pelo título da tela. */
function mensagensQueUsam(mensagens: RascunhoDeMensagem[], marcador: string): string[] {
  return mensagens
    .filter((m) => marcadoresNoTexto(m.texto).includes(marcador))
    .map((m) => rotuloDaMensagem(m.nome));
}

/**
 * SecaoDasPerguntas são as perguntas da qualificação, na ordem do fluxo. A ordem é a **dela**: a
 * escola move a pergunta para cima e para baixo, e é a posição na lista que o servidor grava como
 * `ordem` — ninguém digita número, e não há dois números dizendo a mesma coisa (o "Pergunta 3" e a
 * "Posição 3" de antes).
 *
 * A pergunta fica sempre aberta — são poucas, e mover uma pergunta fechada é mover o que não se vê.
 * O título do cartão é o **texto** dela, que é como a escola a reconhece; a chave (`q_nome`) desce ao
 * detalhe técnico.
 */
function SecaoDasPerguntas({
  perguntas,
  temErro,
  erroDoCampo,
  erroNoItem,
  erroDaParte,
  editarPergunta,
  editar,
  moverPergunta,
}: {
  perguntas: RascunhoDePergunta[];
  temErro: boolean;
  erroDoCampo: ErroDoCampo;
  erroNoItem: (parte: string, indice: number) => boolean;
  erroDaParte: (parte: string) => string | undefined;
  editarPergunta: (i: number, mudar: (q: RascunhoDePergunta) => RascunhoDePergunta) => void;
  editar: (mudar: (atual: RascunhoDePlaybook) => RascunhoDePlaybook) => void;
  moverPergunta: (i: number, passo: number) => void;
}) {
  return (
    <Secao
      id="perguntas"
      titulo="Perguntas do atendimento"
      temErro={temErro}
      descricao={
        <>
          O que o bot pergunta, na ordem em que pergunta. Cada uma <strong>declara o que espera</strong>:
          a de texto livre espera a resposta escrita, a de opções oferece uma lista — e a lista pode ser
          sua ou vir das turmas e modalidades. O que é do sistema não se copia: quem manda na vaga é a
          turma.
        </>
      }
    >
      {perguntas.length === 0 && <p className="mt-3 text-sm text-neutral-500">Nenhuma pergunta ainda.</p>}

      <ol className="mt-3 space-y-4">
        {perguntas.map((pergunta, i) => {
          const titulo = primeiraLinha(pergunta.texto) || "Pergunta sem texto";
          return (
            <li key={i}>
              <fieldset
                className={`rounded border p-3 ${
                  erroNoItem("perguntas", i) ? "border-red-800" : "border-neutral-800"
                }`}
              >
                <legend className="px-1 text-sm font-medium">
                  <span className="text-neutral-500">{i + 1}ª</span> — {titulo}
                </legend>

                <div className="mt-2 flex flex-wrap gap-2">
                  <button
                    type="button"
                    disabled={i === 0}
                    onClick={() => moverPergunta(i, -1)}
                    aria-label={`Mover a ${i + 1}ª pergunta para cima`}
                    className="rounded border border-neutral-700 px-2 py-1 text-xs hover:bg-neutral-900 disabled:opacity-40"
                  >
                    Para cima
                  </button>
                  <button
                    type="button"
                    disabled={i === perguntas.length - 1}
                    onClick={() => moverPergunta(i, 1)}
                    aria-label={`Mover a ${i + 1}ª pergunta para baixo`}
                    className="rounded border border-neutral-700 px-2 py-1 text-xs hover:bg-neutral-900 disabled:opacity-40"
                  >
                    Para baixo
                  </button>
                  <button
                    type="button"
                    onClick={() => editar((r) => ({ ...r, perguntas: r.perguntas.filter((_, k) => k !== i) }))}
                    aria-label={`Remover a ${i + 1}ª pergunta`}
                    className="rounded border border-neutral-700 px-2 py-1 text-xs hover:bg-neutral-900"
                  >
                    Remover
                  </button>
                </div>

                <div className="mt-4">
                  <label htmlFor={`pergunta-${i}-texto`} className="block text-sm font-medium">
                    O que o bot pergunta
                  </label>
                  <p className="mt-1 text-xs text-neutral-400">
                    Escreva como se estivesse falando. O que estiver entre colchetes — <NomeInterno nome="[NOME]" />,{" "}
                    <NomeInterno nome="[MODALIDADE]" /> — é preenchido na hora do envio.
                  </p>
                  <textarea
                    id={`pergunta-${i}-texto`}
                    rows={3}
                    aria-label={`${titulo} — o que o bot pergunta`}
                    value={pergunta.texto}
                    onChange={(evento) => editarPergunta(i, (q) => ({ ...q, texto: evento.target.value }))}
                    className="mt-2 w-full rounded border border-neutral-700 bg-neutral-900 px-2 py-1 text-sm"
                  />
                  <ErroDeCampo id={`pergunta-${i}-texto-erro`} texto={erroDoCampo(`perguntas[${i}].texto`)} />
                </div>

                <div className="mt-4 grid gap-4 sm:grid-cols-2">
                  <div>
                    <label htmlFor={`pergunta-${i}-tipo`} className="block text-sm font-medium">
                      Como a pessoa responde
                    </label>
                    <select
                      id={`pergunta-${i}-tipo`}
                      aria-label={`${titulo} — como a pessoa responde`}
                      value={pergunta.tipoResposta}
                      onChange={(evento) => {
                        const tipo = evento.target.value as TipoDeResposta;
                        // Ao virar aberta, a fonte e as alternativas somem: é o que o tipo "espera", e
                        // mandar a fonte que a aberta não tem faria o servidor recusar.
                        editarPergunta(i, (q) =>
                          tipo === "aberta"
                            ? { ...q, tipoResposta: tipo, fonte: "", alternativas: [] }
                            : { ...q, tipoResposta: tipo },
                        );
                      }}
                      className="mt-2 w-full rounded border border-neutral-700 bg-neutral-900 px-2 py-1 text-sm"
                    >
                      {TIPOS_DE_RESPOSTA.map((tipo) => (
                        <option key={tipo} value={tipo}>
                          {ROTULO_DO_TIPO_DE_RESPOSTA[tipo]}
                        </option>
                      ))}
                    </select>
                    <ErroDeCampo id={`pergunta-${i}-tipo-erro`} texto={erroDoCampo(`perguntas[${i}].tipo_resposta`)} />
                  </div>

                  {pergunta.tipoResposta === "fechada" && (
                    <div>
                      <label htmlFor={`pergunta-${i}-fonte`} className="block text-sm font-medium">
                        De onde vêm as opções
                      </label>
                      <select
                        id={`pergunta-${i}-fonte`}
                        aria-label={`${titulo} — de onde vêm as opções`}
                        value={pergunta.fonte}
                        onChange={(evento) => {
                          const fonte = evento.target.value as "" | FonteDeAlternativas;
                          // Fonte que não é a lista fixa não tem alternativa: o derivado não se copia, e
                          // mantê-las faria o servidor recusar.
                          editarPergunta(i, (q) => ({
                            ...q,
                            fonte,
                            alternativas: fonte === "lista_fixa" ? q.alternativas : [],
                          }));
                        }}
                        className="mt-2 w-full rounded border border-neutral-700 bg-neutral-900 px-2 py-1 text-sm"
                      >
                        <option value="">Selecione…</option>
                        {FONTES_DE_ALTERNATIVAS.map((fonte) => (
                          <option key={fonte} value={fonte}>
                            {ROTULO_DA_FONTE_DE_ALTERNATIVAS[fonte]}
                          </option>
                        ))}
                      </select>
                      <ErroDeCampo
                        id={`pergunta-${i}-fonte-erro`}
                        texto={erroDoCampo(`perguntas[${i}].fonte_alternativas`)}
                      />
                    </div>
                  )}
                </div>

                {pergunta.tipoResposta === "fechada" && pergunta.fonte !== "" && (
                  <p className="mt-3 rounded border border-neutral-800 bg-neutral-900/60 px-3 py-2 text-xs text-neutral-400">
                    {ONDE_NASCEM_AS_ALTERNATIVAS[pergunta.fonte]}
                  </p>
                )}

                {pergunta.tipoResposta === "fechada" && pergunta.fonte === "lista_fixa" && (
                  <AlternativasDaPergunta
                    pergunta={pergunta}
                    titulo={titulo}
                    i={i}
                    erroDoCampo={erroDoCampo}
                    editarPergunta={editarPergunta}
                  />
                )}

                {/* A `ordem` deixou de ser campo, mas o contrato ainda a carrega: se o servidor recusar
                    por causa dela, a recusa aparece na pergunta, em vez de sumir. */}
                <ErroDeCampo id={`pergunta-${i}-ordem-erro`} texto={erroDoCampo(`perguntas[${i}].ordem`)} />
                <ErroDeCampo id={`pergunta-${i}-nome-erro`} texto={erroDoCampo(`perguntas[${i}].nome`)} />

                <DetalheTecnico>
                  Nome interno: <NomeInterno nome={pergunta.nome} />. É por ele que a auditoria e o envio
                  citam esta pergunta, e ele <strong>não muda</strong> quando você edita o texto.
                </DetalheTecnico>
              </fieldset>
            </li>
          );
        })}
      </ol>

      <ErroDeCampo id="perguntas-erro" texto={erroDaParte("perguntas")} />

      <div className="mt-3">
        <button
          type="button"
          onClick={() => editar((r) => ({ ...r, perguntas: [...r.perguntas, perguntaVazia()] }))}
          className="rounded border border-neutral-700 px-2 py-1 text-xs hover:bg-neutral-900"
        >
          Adicionar pergunta
        </button>
      </div>
    </Secao>
  );
}

/**
 * AlternativasDaPergunta é a lista fixa. O rótulo é o que a pessoa lê e escolhe; o `escolha_id` é o
 * que volta na resposta e continua o fluxo — encanamento, e por isso não se digita: os que existem são
 * preservados (a resposta de ontem continua casando), e os novos nascem do rótulo.
 */
function AlternativasDaPergunta({
  pergunta,
  titulo,
  i,
  erroDoCampo,
  editarPergunta,
}: {
  pergunta: RascunhoDePergunta;
  titulo: string;
  i: number;
  erroDoCampo: ErroDoCampo;
  editarPergunta: (i: number, mudar: (q: RascunhoDePergunta) => RascunhoDePergunta) => void;
}) {
  return (
    <div className="mt-4 rounded border border-neutral-800 p-3">
      {pergunta.alternativas.length === 0 && (
        <p className="text-sm text-neutral-500">
          Nenhuma opção — sem elas, a pergunta não tem como ser respondida.
        </p>
      )}
      <ul className="space-y-3">
        {pergunta.alternativas.map((alternativa, k) => (
          <li key={k} className="flex flex-wrap items-end gap-2">
            <div className="flex-1">
              <label htmlFor={`pergunta-${i}-alt-${k}-rotulo`} className="block text-xs text-neutral-400">
                Resposta que a pessoa escolhe
              </label>
              <input
                id={`pergunta-${i}-alt-${k}-rotulo`}
                value={alternativa.rotulo}
                placeholder="Ex.: Sim, já fez"
                onChange={(evento) =>
                  editarPergunta(i, (q) => ({
                    ...q,
                    alternativas: q.alternativas.map((a, j) => (j === k ? { ...a, rotulo: evento.target.value } : a)),
                  }))
                }
                aria-label={`${titulo}, resposta ${k + 1}`}
                className="mt-1 w-full rounded border border-neutral-700 bg-neutral-900 px-2 py-1 text-sm"
              />
            </div>
            <button
              type="button"
              onClick={() => editarPergunta(i, (q) => ({ ...q, alternativas: q.alternativas.filter((_, j) => j !== k) }))}
              aria-label={`Remover a resposta ${k + 1} de ${titulo}`}
              className="rounded border border-neutral-700 px-2 py-1 text-xs hover:bg-neutral-900"
            >
              Remover
            </button>
            <ErroDeCampo
              id={`pergunta-${i}-alt-${k}-erro`}
              texto={
                erroDoCampo(`perguntas[${i}].alternativas[${k}].rotulo`) ??
                erroDoCampo(`perguntas[${i}].alternativas[${k}].escolha_id`) ??
                erroDoCampo(`perguntas[${i}].alternativas[${k}].ordem`)
              }
            />
            <DetalheTecnico>
              <p>
                O que volta na resposta: <NomeInterno nome={alternativa.escolhaId} />. Se ficar vazio, o
                sistema o cria a partir do texto acima.
              </p>
            </DetalheTecnico>
          </li>
        ))}
      </ul>
      <ErroDeCampo id={`pergunta-${i}-alternativas-erro`} texto={erroDoCampo(`perguntas[${i}].alternativas`)} />
      <div className="mt-3">
        <button
          type="button"
          onClick={() => editarPergunta(i, (q) => ({ ...q, alternativas: [...q.alternativas, alternativaVazia()] }))}
          className="rounded border border-neutral-700 px-2 py-1 text-xs hover:bg-neutral-900"
        >
          Adicionar opção
        </button>
      </div>
    </div>
  );
}

/**
 * SecaoDasMensagens é o coração da tela: quarenta e tantos textos. Ela **agrupa** as mensagens pelo
 * momento do atendimento — a escola pensa em "o lembrete da véspera", não em `lembrete_d_menos_1` —,
 * **fecha** o que está pronto, **abre** o que falta, e oferece uma busca e um filtro.
 *
 * Um cartão fechado já diz o essencial: o título, quando ele sai, o começo do texto e se ele sai.
 * Quem quer editar abre. E o que o servidor recusou abre sozinho.
 */
function SecaoDasMensagens({
  mensagens,
  emBranco,
  temErro,
  busca,
  aoBuscar,
  soOQueFalta,
  aoFiltrar,
  abertos,
  aoAlternar,
  erroDoCampo,
  erroNoItem,
  editarMensagem,
}: {
  mensagens: RascunhoDeMensagem[];
  emBranco: Set<string>;
  temErro: boolean;
  busca: string;
  aoBuscar: (valor: string) => void;
  soOQueFalta: boolean;
  aoFiltrar: (valor: boolean) => void;
  abertos: Record<string, boolean>;
  aoAlternar: (chave: string, padrao: boolean) => void;
  erroDoCampo: ErroDoCampo;
  erroNoItem: (parte: string, indice: number) => boolean;
  editarMensagem: (i: number, mudanca: Partial<RascunhoDeMensagem>) => void;
}) {
  const filtro = semAcento(busca.trim());
  const combina = (mensagem: RascunhoDeMensagem) =>
    filtro === "" ||
    [
      mensagem.nome,
      rotuloDaMensagem(mensagem.nome),
      quandoSai(mensagem.nome),
      semAcento(mensagem.texto),
    ].some((campo) => semAcento(campo).includes(filtro));

  const pendencias = (mensagem: RascunhoDeMensagem) => pendenciasDaMensagem(mensagem, emBranco);
  const visiveis = mensagens
    .map((mensagem, i) => ({ mensagem, i }))
    .filter(({ mensagem }) => combina(mensagem) && (!soOQueFalta || pendencias(mensagem).length > 0));

  const naoSaem = mensagens.filter((m) => pendencias(m).length > 0).length;
  const semAprovacao = mensagens.filter((m) =>
    pendencias(m).some((p) => p.tipo === "modelo_nao_aprovado"),
  ).length;
  const esperandoTexto = mensagens.filter((m) =>
    pendencias(m).some((p) => p.tipo === "falta_texto_da_escola"),
  ).length;

  const grupos = [...GRUPOS_DE_MENSAGENS, GRUPO_DAS_DESCONHECIDAS];

  return (
    <Secao
      id="mensagens"
      titulo="Mensagens do roteiro"
      temErro={temErro}
      descricao={
        <>
          Cada mensagem diz <strong>quando ela sai</strong> e o que ela escreve. Quem decide se ela sai é
          o servidor — categoria do envio, aprovação do WhatsApp e os textos da escola que ela usa —, e o
          que não sai aparece aqui antes de virar problema.
        </>
      }
    >
      <Mensagem
        ancora="area"
        severidade={naoSaem > 0 ? "atencao" : "informacao"}
        texto={
          naoSaem === 0
            ? `As ${mensagens.length} mensagens podem sair.`
            : // Os dois motivos **não** somam o total: uma mensagem pode esperar as duas coisas, e
              // dizer "16 e 8" sem isso faria a conta não fechar.
              `${naoSaem} de ${mensagens.length} mensagens ainda não saem — ${esperandoTexto} dependem de um texto da escola em branco, e ${semAprovacao} do WhatsApp aprovar o modelo (algumas, dos dois).`
        }
      />

      <div className="mt-3 flex flex-wrap items-end gap-4">
        <div>
          <label htmlFor="busca-mensagem" className="block text-sm font-medium">
            Buscar mensagem
          </label>
          <input
            id="busca-mensagem"
            type="search"
            value={busca}
            placeholder="Ex.: lembrete, endereço, preço"
            onChange={(evento) => aoBuscar(evento.target.value)}
            className="mt-1 w-64 rounded border border-neutral-700 bg-neutral-900 px-2 py-1 text-sm"
          />
        </div>
        <label className="flex items-center gap-2 text-sm">
          <input
            type="checkbox"
            checked={soOQueFalta}
            onChange={(evento) => aoFiltrar(evento.target.checked)}
          />
          Mostrar só as que precisam de atenção
        </label>
      </div>

      {visiveis.length === 0 && (
        <p className="mt-3 text-sm text-neutral-500">
          {soOQueFalta
            ? `Nada${busca ? ` para “${busca}”` : ""} precisa de atenção aqui.`
            : `Nenhuma mensagem encontrada para “${busca}”.`}
        </p>
      )}

      {grupos.map((grupo) => {
        const doGrupo = visiveis.filter(({ mensagem }) => grupoDaMensagem(mensagem.nome) === grupo);
        if (doGrupo.length === 0) {
          return null;
        }
        const comPendencia = doGrupo.filter(({ mensagem }) => pendencias(mensagem).length > 0).length;
        const comErro = doGrupo.some(({ i }) => erroNoItem("mensagens", i));
        const chave = `grupo:${grupo}`;
        // O grupo nasce **fechado**, como o cartão: a página abre curta, e o que a escola quer ver de
        // cara está no resumo da seção e no selo de cada grupo (`N para resolver`). Ele abre quando
        // ela pede — no clique, ou ligando o filtro — e **sempre** quando o servidor recusou um campo
        // lá dentro, mesmo que ela o tenha fechado à mão.
        const aberto = comErro || (abertos[chave] ?? soOQueFalta);
        return (
          <div key={grupo} className="mt-4 rounded border border-neutral-800">
            <h3>
              <button
                type="button"
                aria-expanded={aberto}
                onClick={() => aoAlternar(chave, soOQueFalta)}
                className="flex w-full flex-wrap items-baseline gap-2 rounded px-3 py-2 text-left text-sm font-medium hover:bg-neutral-900"
              >
                <span>{grupo}</span>
                <span className="text-xs font-normal text-neutral-500">
                  {doGrupo.length} {doGrupo.length === 1 ? "mensagem" : "mensagens"}
                </span>
                {comPendencia > 0 && (
                  <span className="rounded border border-amber-800/70 bg-amber-950/50 px-1.5 text-xs font-normal text-amber-200">
                    {comPendencia} para resolver
                  </span>
                )}
                {comErro && (
                  <span className="rounded border border-red-800 bg-red-950/60 px-1.5 text-xs font-normal text-red-200">
                    corrija aqui
                  </span>
                )}
                <span className="ml-auto text-xs font-normal text-neutral-500">
                  {aberto ? "Fechar" : "Abrir"}
                </span>
              </button>
            </h3>
            {aberto && (
              <ul className="space-y-2 px-3 pb-3">
                {doGrupo.map(({ mensagem, i }) => (
                  <CartaoDeMensagem
                    key={i}
                    mensagem={mensagem}
                    i={i}
                    pendentes={pendencias(mensagem)}
                    comErro={erroNoItem("mensagens", i)}
                    // O cartão nasce **fechado**, e só o erro do servidor o abre: com 21 mensagens
                    // pendentes no roteiro semeado, abrir o que falta transformaria a lista de novo na
                    // tripa de quarenta formulários. O que falta vai no **selo** da linha fechada.
                    aberto={erroNoItem("mensagens", i) || (abertos[`mensagem:${i}`] ?? false)}
                    aoAlternar={() => aoAlternar(`mensagem:${i}`, false)}
                    erroDoCampo={erroDoCampo}
                    editarMensagem={editarMensagem}
                  />
                ))}
              </ul>
            )}
          </div>
        );
      })}
    </Secao>
  );
}

/**
 * CartaoDeMensagem é uma mensagem. Fechado, ele responde as três perguntas que a escola faz antes de
 * abrir: **qual** é (o título, e o começo do texto), **quando** ela sai (o gatilho) e **se** ela sai
 * (o selo). Aberto, ele edita o texto e a categoria do envio — e guarda a chave no detalhe técnico,
 * porque ela é o nome do template no provedor (ADR-025) e não pode simplesmente sumir.
 */
function CartaoDeMensagem({
  mensagem,
  i,
  pendentes,
  comErro,
  aberto,
  aoAlternar,
  erroDoCampo,
  editarMensagem,
}: {
  mensagem: RascunhoDeMensagem;
  i: number;
  pendentes: PendenciaDaMensagem[];
  /** O servidor recusou um campo **deste** cartão: ele abre, e a linha diz onde. */
  comErro: boolean;
  aberto: boolean;
  aoAlternar: () => void;
  erroDoCampo: ErroDoCampo;
  editarMensagem: (i: number, mudanca: Partial<RascunhoDeMensagem>) => void;
}) {
  const situacao = situacaoDoTemplate(mensagem.categoria, mensagem.templateAprovado);
  const titulo = rotuloDaMensagem(mensagem.nome);
  const quando = quandoSai(mensagem.nome);
  const previa = previaDoTexto(mensagem.texto, 90);
  const id = `mensagem-${i}`;

  return (
    <li
      className={`rounded border p-3 ${pendentes.length > 0 ? "border-amber-900/70" : "border-neutral-800"}`}
      aria-labelledby={`${id}-titulo`}
    >
      <h4 id={`${id}-titulo`}>
        <button
          type="button"
          aria-expanded={aberto}
          onClick={aoAlternar}
          className="flex w-full flex-wrap items-baseline gap-x-2 gap-y-1 text-left"
        >
          <span className="text-sm font-medium">{titulo}</span>
          {comErro && <span className="text-xs text-red-300">corrija aqui</span>}
          {pendentes.length > 0 ? (
            <>
              <span className="rounded border border-amber-800/70 bg-amber-950/50 px-1.5 text-xs text-amber-200">
                ainda não sai
              </span>
              {pendentes.map((pendencia, k) => (
                <span key={k} className="text-xs text-amber-300">
                  {porQueNaoSaiCurto(pendencia)}
                </span>
              ))}
            </>
          ) : (
            <span className="text-xs text-neutral-500">pode sair</span>
          )}
          {quando && <span className="w-full text-xs text-neutral-400">Quando sai: {quando}</span>}
          {previa && <span className="w-full text-xs text-neutral-500">{previa}</span>}
          <span className="text-xs text-neutral-500">{aberto ? "Fechar" : "Abrir"}</span>
        </button>
      </h4>

      {aberto && (
        <div className="mt-3">
          <label htmlFor={`${id}-texto`} className="block text-sm font-medium">
            Texto da mensagem
          </label>
          <textarea
            id={`${id}-texto`}
            rows={4}
            aria-label={`${titulo} — texto da mensagem`}
            value={mensagem.texto}
            onChange={(evento) => editarMensagem(i, { texto: evento.target.value })}
            className="mt-2 w-full rounded border border-neutral-700 bg-neutral-900 px-2 py-1 text-sm"
          />
          <ErroDeCampo id={`${id}-texto-erro`} texto={erroDoCampo(`mensagens[${i}].texto`)} />

          <div className="mt-4">
            <label htmlFor={`${id}-categoria`} className="block text-sm font-medium">
              Quando esta mensagem pode sair
            </label>
            <select
              id={`${id}-categoria`}
              aria-label={`${titulo} — quando esta mensagem pode sair`}
              value={mensagem.categoria}
              onChange={(evento) => editarMensagem(i, { categoria: evento.target.value as CategoriaDeEnvio })}
              className="mt-2 w-full rounded border border-neutral-700 bg-neutral-900 px-2 py-1 text-sm sm:w-1/2"
            >
              {CATEGORIAS_DE_ENVIO.map((categoria) => (
                <option key={categoria} value={categoria}>
                  {ROTULO_DA_CATEGORIA_DE_ENVIO[categoria]}
                </option>
              ))}
            </select>
            <p className="mt-1 text-xs text-neutral-400">{O_QUE_A_CATEGORIA_SIGNIFICA[mensagem.categoria]}</p>
            <ErroDeCampo id={`${id}-categoria-erro`} texto={erroDoCampo(`mensagens[${i}].categoria`)} />
          </div>

          {/* Uma coisa só sobre o envio: o que falta, quando falta — e o que acontece, quando não
              falta. Dizer as duas seria repetir a mesma frase. */}
          {pendentes.length > 0 ? (
            <ul className="mt-3 space-y-1 text-sm text-amber-300">
              {pendentes.map((pendencia, k) => (
                <li key={k}>{porQueNaoSai(pendencia)}</li>
              ))}
            </ul>
          ) : (
            <p className="mt-3 text-sm text-neutral-400">
              {oQueAconteceNoEnvio(mensagem.categoria, mensagem.templateAprovado)}
            </p>
          )}

          <ErroDeCampo id={`${id}-nome-erro`} texto={erroDoCampo(`mensagens[${i}].nome`)} />

          <DetalheTecnico>
            <p>
              Nome interno: <NomeInterno nome={mensagem.nome} />.{" "}
              {situacao.exige
                ? "É este nome que vai para a aprovação do WhatsApp — mudá-lo é submeter um modelo novo, e por isso ele não muda quando você edita o texto."
                : "É por ele que a auditoria e o envio citam esta mensagem, e ele não muda quando você edita o texto."}
            </p>
          </DetalheTecnico>
        </div>
      )}
    </li>
  );
}

/** previaDoTexto é a prévia no cartão fechado: o começo do texto, em uma linha, sem quebras. */
function previaDoTexto(texto: string, limite: number): string {
  const linha = texto.replace(/\s+/g, " ").trim();
  return linha.length > limite ? `${linha.slice(0, limite)}…` : linha;
}

/** primeiraLinha é a primeira linha do texto: o título do cartão de pergunta. */
function primeiraLinha(texto: string): string {
  return previaDoTexto(texto.split("\n")[0] ?? "", 60);
}

/** SecaoDaListaDeTextos é o esqueleto das listas simples de string: palavras-chave e números de teste. */
function SecaoDaListaDeTextos({
  id,
  titulo,
  descricao,
  rotuloDoItem,
  ajudaDoItem,
  valores,
  campoDoErro,
  temErro,
  erroDaParte,
  erroDoCampo,
  aoMudar,
}: {
  id: string;
  titulo: string;
  descricao: ReactNode;
  /** O rótulo acessível de cada linha, com a posição — é o que o e2e e o leitor de tela usam. */
  rotuloDoItem: (posicao: number) => string;
  ajudaDoItem: string;
  valores: string[];
  /** O campo do contrato de cada item (`palavras_chave[i].palavra`), para colar o erro do servidor. */
  campoDoErro: (i: number) => string;
  temErro: boolean;
  erroDaParte: (parte: string) => string | undefined;
  erroDoCampo: ErroDoCampo;
  aoMudar: (valores: string[]) => void;
}) {
  const parte = campoDoErro(0).split("[")[0] ?? "";
  return (
    <Secao id={id} titulo={titulo} descricao={descricao} temErro={temErro}>
      {valores.length === 0 && <p className="mt-3 text-sm text-neutral-500">Nenhum.</p>}
      <ul className="mt-3 space-y-2">
        {valores.map((valor, i) => (
          <li key={i} className="flex flex-wrap items-end gap-2">
            {/* Sem rótulo visível por linha: o que o campo é já está dito na seção, e repetir "Telefone"
                em cada uma das linhas é ruído. O nome acessível vem do `aria-label`. */}
            <div>
              <input
                id={`${id}-${i}`}
                placeholder={ajudaDoItem}
                value={valor}
                onChange={(evento) => aoMudar(valores.map((v, k) => (k === i ? evento.target.value : v)))}
                aria-label={rotuloDoItem(i + 1)}
                aria-describedby={erroDoCampo(campoDoErro(i)) ? `${id}-${i}-erro` : undefined}
                className="mt-1 w-64 rounded border border-neutral-700 bg-neutral-900 px-2 py-1 text-sm"
              />
            </div>
            <button
              type="button"
              onClick={() => aoMudar(valores.filter((_, k) => k !== i))}
              aria-label={`Remover ${rotuloDoItem(i + 1)}`}
              className="rounded border border-neutral-700 px-2 py-1 text-xs hover:bg-neutral-900"
            >
              Remover
            </button>
            <ErroDeCampo id={`${id}-${i}-erro`} texto={erroDoCampo(campoDoErro(i))} />
          </li>
        ))}
      </ul>
      <ErroDeCampo id={`${id}-erro`} texto={erroDaParte(parte)} />
      <div className="mt-3">
        <button
          type="button"
          onClick={() => aoMudar([...valores, ""])}
          className="rounded border border-neutral-700 px-2 py-1 text-xs hover:bg-neutral-900"
        >
          Adicionar
        </button>
      </div>
    </Secao>
  );
}

function SecaoDasPalavrasChave({
  rascunho,
  temErro,
  erroDoCampo,
  erroDaParte,
  editar,
}: {
  rascunho: RascunhoDePlaybook;
  temErro: boolean;
  erroDoCampo: ErroDoCampo;
  erroDaParte: (parte: string) => string | undefined;
  editar: (mudar: (atual: RascunhoDePlaybook) => RascunhoDePlaybook) => void;
}) {
  return (
    <SecaoDaListaDeTextos
      id="como-comeca"
      titulo="Como a conversa começa"
      descricao={
        <>
          As palavras que a pessoa escreve no primeiro contato — o nome da modalidade, a palavra do
          anúncio — e que o bot reconhece como o assunto da conversa. O bot compara a palavra só com a{" "}
          primeira mensagem da conversa, e só a reconhece quando a mensagem é a palavra: quem escreve
          "quanto custa a aula?" não chega pela palavra AULA. Escreva uma por campo, como a pessoa a
          digitaria. Duas palavras que querem dizer a mesma coisa (maiúscula e acento não contam) são
          recusadas: o bot não saberia por qual começar.
        </>
      }
      rotuloDoItem={(posicao) => `Palavra-chave ${posicao}`}
      ajudaDoItem="Palavra que a pessoa escreve"
      valores={rascunho.palavrasChave}
      campoDoErro={(i) => `palavras_chave[${i}].palavra`}
      temErro={temErro}
      erroDaParte={erroDaParte}
      erroDoCampo={erroDoCampo}
      aoMudar={(palavrasChave) => editar((r) => ({ ...r, palavrasChave }))}
    />
  );
}

function SecaoDosNumerosDeTeste({
  rascunho,
  temErro,
  erroDoCampo,
  erroDaParte,
  editar,
}: {
  rascunho: RascunhoDePlaybook;
  temErro: boolean;
  erroDoCampo: ErroDoCampo;
  erroDaParte: (parte: string) => string | undefined;
  editar: (mudar: (atual: RascunhoDePlaybook) => RascunhoDePlaybook) => void;
}) {
  return (
    <SecaoDaListaDeTextos
      id="numeros-de-teste"
      titulo="Números de teste"
      descricao={
        <>
          Os números que conversam com o bot sem <strong>guardar nada</strong>: o que chega por eles não
          fica gravado, nem a conversa nem o contato. Use o seu para ver o roteiro funcionando, com o
          código do país — como +5511999998888.
        </>
      }
      rotuloDoItem={(posicao) => `Número de teste ${posicao}`}
      ajudaDoItem="Telefone"
      valores={rascunho.numerosTeste}
      campoDoErro={(i) => `numeros_teste[${i}].telefone`}
      temErro={temErro}
      erroDaParte={erroDaParte}
      erroDoCampo={erroDoCampo}
      aoMudar={(numerosTeste) => editar((r) => ({ ...r, numerosTeste }))}
    />
  );
}

/**
 * SecaoDosAjustes é a configuração que o roteiro usa por baixo: a faixa em que a escola avalia a
 * adaptação, o prazo para voltar a falar com a família, e o pin do mapa. É o que menos se mexe no dia
 * a dia, e por isso vai por último — e o que tem número técnico (as coordenadas) vem com a ajuda que
 * diz onde achá-lo.
 */
function SecaoDosAjustes({
  rascunho,
  temErro,
  erroDoCampo,
  editar,
}: {
  rascunho: RascunhoDePlaybook;
  temErro: boolean;
  erroDoCampo: ErroDoCampo;
  editar: (mudar: (atual: RascunhoDePlaybook) => RascunhoDePlaybook) => void;
}) {
  return (
    <Secao
      id="ajustes"
      titulo="Ajustes do atendimento"
      temErro={temErro}
      descricao="O que o roteiro usa por baixo: em que idade a escola avalia a adaptação, quando volta a falar com a família e onde a escola fica no mapa."
    >
      <div className="mt-3 grid gap-4 sm:grid-cols-2">
        <CampoDeTexto
          id="idade-min"
          tipo="number"
          minimo={0}
          rotulo="Avaliar a adaptação a partir de (anos)"
          ajuda="Abaixo dessa idade, a criança entra quando fizer aniversário."
          valor={rascunho.avaliacaoIdadeMin}
          erro={erroDoCampo("avaliacao_idade_min")}
          aoMudar={(valor) => editar((r) => ({ ...r, avaliacaoIdadeMin: valor }))}
        />
        <CampoDeTexto
          id="idade-max"
          tipo="number"
          minimo={0}
          rotulo="Avaliar a adaptação até (anos)"
          ajuda="Acima dessa idade, a matrícula segue sem avaliação."
          valor={rascunho.avaliacaoIdadeMax}
          erro={erroDoCampo("avaliacao_idade_max")}
          aoMudar={(valor) => editar((r) => ({ ...r, avaliacaoIdadeMax: valor }))}
        />
        <CampoDeTexto
          id="retorno-meses"
          tipo="number"
          minimo={1}
          rotulo="Voltar a falar com a família depois de (meses)"
          ajuda="Quando a criança não foi aprovada na avaliação de adaptação."
          valor={rascunho.retornoMeses}
          erro={erroDoCampo("retorno_meses")}
          aoMudar={(valor) => editar((r) => ({ ...r, retornoMeses: valor }))}
        />
      </div>

      <h3 className="mt-5 text-sm font-medium text-neutral-300">Localização no mapa</h3>
      <p className="mt-1 text-xs text-neutral-400">
        O botão “Ver no mapa” precisa das coordenadas. Elas são opcionais; se preencher, preencha as
        duas. Para achá-las, abra a escola no Google Maps, clique com o botão direito no ponto exato e
        copie os dois números.
      </p>
      <div className="mt-3 grid gap-4 sm:grid-cols-2">
        <CampoDeTexto
          id="link-mapa"
          rotulo="Link do mapa (opcional)"
          ajuda="O endereço do botão “Ver no mapa”; deixe vazio se a escola não tem um."
          valor={rascunho.linkMapa}
          erro={erroDoCampo("link_mapa")}
          aoMudar={(valor) => editar((r) => ({ ...r, linkMapa: valor }))}
        />
        <CampoDeTexto
          id="latitude"
          tipo="number"
          rotulo="Latitude (opcional)"
          ajuda="O primeiro dos dois números do Google Maps."
          valor={rascunho.latitude}
          erro={erroDoCampo("latitude")}
          aoMudar={(valor) => editar((r) => ({ ...r, latitude: valor }))}
        />
        <CampoDeTexto
          id="longitude"
          tipo="number"
          rotulo="Longitude (opcional)"
          ajuda="O segundo número. As duas andam juntas: preencha as duas ou nenhuma."
          valor={rascunho.longitude}
          erro={erroDoCampo("longitude")}
          aoMudar={(valor) => editar((r) => ({ ...r, longitude: valor }))}
        />
      </div>
    </Secao>
  );
}

/**
 * NaoConfigurado é o `404` virado estado: não existe playbook, e não é falha. A escola nunca o
 * configurou, e o botão começa um roteiro novo — a configuração inicial e os marcadores da escola, com
 * o valor vazio, que é o que mantém as mensagens paradas até ela escrever.
 */
function NaoConfigurado({ aoComecar }: { aoComecar: () => void }) {
  return (
    <>
      <Mensagem
        ancora="area"
        severidade="informacao"
        texto="O playbook ainda não foi configurado. Comece pelo que a escola escreve sobre si: o endereço, a duração da aula, as formas de pagamento."
      />
      <div className="mt-3">
        <button
          onClick={aoComecar}
          className="rounded bg-emerald-700 px-3 py-1 text-sm font-medium hover:bg-emerald-600"
        >
          Configurar o playbook
        </button>
      </div>
    </>
  );
}

/** Esqueleto da tela: a forma dela antes de o playbook chegar, sem spinner de página inteira. */
function Esqueleto() {
  return (
    <>
      <p role="status" className="sr-only">
        Carregando o playbook…
      </p>
      <div aria-hidden className="mt-4 max-w-3xl space-y-3">
        {[0, 1, 2, 3, 4].map((linha) => (
          <div key={linha} className="h-24 animate-pulse rounded bg-neutral-900" />
        ))}
      </div>
    </>
  );
}
