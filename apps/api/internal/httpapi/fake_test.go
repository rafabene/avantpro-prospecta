package httpapi

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/rafabene/avantpro-prospecta/apps/api/internal/auth"
	"github.com/rafabene/avantpro-prospecta/apps/api/internal/store"
)

// fakeBanco guarda o estado em memória: os handlers são testados sem PostgreSQL, e o
// caminho real do banco fica no teste de integração.
type fakeBanco struct {
	pingErr error

	canal          store.EstadoDoCanal
	canalConhecido bool
	canalErr       error

	user    store.User
	userErr error

	byID          map[string]store.User
	createdUsers  []store.User
	createdHashes []string
	createUserErr error

	updatedPasswordHash string
	updatedMustChange   bool

	auditoria   []store.AuditEvent
	ultimoLogin time.Time

	mu       sync.Mutex
	sessions map[string]auth.Session

	// A posse é decisão do banco (a linha travada); aqui o fake devolve o resultado que o teste
	// pede e guarda a chamada, para o handler ser testado na tradução para HTTP.
	conversa     store.Conversa
	conversaErr  error
	chamadaPosse chamadaDePosse

	// Os eventos de tempo real: a ordem e a serialização são do banco (integração). O teste
	// acrescenta com `novoEvento`, sob o mesmo mutex, enquanto o stream lê. `proximoID` guarda a
	// identidade mesmo quando `esquecerIniciais` tira o começo, como a retenção faz.
	eventos    []store.Evento
	proximoID  int64
	eventosErr error

	// A fila: a ordem é do banco (teste de integração); o fake devolve a página e guarda o filtro.
	fila         []store.Conversa
	filtroDaFila *store.ConversaFiltro

	// As pendências: a derivação e a ordem são do store (teste de integração); o fake devolve o
	// que o teste pôs e guarda o filtro e o fuso, para o handler ser testado na tradução para HTTP.
	pendencias         []store.Pendencia
	pendenciasProximo  *store.PosicaoNaFila
	pendenciasErr      error
	filtroDePendencias *store.PendenciaFiltro
	fusoDePendencias   *time.Location

	// A thread: a ordem e o corte são do banco (integração); o fake devolve o que o teste pôs.
	mensagens        []store.Mensagem
	mensagemAnterior *store.PosicaoNaThread
	filtroDaThread   *store.MensagemFiltro
	conversaDaThread string

	// O envio: a trava e a gravação são do banco (integração). O fake confere a posse pelo
	// erro que o teste pôs, chama o despacho com a conversa e guarda o aceito pela chave.
	envioErr       error
	pedidosDeEnvio []store.EnvioDaInbox
	enviadas       map[string]store.Mensagem

	// A política da escola (#228): a leitura devolve o que o teste pôs; a escrita valida como o
	// store (chama a mesma função) e guarda o ato, para o handler ser testado na tradução.
	politica        store.PoliticaDeAtendimento
	politicaErr     error
	autorDaPolitica store.AuditEvent

	// O playbook (#98): a leitura devolve o que o teste pôs (ou ErrNotFound); a escrita valida como
	// o store (chama a mesma função) e guarda o ato, para o handler ser testado na tradução.
	playbook        store.Playbook
	playbookErr     error
	autorDoPlaybook store.AuditEvent

	// A qualificação (#265): a leitura e a escrita devolvem o que o teste pôs (ou o erro, tipicamente
	// ErrNotFound); a escrita valida como o store (chama a **mesma** função), e o pedido fica guardado
	// para o teste conferir a tradução do contrato sem um banco de verdade.
	lead           store.Lead
	leadErr        error
	pedidoDeLead   store.NovoLead
	correcaoDeLead store.AlteracaoDeLead
}

// chamadaDePosse é o que o handler pediu ao banco: a ação, a conversa, o ator e o prazo.
type chamadaDePosse struct {
	acao, id, ator string
	ttl            time.Duration
}

func (f *fakeBanco) Ping(context.Context) error { return f.pingErr }

func (f *fakeBanco) EstadoDoCanal(context.Context) (store.EstadoDoCanal, bool, error) {
	return f.canal, f.canalConhecido, f.canalErr
}

func (f *fakeBanco) UserByEmail(_ context.Context, email string) (store.User, error) {
	if f.userErr != nil {
		return store.User{}, f.userErr
	}
	if f.user.Email != email {
		return store.User{}, store.ErrNotFound
	}
	return f.user, nil
}

func (f *fakeBanco) UserByID(_ context.Context, id string) (store.User, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if usuario, ok := f.byID[id]; ok {
		return usuario, nil
	}
	if f.user.ID == id {
		return f.user, nil
	}
	return store.User{}, store.ErrNotFound
}

func (f *fakeBanco) RecordAudit(_ context.Context, e store.AuditEvent) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.auditoria = append(f.auditoria, e)
	return nil
}

// CreateUser imita o real: a auditoria entra junto do ato, na mesma chamada.
func (f *fakeBanco) CreateUser(_ context.Context, u store.User, passwordHash string, auditoria *store.AuditEvent) error {
	if f.createUserErr != nil {
		return f.createUserErr
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.byID == nil {
		f.byID = map[string]store.User{}
	}
	f.byID[u.ID] = u
	f.createdUsers = append(f.createdUsers, u)
	f.createdHashes = append(f.createdHashes, passwordHash)
	if auditoria != nil {
		f.auditoria = append(f.auditoria, *auditoria)
	}
	return nil
}

func (f *fakeBanco) UpdatePassword(_ context.Context, userID, passwordHash string, mustChangePassword bool, auditoria *store.AuditEvent) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	if auditoria != nil {
		f.auditoria = append(f.auditoria, *auditoria)
	}

	encontrado := false
	if f.user.ID == userID {
		f.user.PasswordHash = passwordHash
		f.user.MustChangePassword = mustChangePassword
		encontrado = true
	}
	if usuario, ok := f.byID[userID]; ok {
		usuario.PasswordHash = passwordHash
		usuario.MustChangePassword = mustChangePassword
		f.byID[userID] = usuario
		encontrado = true
	}
	if !encontrado {
		return store.ErrNotFound
	}
	f.updatedPasswordHash = passwordHash
	f.updatedMustChange = mustChangePassword
	return nil
}

func (f *fakeBanco) UpdateLastLogin(_ context.Context, userID string, quando time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ultimoLogin = quando
	if f.user.ID == userID {
		return nil
	}
	if _, ok := f.byID[userID]; ok {
		return nil
	}
	return store.ErrNotFound
}

// ChangePassword imita o real: troca, derruba as sessões do usuário e registra, no mesmo
// passo.
func (f *fakeBanco) ChangePassword(ctx context.Context, userID, passwordHash string, mustChangePassword bool, auditoria *store.AuditEvent) error {
	if err := f.UpdatePassword(ctx, userID, passwordHash, mustChangePassword, auditoria); err != nil {
		return err
	}
	return f.DeleteUserSessions(ctx, userID)
}

func (f *fakeBanco) CreateSession(_ context.Context, s auth.Session) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.sessions == nil {
		f.sessions = map[string]auth.Session{}
	}
	f.sessions[s.TokenHash] = s
	return nil
}

func (f *fakeBanco) SessionByTokenHash(_ context.Context, hash string) (auth.Session, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, ok := f.sessions[hash]
	if !ok {
		return auth.Session{}, auth.ErrSessionNotFound
	}
	return s, nil
}

func (f *fakeBanco) TouchSession(_ context.Context, id string, seenAt time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	found := false
	for hash, s := range f.sessions {
		if s.ID == id {
			s.LastSeenAt = seenAt
			f.sessions[hash] = s
			found = true
		}
	}
	if !found {
		return auth.ErrSessionNotFound
	}
	return nil
}

func (f *fakeBanco) DeleteSession(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for hash, s := range f.sessions {
		if s.ID == id {
			delete(f.sessions, hash)
		}
	}
	return nil
}

func (f *fakeBanco) DeleteUserSessions(_ context.Context, userID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for hash, s := range f.sessions {
		if s.UserID == userID {
			delete(f.sessions, hash)
		}
	}
	return nil
}

func (f *fakeBanco) RotateSession(_ context.Context, oldID string, s auth.Session) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	found := false
	for hash, current := range f.sessions {
		if current.ID == oldID {
			delete(f.sessions, hash)
			f.sessions[s.TokenHash] = s
			found = true
		}
	}
	if !found {
		return auth.ErrSessionNotFound
	}
	return nil
}

func (f *fakeBanco) totalSessions() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.sessions)
}

func (f *fakeBanco) sessionsOf(userID string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	total := 0
	for _, s := range f.sessions {
		if s.UserID == userID {
			total++
		}
	}
	return total
}

func (f *fakeBanco) sessionHashes() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	hashes := make([]string, 0, len(f.sessions))
	for hash := range f.sessions {
		hashes = append(hashes, hash)
	}
	return hashes
}

// usuarios reúne o usuário da sessão e os do mapa, sem repetir. A lista real não distingue
// "quem entrou" de "quem está cadastrado", e o fake também não pode.
func (f *fakeBanco) usuarios() []store.User {
	vistos := map[string]bool{}
	out := make([]store.User, 0, len(f.byID)+1)
	if f.user.ID != "" {
		out = append(out, f.user)
		vistos[f.user.ID] = true
	}
	for _, u := range f.byID {
		if !vistos[u.ID] {
			out = append(out, u)
			vistos[u.ID] = true
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Email < out[j].Email })
	return out
}

func (f *fakeBanco) ListUsers(_ context.Context, filtro store.UserFiltro) ([]store.User, int, *string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	filtrados := make([]store.User, 0)
	for _, u := range f.usuarios() {
		if filtro.Role != "" && u.Role != filtro.Role {
			continue
		}
		if filtro.Ativo != nil && u.Active != *filtro.Ativo {
			continue
		}
		filtrados = append(filtrados, u)
	}
	total := len(filtrados)

	// A página começa **depois** do cursor (o e-mail da última linha lida), como a consulta real:
	// a lista já vem ordenada por e-mail.
	pagina := make([]store.User, 0, filtro.Limit)
	for _, u := range filtrados {
		if filtro.Apos != "" && u.Email <= filtro.Apos {
			continue
		}
		pagina = append(pagina, u)
	}
	var proximo *string
	if filtro.Limit > 0 && len(pagina) > filtro.Limit {
		pagina = pagina[:filtro.Limit]
		email := pagina[len(pagina)-1].Email
		proximo = &email
	}
	return pagina, total, proximo, nil
}

func (f *fakeBanco) UpdateUser(_ context.Context, id string, alt store.AlteracaoDeUsuario, autor store.AuditEvent) (store.User, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	var atual store.User
	encontrado := false
	if f.user.ID == id {
		atual, encontrado = f.user, true
	} else if u, ok := f.byID[id]; ok {
		atual, encontrado = u, true
	}
	if !encontrado {
		return store.User{}, store.ErrNotFound
	}

	papelAnterior, ativoAnterior := atual.Role, atual.Active
	novoPapel := papelAnterior
	if alt.Role != nil {
		novoPapel = *alt.Role
	}
	novoAtivo := ativoAnterior
	if alt.Active != nil {
		novoAtivo = *alt.Active
	}
	if papelAnterior == "admin" && ativoAnterior && (novoPapel != "admin" || !novoAtivo) {
		admins := 0
		for _, u := range f.usuarios() {
			if u.Role == "admin" && u.Active {
				admins++
			}
		}
		if admins <= 1 {
			return store.User{}, store.ErrUltimoAdmin
		}
	}

	atual.Role, atual.Active = novoPapel, novoAtivo
	if f.user.ID == id {
		f.user = atual
	} else {
		f.byID[id] = atual
	}

	// Desativar derruba as sessões do usuário, como a transação real.
	if ativoAnterior && !novoAtivo {
		for hash, s := range f.sessions {
			if s.UserID == id {
				delete(f.sessions, hash)
			}
		}
	}

	// Um evento por mudança de fato: trocar papel e desativar no mesmo pedido são dois atos.
	if alt.Role != nil && novoPapel != papelAnterior {
		f.auditoria = append(f.auditoria, store.AuditEvent{
			AtorID: autor.AtorID, Acao: store.ActionUserRoleChanged, Alvo: id,
			Motivo: papelAnterior + " → " + novoPapel, RequestID: autor.RequestID,
		})
	}
	if alt.Active != nil && novoAtivo != ativoAnterior {
		acao := store.ActionUserDeactivated
		if novoAtivo {
			acao = store.ActionUserReactivated
		}
		f.auditoria = append(f.auditoria, store.AuditEvent{AtorID: autor.AtorID, Acao: acao, Alvo: id, RequestID: autor.RequestID})
	}
	return atual, nil
}

func (f *fakeBanco) ListAudit(_ context.Context, filtro store.AuditFiltro) ([]store.AuditEntry, int, *store.PosicaoNaTrilha, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	// emailDoUsuario resolve id → e-mail: o mesmo join que a consulta real faz para o ator e
	// para o alvo quando eles são usuários.
	emailDoUsuario := func(id string) *string {
		for _, u := range f.usuarios() {
			if u.ID == id {
				e := u.Email
				return &e
			}
		}
		return nil
	}

	// Do mais recente ao mais antigo, como a consulta real. O instante e o id são estáveis por
	// posição: o cursor da trilha cobre os dois, e a leitura precisa ser repetível entre páginas.
	eventos := make([]store.AuditEntry, 0, len(f.auditoria))
	for i := len(f.auditoria) - 1; i >= 0; i-- {
		e := f.auditoria[i]
		if filtro.AtorID != "" && e.AtorID != filtro.AtorID {
			continue
		}
		if filtro.Acao != "" && e.Acao != filtro.Acao {
			continue
		}
		entrada := store.AuditEntry{
			ID: idDaTrilhaDoFake(i), Acao: e.Acao, Alvo: e.Alvo, Motivo: e.Motivo,
			CriadoEm: instanteDaTrilhaDoFake(i),
		}
		// O alvo é resolvido para o e-mail quando é um usuário, como o join da consulta real.
		if email := emailDoUsuario(e.Alvo); email != nil {
			entrada.AlvoEmail = email
		}
		entrada.MotivoEmail = emailDoUsuario(e.Motivo)
		if e.AtorID != "" {
			id := e.AtorID
			entrada.AtorID = &id
			entrada.AtorEmail = emailDoUsuario(e.AtorID)
		}
		eventos = append(eventos, entrada)
	}
	total := len(eventos)

	// A página começa depois do cursor (a posição do último evento lido), como a consulta real.
	pagina := make([]store.AuditEntry, 0, filtro.Limit)
	for _, e := range eventos {
		if filtro.Apos != nil && !antesDaPosicao(e, *filtro.Apos) {
			continue
		}
		pagina = append(pagina, e)
	}
	var proximo *store.PosicaoNaTrilha
	if filtro.Limit > 0 && len(pagina) > filtro.Limit {
		pagina = pagina[:filtro.Limit]
		ultimo := pagina[len(pagina)-1]
		proximo = &store.PosicaoNaTrilha{CriadoEm: ultimo.CriadoEm, ID: ultimo.ID}
	}
	return pagina, total, proximo, nil
}

// antesDaPosicao é o `(created_at, id) < cursor` da consulta real: a linha vem depois da posição
// quando o instante é menor, ou quando é o mesmo e o id é menor.
func antesDaPosicao(e store.AuditEntry, apos store.PosicaoNaTrilha) bool {
	if e.CriadoEm.Before(apos.CriadoEm) {
		return true
	}
	return e.CriadoEm.Equal(apos.CriadoEm) && e.ID < apos.ID
}

// O instante e o id da linha da trilha são estáveis por posição: `time.Now()` e um uuid novo a
// cada leitura não dariam ao cursor a chave que ele precisa cobrir.
func instanteDaTrilhaDoFake(posicao int) time.Time {
	return time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(posicao) * time.Millisecond)
}

func idDaTrilhaDoFake(posicao int) string {
	return fmt.Sprintf("00000000-0000-7000-8000-%012x", posicao+1)
}

func (f *fakeBanco) AssumirConversa(_ context.Context, id string, ttl time.Duration, autor store.AuditEvent) (store.Conversa, error) {
	f.chamadaPosse = chamadaDePosse{acao: "assumir", id: id, ator: autor.AtorID, ttl: ttl}
	return f.conversa, f.conversaErr
}

func (f *fakeBanco) RenovarPosse(_ context.Context, id, atorID string, ttl time.Duration) (store.Conversa, error) {
	f.chamadaPosse = chamadaDePosse{acao: "renovar", id: id, ator: atorID, ttl: ttl}
	return f.conversa, f.conversaErr
}

func (f *fakeBanco) LiberarConversa(_ context.Context, id string, autor store.AuditEvent) (store.Conversa, error) {
	f.chamadaPosse = chamadaDePosse{acao: "liberar", id: id, ator: autor.AtorID}
	return f.conversa, f.conversaErr
}

func (f *fakeBanco) UltimoEvento(context.Context) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var maior int64
	for _, e := range f.eventos {
		maior = max(maior, e.ID)
	}
	return maior, f.eventosErr
}

func (f *fakeBanco) MenorEvento(context.Context) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var menor int64
	for _, e := range f.eventos {
		if menor == 0 || e.ID < menor {
			menor = e.ID
		}
	}
	return menor, f.eventosErr
}

func (f *fakeBanco) EventosDepois(_ context.Context, depois int64, limite int) ([]store.Evento, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var lote []store.Evento
	for _, e := range f.eventos {
		if e.ID > depois && len(lote) < limite {
			lote = append(lote, e)
		}
	}
	return lote, f.eventosErr
}

func (f *fakeBanco) EncerrarConversa(_ context.Context, id string, autor store.AuditEvent) (store.Conversa, error) {
	f.chamadaPosse = chamadaDePosse{acao: "encerrar", id: id, ator: autor.AtorID}
	return f.conversa, f.conversaErr
}

func (f *fakeBanco) Conversa(_ context.Context, id string) (store.Conversa, error) {
	f.chamadaPosse = chamadaDePosse{acao: "ler", id: id}
	return f.conversa, f.conversaErr
}

func (f *fakeBanco) ListarConversas(_ context.Context, filtro store.ConversaFiltro) ([]store.Conversa, int, error) {
	f.filtroDaFila = &filtro
	return f.fila, len(f.fila), f.conversaErr
}

func (f *fakeBanco) ListarPendencias(_ context.Context, filtro store.PendenciaFiltro, loc *time.Location) ([]store.Pendencia, int, *store.PosicaoNaFila, error) {
	f.filtroDePendencias = &filtro
	f.fusoDePendencias = loc
	if f.pendenciasErr != nil {
		return nil, 0, nil, f.pendenciasErr
	}
	return f.pendencias, len(f.pendencias), f.pendenciasProximo, nil
}

func (f *fakeBanco) EnviarPelaInbox(ctx context.Context, envio store.EnvioDaInbox, despachar store.Despacho) (store.Mensagem, bool, error) {
	f.pedidosDeEnvio = append(f.pedidosDeEnvio, envio)
	if m, ok := f.enviadas[envio.Chave]; ok {
		return m, true, nil
	}
	if f.envioErr != nil {
		return store.Mensagem{}, false, f.envioErr
	}
	comprovante, err := despachar(ctx, f.conversa)
	if err != nil {
		return store.Mensagem{}, false, err
	}
	email := f.user.Email
	m := store.Mensagem{
		ID: uuid.NewString(), Direcao: "saida", Origem: ptr("api"), AutorID: &envio.AutorID, AutorEmail: &email,
		Tipo: "text", Corpo: &envio.Texto, OcorridaEm: comprovante.AceitoEm,
	}
	if envio.Template != nil {
		m.Tipo, m.TemplateNome, m.TemplateCategoria = "template", &envio.Template.Nome, &envio.Template.Categoria
	}
	if f.enviadas == nil {
		f.enviadas = map[string]store.Mensagem{}
	}
	f.enviadas[envio.Chave] = m
	return m, false, nil
}

func (f *fakeBanco) ListarMensagens(_ context.Context, conversaID string, filtro store.MensagemFiltro) ([]store.Mensagem, *store.PosicaoNaThread, error) {
	f.conversaDaThread, f.filtroDaThread = conversaID, &filtro
	return f.mensagens, f.mensagemAnterior, f.conversaErr
}

// PoliticaDeAtendimento devolve o que o teste pôs: a leitura real é do banco (integração).
func (f *fakeBanco) PoliticaDeAtendimento(context.Context, *time.Location) (store.PoliticaDeAtendimento, error) {
	return f.politica, f.politicaErr
}

// SubstituirPoliticaDeAtendimento valida como o store — chama a **mesma** função — e guarda o ato,
// para o teste do handler conferir o 422 com texto sem um banco de verdade.
func (f *fakeBanco) SubstituirPoliticaDeAtendimento(_ context.Context, faixas []store.Faixa, sla time.Duration, autor store.AuditEvent) error {
	if violacoes := store.ValidarPoliticaDeAtendimento(faixas); len(violacoes) > 0 {
		return &store.PoliticaInvalida{Violacoes: violacoes}
	}
	f.autorDaPolitica = autor
	f.politica = store.PoliticaDeAtendimento{Horario: store.NovoHorario(time.UTC, faixas), SLA: sla}
	return nil
}

// LerPlaybook devolve o que o teste pôs (ou o erro, tipicamente ErrNotFound): a leitura real é do
// banco (integração).
func (f *fakeBanco) LerPlaybook(context.Context) (store.Playbook, error) {
	return f.playbook, f.playbookErr
}

// SubstituirPlaybook valida como o store — chama a **mesma** função — e guarda o ato, para o teste
// do handler conferir o 422 com texto e a auditoria sem um banco de verdade.
func (f *fakeBanco) SubstituirPlaybook(_ context.Context, pb store.Playbook, autor store.AuditEvent) error {
	if violacoes := store.ValidarPlaybook(pb); len(violacoes) > 0 {
		return &store.PlaybookInvalido{Violacoes: violacoes}
	}
	f.autorDoPlaybook = autor
	f.playbook = pb
	return nil
}

// CriarLead devolve o lead que o teste pôs e valida o `quem_escreve` como o store — a **mesma**
// função. É o que dá o `422` do handler sem um banco de verdade: no store quem recusa é o `CHECK`, e
// ele não existe aqui.
func (f *fakeBanco) CriarLead(_ context.Context, novo store.NovoLead) (store.Lead, error) {
	if violacoes := store.ValidarQuemEscreve(novo.QuemEscreve); len(violacoes) > 0 {
		return store.Lead{}, &store.LeadInvalido{Violacoes: violacoes}
	}
	if f.leadErr != nil {
		return store.Lead{}, f.leadErr
	}
	f.pedidoDeLead = novo
	return f.lead, nil
}

// LeadPorID devolve o que o teste pôs (ou o erro, tipicamente ErrNotFound): a leitura real é do banco.
func (f *fakeBanco) LeadPorID(context.Context, string) (store.Lead, error) {
	return f.lead, f.leadErr
}

// AtualizarLead guarda a correção e valida o `quem_escreve` como o store, pelo mesmo motivo da criação.
func (f *fakeBanco) AtualizarLead(_ context.Context, _ string, alt store.AlteracaoDeLead) (store.Lead, error) {
	if violacoes := store.ValidarQuemEscreve(alt.QuemEscreve); len(violacoes) > 0 {
		return store.Lead{}, &store.LeadInvalido{Violacoes: violacoes}
	}
	if f.leadErr != nil {
		return store.Lead{}, f.leadErr
	}
	f.correcaoDeLead = alt
	return f.lead, nil
}

var _ Banco = (*fakeBanco)(nil)
