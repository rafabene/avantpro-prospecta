import { useState, type FormEvent } from "react";
import { useInfiniteQuery, useMutation, useQueryClient } from "@tanstack/react-query";
import {
  atualizarUsuario,
  criarUsuario,
  listarUsuarios,
  redefinirSenha,
  type Papel,
  type Usuario,
} from "../api/client";
import { useSessao } from "../sessao";
import { PAPEIS, ROTULO_DO_PAPEL, quando } from "./dicionario";
import { Mensagem, type Severidade } from "./Mensagem";

/**
 * A tela de Usuários (F0.1): criar com senha temporária, conceder papel, redefinir a senha de quem
 * a esqueceu e desativar em vez de apagar. Antes dela, isso só se fazia por `curl`.
 *
 * A casca e a porteira do papel não estão aqui: são da área autenticada, e valem para toda tela.
 */
export default function Usuarios() {
  return (
    <>
      <h1 className="text-2xl font-semibold">Usuários</h1>
      <ControleDeUsuarios />
    </>
  );
}

/** O recorte da lista por situação. A conta desativada não some do sistema — sai do caminho. */
type Situacao = "ativos" | "todos" | "desativados";

/** filtroDeSituacao traduz a escolha da tela no filtro do contrato; vazio é "todos". */
function filtroDeSituacao(situacao: Situacao): { ativo?: boolean } {
  switch (situacao) {
    case "ativos":
      return { ativo: true };
    case "desativados":
      return { ativo: false };
    default:
      return {};
  }
}

/**
 * A mensagem diz **o que** aconteceu, e não só que algo mudou: com o recorte em "Ativos", a conta
 * desativada sai da lista, e sem a frase o admin acharia que ela sumiu.
 */
function textoDaMudanca(usuario: Usuario, mudanca: { active?: boolean; role?: Papel }, situacao: Situacao): string {
  if (mudanca.active === false) {
    return situacao === "ativos"
      ? `Acesso de ${usuario.email} desativado. A conta saiu da lista; veja em Desativados.`
      : `Acesso de ${usuario.email} desativado.`;
  }
  if (mudanca.active === true) {
    return situacao === "desativados"
      ? `Acesso de ${usuario.email} reativado. A conta saiu da lista; veja em Ativos.`
      : `Acesso de ${usuario.email} reativado.`;
  }
  return `Papel de ${usuario.email} alterado para ${ROTULO_DO_PAPEL[usuario.role]}.`;
}

function ControleDeUsuarios() {
  const sessao = useSessao();
  const cache = useQueryClient();
  const [situacao, setSituacao] = useState<Situacao>("ativos");
  const [aviso, setAviso] = useState<{ texto: string; severidade: Severidade } | null>(null);
  const [senhaRedefinida, setSenhaRedefinida] = useState<{ email: string; senha: string } | null>(null);

  const filtro = filtroDeSituacao(situacao);
  // A chave carrega o filtro: o recorte é parte da consulta, e trocar de recorte é uma leitura
  // nova em vez de um cache que mente. A lista é **paginada** — a escola tem mais gente do que
  // cabe numa tela, e a lista sem paginação escondia quem passava da primeira página.
  const usuarios = useInfiniteQuery({
    queryKey: ["usuarios", filtro],
    queryFn: ({ pageParam }) => listarUsuarios(filtro, pageParam),
    initialPageParam: 1,
    getNextPageParam: (ultima, paginas) => {
      const lidos = paginas.reduce((total, pagina) => total + pagina.usuarios.length, 0);
      return lidos < ultima.total ? paginas.length + 1 : undefined;
    },
  });
  const lista = usuarios.data?.pages.flatMap((pagina) => pagina.usuarios) ?? [];
  const total = usuarios.data?.pages[0]?.total ?? 0;

  const trocar = useMutation({
    mutationFn: (mudanca: { id: string; role?: Papel; active?: boolean }) =>
      atualizarUsuario(mudanca.id, { role: mudanca.role, active: mudanca.active }),
    onSuccess: async (resultado, mudanca) => {
      if (!resultado.ok) {
        setAviso({ texto: resultado.mensagem, severidade: "erro" });
        return;
      }
      setAviso({ texto: textoDaMudanca(resultado.usuario, mudanca, situacao), severidade: "informacao" });
      // A mudança também entra na trilha: a tela de auditoria é refeita.
      await Promise.all([
        cache.invalidateQueries({ queryKey: ["usuarios"] }),
        cache.invalidateQueries({ queryKey: ["auditoria"] }),
      ]);
    },
  });

  const redefinir = useMutation({
    mutationFn: (usuario: Usuario) => redefinirSenha(usuario.id),
    onMutate: () => {
      setAviso(null);
      setSenhaRedefinida(null);
    },
    onSuccess: async (resultado, usuario) => {
      if (!resultado.ok) {
        setAviso({ texto: resultado.mensagem, severidade: "erro" });
        return;
      }
      setSenhaRedefinida({ email: usuario.email, senha: resultado.senhaTemporaria });
      await cache.invalidateQueries({ queryKey: ["auditoria"] });
    },
  });

  return (
    <>
      <p className="mt-1 text-sm text-neutral-400">
        Desativar uma conta revoga as sessões na hora e nunca apaga o usuário — o autor precisa
        continuar aparecendo na trilha.
      </p>
      {aviso && <Mensagem ancora="tela" severidade={aviso.severidade} texto={aviso.texto} />}
      {senhaRedefinida && (
        <SenhaTemporaria
          titulo={`Senha temporária de ${senhaRedefinida.email} — ela aparece uma única vez.`}
          senha={senhaRedefinida.senha}
          orientacao="As sessões dela foram encerradas. Entregue a senha em mão; ela troca no próximo acesso."
        />
      )}

      <FormularioDeUsuario
        aoCriar={() => {
          setAviso(null);
          void cache.invalidateQueries({ queryKey: ["usuarios"] });
        }}
      />

      <section className="mt-10">
        <div className="flex flex-wrap items-end justify-between gap-3">
          <h2 className="text-lg font-semibold">Quem tem acesso</h2>
          <div className="flex flex-col">
            <label className="text-sm" htmlFor="filtro-situacao">
              Situação
            </label>
            <select
              id="filtro-situacao"
              value={situacao}
              onChange={(e) => setSituacao(e.target.value as Situacao)}
              className="mt-1 rounded border border-neutral-700 bg-neutral-900 px-3 py-2"
            >
              <option value="ativos">Ativos</option>
              <option value="todos">Todos</option>
              <option value="desativados">Desativados</option>
            </select>
          </div>
        </div>
        <ListaDeUsuarios
          usuarios={lista}
          total={total}
          carregando={usuarios.isPending}
          carregandoMais={usuarios.isFetchingNextPage}
          temMais={usuarios.hasNextPage}
          aoCarregarMais={() => void usuarios.fetchNextPage()}
          erro={usuarios.isError ? (usuarios.error as Error).message : ""}
          ocupado={trocar.isPending || redefinir.isPending}
          situacao={situacao}
          idDoAtual={sessao.data?.id ?? ""}
          aoTrocarSituacao={setSituacao}
          aoMudarPapel={(id, role) => trocar.mutate({ id, role })}
          aoAlternarSituacao={(id, active) => trocar.mutate({ id, active })}
          aoRedefinirSenha={(usuario) => redefinir.mutate(usuario)}
        />
      </section>
    </>
  );
}

function FormularioDeUsuario({ aoCriar }: { aoCriar: () => void }) {
  const [email, setEmail] = useState("");
  const [papel, setPapel] = useState<Papel>("atendente");
  const [senhaTemporaria, setSenhaTemporaria] = useState("");
  const [erro, setErro] = useState("");

  const criar = useMutation({
    mutationFn: () => criarUsuario(email, papel),
    onSuccess: (resultado) => {
      if (!resultado.ok) {
        setErro(resultado.mensagem);
        return;
      }
      // A senha aparece **uma vez**: é o admin quem a entrega, sem e-mail transacional.
      setSenhaTemporaria(resultado.senhaTemporaria);
      setErro("");
      setEmail("");
      aoCriar();
    },
  });

  function enviar(evento: FormEvent) {
    evento.preventDefault();
    setErro("");
    setSenhaTemporaria("");
    criar.mutate();
  }

  return (
    <section className="mt-8 rounded-lg border border-neutral-800 p-5">
      <h2 className="text-lg font-semibold">Novo usuário</h2>
      <form onSubmit={enviar} className="mt-3 flex flex-wrap items-end gap-3">
        <div className="flex flex-col">
          <label className="text-sm" htmlFor="novo-email">
            E-mail
          </label>
          <input
            id="novo-email"
            type="email"
            required
            autoComplete="off"
            value={email}
            onChange={(e) => setEmail(e.target.value)}
            className="mt-1 rounded border border-neutral-700 bg-neutral-900 px-3 py-2"
          />
        </div>
        <div className="flex flex-col">
          <label className="text-sm" htmlFor="novo-papel">
            Papel
          </label>
          <select
            id="novo-papel"
            value={papel}
            onChange={(e) => setPapel(e.target.value as Papel)}
            className="mt-1 rounded border border-neutral-700 bg-neutral-900 px-3 py-2"
          >
            {PAPEIS.map((p) => (
              <option key={p} value={p}>
                {ROTULO_DO_PAPEL[p]}
              </option>
            ))}
          </select>
        </div>
        <button
          type="submit"
          disabled={criar.isPending}
          className="rounded bg-emerald-600 px-4 py-2 font-medium text-white disabled:opacity-60"
        >
          {criar.isPending ? "Criando…" : "Criar usuário"}
        </button>
      </form>

      {/* O erro do formulário fica no topo, sob o título: o texto vem da API, não da tela. */}
      <Mensagem ancora="formulario" severidade="erro" texto={erro} />
      {senhaTemporaria && (
        <SenhaTemporaria
          titulo="Senha temporária — ela aparece uma única vez."
          senha={senhaTemporaria}
          orientacao="Entregue ao usuário em mão; ele troca no primeiro acesso."
        />
      )}
    </section>
  );
}

/**
 * A senha temporária, na criação e na redefinição. Ela é estado da tela: sair dela ou recarregar a
 * tira, e não há como lê-la de novo — o banco só guarda o hash.
 */
function SenhaTemporaria({ titulo, senha, orientacao }: { titulo: string; senha: string; orientacao: string }) {
  return (
    <div className="mt-4 rounded border border-amber-800/70 bg-amber-950/50 px-3 py-2 text-sm text-amber-200">
      <p className="font-medium">{titulo}</p>
      <p aria-label="Senha temporária" className="mt-1 font-mono text-base text-amber-100">
        {senha}
      </p>
      <p className="mt-1">{orientacao}</p>
    </div>
  );
}

function ListaDeUsuarios({
  usuarios,
  total,
  carregando,
  carregandoMais,
  temMais,
  aoCarregarMais,
  erro,
  ocupado,
  situacao,
  idDoAtual,
  aoTrocarSituacao,
  aoMudarPapel,
  aoAlternarSituacao,
  aoRedefinirSenha,
}: {
  usuarios: Usuario[] | undefined;
  total: number;
  carregando: boolean;
  carregandoMais: boolean;
  temMais: boolean;
  aoCarregarMais: () => void;
  erro: string;
  ocupado: boolean;
  situacao: Situacao;
  idDoAtual: string;
  aoTrocarSituacao: (situacao: Situacao) => void;
  aoMudarPapel: (id: string, role: Papel) => void;
  aoAlternarSituacao: (id: string, active: boolean) => void;
  aoRedefinirSenha: (usuario: Usuario) => void;
}) {
  // A redefinição derruba as sessões de alguém: pede confirmação, na própria linha.
  const [confirmando, setConfirmando] = useState("");

  if (carregando) {
    return <Mensagem ancora="area" severidade="informacao" texto="Carregando usuários…" />;
  }
  if (erro) {
    return <Mensagem ancora="area" severidade="erro" texto={erro} />;
  }
  // O vazio diz o que fazer, e não só que está vazio: quem procurou alguém e não achou precisa
  // saber que a conta pode estar desativada.
  if (!usuarios || usuarios.length === 0) {
    if (situacao === "ativos") {
      return (
        <>
          <Mensagem ancora="area" severidade="informacao" texto="Nenhum usuário ativo." />
          <button
            onClick={() => aoTrocarSituacao("desativados")}
            className="mt-2 rounded border border-neutral-700 px-3 py-1 text-sm hover:bg-neutral-900"
          >
            Ver os desativados
          </button>
        </>
      );
    }
    if (situacao === "desativados") {
      return <Mensagem ancora="area" severidade="informacao" texto="Nenhum usuário desativado." />;
    }
    return <Mensagem ancora="area" severidade="informacao" texto="Nenhum usuário cadastrado ainda." />;
  }

  return (
    <>
      <table className="mt-3 w-full border-collapse text-sm">
        <thead>
          <tr className="text-left text-neutral-400">
            <th className="border-b border-neutral-800 py-2">E-mail</th>
            <th className="border-b border-neutral-800 py-2">Papel</th>
            <th className="border-b border-neutral-800 py-2">Situação</th>
            <th className="border-b border-neutral-800 py-2">Último acesso</th>
            <th className="border-b border-neutral-800 py-2">Ações</th>
          </tr>
        </thead>
        <tbody>
          {usuarios.map((u) => (
            <tr key={u.id}>
              <td className="border-b border-neutral-900 py-2">{u.email}</td>
              <td className="border-b border-neutral-900 py-2">
                <label className="sr-only" htmlFor={`papel-${u.id}`}>
                  Papel de {u.email}
                </label>
                <select
                  id={`papel-${u.id}`}
                  value={u.role}
                  disabled={ocupado}
                  onChange={(e) => aoMudarPapel(u.id, e.target.value as Papel)}
                  className="rounded border border-neutral-700 bg-neutral-900 px-2 py-1"
                >
                  {PAPEIS.map((p) => (
                    <option key={p} value={p}>
                      {ROTULO_DO_PAPEL[p]}
                    </option>
                  ))}
                </select>
              </td>
              <td className="border-b border-neutral-900 py-2">{u.active ? "Ativo" : "Desativado"}</td>
              <td className="border-b border-neutral-900 py-2">{quando(u.last_login_at)}</td>
              <td className="border-b border-neutral-900 py-2">
                {u.id === idDoAtual ? (
                  // A recusa mora junto do controle: a própria conta não se desativa — ninguém a
                  // reativaria na hora, e o admin se trancaria fora. A API confirma a mesma regra.
                  // Também não se redefine a própria senha por aqui: derrubaria a sessão de quem clica.
                  <span className="text-xs text-neutral-500">sua conta não pode ser desativada</span>
                ) : confirmando === u.id ? (
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="text-xs text-neutral-300">
                      As sessões de {u.email} caem agora, e a senha é trocada no próximo acesso.
                    </span>
                    <button
                      onClick={() => {
                        setConfirmando("");
                        aoRedefinirSenha(u);
                      }}
                      disabled={ocupado}
                      className="rounded bg-amber-700 px-3 py-1 font-medium text-white disabled:opacity-60"
                    >
                      Confirmar redefinição
                    </button>
                    <button
                      onClick={() => setConfirmando("")}
                      className="rounded border border-neutral-700 px-3 py-1 hover:bg-neutral-900"
                    >
                      Cancelar
                    </button>
                  </div>
                ) : (
                  <div className="flex flex-wrap gap-2">
                    {/* Conta desativada não entra, então não há senha a redefinir: reative antes. */}
                    {u.active && (
                      <button
                        onClick={() => setConfirmando(u.id)}
                        disabled={ocupado}
                        className="rounded border border-neutral-700 px-3 py-1 hover:bg-neutral-900 disabled:opacity-60"
                      >
                        Redefinir senha
                      </button>
                    )}
                    <button
                      onClick={() => aoAlternarSituacao(u.id, !u.active)}
                      disabled={ocupado}
                      className="rounded border border-neutral-700 px-3 py-1 hover:bg-neutral-900 disabled:opacity-60"
                    >
                      {u.active ? "Desativar" : "Reativar"}
                    </button>
                  </div>
                )}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
      {/* O total diz que a lista é maior do que a página: sem ele, quem chegasse ao fim acharia que
          viu todo mundo. */}
      <div className="mt-3 flex flex-wrap items-center gap-3 text-sm text-neutral-400">
        <p>
          {usuarios.length} de {total}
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
