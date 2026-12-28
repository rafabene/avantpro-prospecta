import { useEffect, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  ErroDaApi,
  SEM_RESPOSTA,
  lerPoliticaDeAtendimento,
  salvarPoliticaDeAtendimento,
  type Falha,
  type PoliticaDeAtendimento as Politica,
} from "../api/client";
import {
  DIAS_DA_SEMANA,
  ROTULO_DO_DIA_DA_SEMANA,
  horaDoFimParaMinutos,
  horaParaMinutos,
  minutosParaHora,
  posicoesDasFaixas,
  type LinhaDeFaixa,
} from "./dicionario";
import { Mensagem } from "./Mensagem";
import { RecusaDePapel } from "./SoPapel";
import { SECOES } from "./navegacao";

/**
 * A tela da **política da escola** (#228): o horário de atendimento e o SLA.
 *
 * É o que a escola decide sobre o próprio atendimento, e deixou de ser código: o horário estava
 * fixo na migração e o SLA era uma constante. A tela **não recalcula** "está aberto?" nem o SLA —
 * quem os deriva é o servidor, com o fuso, o almoço e o fim de semana que o navegador não tem. Ela
 * edita o conjunto e o envia inteiro (o `PUT`), e mostra o texto que o servidor devolve quando o
 * expediente é inválido.
 */

/** O que a tela edita: o SLA como texto do input, e as faixas por dia, como o input `time` mostra. */
type Rascunho = { sla: string; dias: Record<number, LinhaDeFaixa[]> };

/** rascunhoDoServidor traduz a política lida para a forma que o formulário edita. */
function rascunhoDoServidor(p: Politica): Rascunho {
  const dias: Record<number, LinhaDeFaixa[]> = {};
  for (const faixa of p.faixas) {
    (dias[faixa.dia_da_semana] ??= []).push({
      inicio: minutosParaHora(faixa.inicio),
      fim: minutosParaHora(faixa.fim),
    });
  }
  return { sla: String(p.sla_minutos), dias };
}

/**
 * politicaDoRascunho monta o corpo do `PUT` — a política inteira. A ordem das faixas é a de
 * `DIAS_DA_SEMANA` (a mesma da tela), e é ela que casa o `faixas[i]` do erro do servidor com a
 * linha que o admin vê.
 */
function politicaDoRascunho(r: Rascunho): Politica {
  const faixas: Politica["faixas"] = [];
  for (const dia of DIAS_DA_SEMANA) {
    for (const linha of r.dias[dia] ?? []) {
      faixas.push({
        dia_da_semana: dia,
        inicio: horaParaMinutos(linha.inicio),
        fim: horaDoFimParaMinutos(linha.fim),
      });
    }
  }
  return { faixas, sla_minutos: Number(r.sla) };
}

export default function PoliticaDaEscola() {
  return (
    <>
      <h1 className="text-2xl font-semibold">Política de atendimento</h1>
      <p className="mt-1 text-sm text-neutral-400">
        O que a escola decide sobre o próprio atendimento: o horário de cada dia e o SLA. Um dia
        sem faixa é <strong>fechado</strong>; o fim de cada faixa é exclusivo.
      </p>
      <Editor />
    </>
  );
}

function Editor() {
  const cache = useQueryClient();
  const politica = useQuery({ queryKey: ["politica"], queryFn: lerPoliticaDeAtendimento });
  const [rascunho, setRascunho] = useState<Rascunho | null>(null);
  const [falha, setFalha] = useState<Falha | null>(null);
  const [aviso, setAviso] = useState("");

  // O rascunho nasce da leitura e se refaz quando ela muda (depois de salvar, a política relida
  // vem do servidor). O admin edita o rascunho, e é ele que o botão envia.
  useEffect(() => {
    if (politica.data) {
      setRascunho(rascunhoDoServidor(politica.data));
    }
  }, [politica.data]);

  const salvar = useMutation({
    mutationFn: salvarPoliticaDeAtendimento,
    onSuccess: (resultado) => {
      setAviso("");
      if (!resultado.ok) {
        setFalha(resultado);
        return;
      }
      setFalha(null);
      setAviso("Política de atendimento salva.");
      // O servidor passa a ler o novo valor na próxima requisição; o cache, aqui, é que precisa
      // saber. As pendências e a inbox mudam com o SLA e o horário.
      void cache.invalidateQueries({ queryKey: ["politica"] });
      void cache.invalidateQueries({ queryKey: ["pendencias"] });
      void cache.invalidateQueries({ queryKey: ["conversas"] });
    },
  });

  if (politica.isError) {
    // O `403` do papel que mudou no servidor não é falha: é a recusa, e ela diz o que a conta
    // alcança. O resto é erro de verdade, e a tela oferece tentar de novo.
    const codigo = politica.error instanceof ErroDaApi ? politica.error.codigo : "";
    if (codigo === "FORBIDDEN") {
      return <RecusaDePapel secao={SECOES.politica} />;
    }
    return (
      <>
        <Mensagem
          ancora="area"
          severidade="erro"
          texto={politica.error instanceof Error ? politica.error.message : SEM_RESPOSTA}
        />
        <div className="mt-3">
          <button
            onClick={() => void politica.refetch()}
            disabled={politica.isFetching}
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

  const posicoes = posicoesDasFaixas(rascunho.dias);
  const fechadaATodos = DIAS_DA_SEMANA.every((dia) => (rascunho.dias[dia] ?? []).length === 0);

  /** erroDoCampo acha a mensagem que o servidor mandou para um campo do contrato. */
  function erroDoCampo(campo: string): string | undefined {
    return falha?.campos.find((c) => c.field === campo)?.message;
  }

  /** erroDaLinha liga o `faixas[i]` do servidor à linha (dia, posição) da tela. */
  function erroDaLinha(dia: number, posicao: number, lado: "inicio" | "fim"): string | undefined {
    const i = posicoes.findIndex((p) => p.dia === dia && p.posicao === posicao);
    return i < 0 ? undefined : erroDoCampo(`faixas[${i}].${lado}`);
  }

  function editarDia(dia: number, mudar: (linhas: LinhaDeFaixa[]) => LinhaDeFaixa[]) {
    setAviso("");
    setRascunho((atual) => (atual ? { ...atual, dias: { ...atual.dias, [dia]: mudar(atual.dias[dia] ?? []) } } : atual));
  }

  function trocarLinha(dia: number, posicao: number, lado: "inicio" | "fim", valor: string) {
    editarDia(dia, (linhas) => linhas.map((linha, i) => (i === posicao ? { ...linha, [lado]: valor } : linha)));
  }

  function enviar() {
    if (!rascunho) {
      return;
    }
    setAviso("");
    salvar.mutate(politicaDoRascunho(rascunho));
  }

  return (
    <form
      className="mt-4 max-w-2xl"
      onSubmit={(evento) => {
        evento.preventDefault();
        enviar();
      }}
    >
      {/* O erro do formulário fica no topo, e lê como *do formulário*: o `detail` do Problem. */}
      {falha && <Mensagem ancora="formulario" severidade="erro" texto={falha.mensagem} />}
      {aviso && <Mensagem ancora="area" severidade="informacao" texto={aviso} />}

      <div className="mt-5">
        <label htmlFor="sla" className="block text-sm font-medium">
          SLA de atendimento (minutos)
        </label>
        {/* O texto de apoio diz as duas metades que o número sozinho esconde: quando o prazo corre
            (só no expediente, que é o que liga este campo aos dias abaixo) e o que acontece quando
            ele estoura. Sem isso, quem lê "20" configura um prazo de relógio de parede. */}
        <p id="ajuda-sla" className="mt-1 text-xs text-neutral-400">
          O prazo para alguém assumir a conversa na fila — ele só corre dentro do horário de
          atendimento definido aqui. Passado o prazo, a conversa entra em Pendências e ganha
          destaque na inbox.
        </p>
        <input
          id="sla"
          type="number"
          min={1}
          required
          value={rascunho.sla}
          onChange={(evento) => {
            setAviso("");
            setRascunho((atual) => (atual ? { ...atual, sla: evento.target.value } : atual));
          }}
          aria-describedby={erroDoCampo("sla_minutos") ? "ajuda-sla erro-sla" : "ajuda-sla"}
          className="mt-2 w-32 rounded border border-neutral-700 bg-neutral-900 px-2 py-1 text-sm"
        />
        {erroDoCampo("sla_minutos") && (
          <p id="erro-sla" className="mt-1 text-sm text-red-400">
            {erroDoCampo("sla_minutos")}
          </p>
        )}
      </div>

      {fechadaATodos && (
        <Mensagem
          ancora="area"
          severidade="informacao"
          texto="Nenhum dia tem atendimento — a escola está fechada todos os dias. Acrescente uma faixa para abrir."
        />
      )}

      <div className="mt-5 space-y-3">
        {DIAS_DA_SEMANA.map((dia) => (
          <fieldset key={dia} className="rounded border border-neutral-800 p-3">
            <legend className="px-1 text-sm font-medium">{ROTULO_DO_DIA_DA_SEMANA[dia]}</legend>
            {(rascunho.dias[dia] ?? []).length === 0 ? (
              <p className="text-sm text-neutral-500">Fechado</p>
            ) : (
              <ul className="space-y-2">
                {(rascunho.dias[dia] ?? []).map((linha, posicao) => {
                  const erroInicio = erroDaLinha(dia, posicao, "inicio");
                  const erroFim = erroDaLinha(dia, posicao, "fim");
                  const erro = erroFim ?? erroInicio;
                  const idErro = `erro-faixa-${dia}-${posicao}`;
                  return (
                    <li key={posicao} className="flex flex-wrap items-center gap-2 text-sm">
                      <input
                        type="time"
                        required
                        value={linha.inicio}
                        aria-label={`${ROTULO_DO_DIA_DA_SEMANA[dia]}, início da faixa ${posicao + 1}`}
                        aria-describedby={erro ? idErro : undefined}
                        onChange={(evento) => trocarLinha(dia, posicao, "inicio", evento.target.value)}
                        className="rounded border border-neutral-700 bg-neutral-900 px-2 py-1"
                      />
                      <span>até</span>
                      <input
                        type="time"
                        required
                        value={linha.fim}
                        aria-label={`${ROTULO_DO_DIA_DA_SEMANA[dia]}, fim da faixa ${posicao + 1}`}
                        aria-describedby={erro ? idErro : undefined}
                        onChange={(evento) => trocarLinha(dia, posicao, "fim", evento.target.value)}
                        className="rounded border border-neutral-700 bg-neutral-900 px-2 py-1"
                      />
                      <button
                        type="button"
                        onClick={() => editarDia(dia, (linhas) => linhas.filter((_, i) => i !== posicao))}
                        aria-label={`Remover a faixa ${posicao + 1} de ${ROTULO_DO_DIA_DA_SEMANA[dia]}`}
                        className="rounded border border-neutral-700 px-2 py-1 text-xs hover:bg-neutral-900"
                      >
                        Remover
                      </button>
                      {erro && (
                        <p id={idErro} className="w-full text-red-400">
                          {erro}
                        </p>
                      )}
                    </li>
                  );
                })}
              </ul>
            )}
            <div className="mt-2">
              <button
                type="button"
                onClick={() => editarDia(dia, (linhas) => [...linhas, { inicio: "08:00", fim: "12:00" }])}
                className="rounded border border-neutral-700 px-2 py-1 text-xs hover:bg-neutral-900"
              >
                Adicionar faixa
              </button>
            </div>
          </fieldset>
        ))}
      </div>

      <div className="mt-5 flex items-center gap-3">
        <button
          type="submit"
          disabled={salvar.isPending}
          className="rounded bg-emerald-700 px-3 py-1 text-sm font-medium hover:bg-emerald-600 disabled:opacity-60"
        >
          {salvar.isPending ? "Salvando…" : "Salvar"}
        </button>
        <span className="text-sm text-neutral-500">
          As mudanças valem na hora, sem reiniciar o serviço.
        </span>
      </div>
    </form>
  );
}

/** Esqueleto da tela: a forma dela antes de a política chegar, sem spinner de página inteira. */
function Esqueleto() {
  return (
    <>
      <p role="status" className="sr-only">
        Carregando a política de atendimento…
      </p>
      <div aria-hidden className="mt-4 max-w-2xl space-y-3">
        {[0, 1, 2, 3].map((linha) => (
          <div key={linha} className="h-16 animate-pulse rounded bg-neutral-900" />
        ))}
      </div>
    </>
  );
}
