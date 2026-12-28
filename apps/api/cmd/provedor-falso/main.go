// Comando de desenvolvimento e de teste: um provedor de canal **falso**, que responde o que o
// adaptador do Pilot Status pergunta — catálogo de templates, janela de mensagem livre e o envio.
//
// Existe por dois motivos, e os dois são o mesmo: o adaptador **de verdade** precisa de um provedor
// que responda. No e2e, sem ele, todo envio bate na rede de verdade e falha, e o compositor não
// teria como ser provado; no desenvolvimento, sem ele, quem abre a tela não vê o compositor
// funcionando por falta de credencial. O que muda entre os ambientes é só o endereço
// (`WA_BASE_URL`): o adaptador é o mesmo.
//
// Os caminhos `/controle/*` **não existem** no provedor: são daqui, e é por eles que o teste abre e
// fecha a janela, limpa o que chegou e vê o que foi enviado.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"sync"
	"time"
)

// credencial e número são os cabeçalhos que o adaptador manda; o falso só registra **se** vieram —
// nunca o valor, que é segredo.
const (
	cabecalhoCredencial = "x-api-key"
	cabecalhoNumero     = "x-whatsapp-number-id"
	cabecalhoChave      = "Idempotency-Key"
)

func main() {
	porta := flag.String("porta", "8090", "porta onde o provedor falso escuta")
	aberta := flag.Bool("janela", true, "a janela de mensagem livre nasce aberta")
	flag.Parse()

	servidor := novoProvedor(*aberta)
	mux := http.NewServeMux()
	// O e2e usa o `/health` para saber que o provedor subiu; não há nada de negócio nele.
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		responder(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("GET /v1/templates", servidor.listarTemplates)
	mux.HandleFunc("GET /v1/service-window", servidor.janela)
	mux.HandleFunc("POST /v1/messages/send", servidor.enviar)
	mux.HandleFunc("POST /controle/janela", servidor.controlarJanela)
	mux.HandleFunc("GET /controle/enviados", servidor.listarEnviados)
	mux.HandleFunc("POST /controle/limpar", servidor.limpar)

	endereco := ":" + *porta
	log.Printf("provedor falso em http://localhost%s — janela de mensagem livre %v por padrão", endereco, *aberta)
	log.Printf("aponte o produto para ele com WA_BASE_URL=http://localhost%s", endereco)
	if err := http.ListenAndServe(endereco, mux); err != nil {
		log.Fatalf("provedor falso: %v", err)
	}
}

// provedor é o estado do falso: a janela, o catálogo e o que ele recebeu.
type provedor struct {
	mu sync.Mutex
	// aberta é o estado de quem nunca foi controlado; janelas guarda o que o teste controlou.
	// A janela é **do número**, como no provedor de verdade, e não do processo: sem isso, dois
	// casos em paralelo fechariam a janela um do outro.
	aberta    bool
	janelas   map[string]bool
	enviados  []enviado
	templates []templateDoProvedor
	// aceitos conta os envios da vida do processo, e **não** o tamanho da lista: o id do aceite
	// precisa ser único para sempre — o `limpar` zera a lista, e um contador que reiniciasse faria
	// dois envios diferentes receberem o mesmo id, que o produto recusa (e faz bem) por unicidade.
	aceitos int64
}

func novoProvedor(aberta bool) *provedor {
	// A lista nasce **vazia**, e não nula: `null` no JSON quebraria quem lê o que ele recebeu.
	return &provedor{aberta: aberta, janelas: map[string]bool{}, enviados: []enviado{}, templates: catalogoDoFalso()}
}

func (p *provedor) estadoDo(destino string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.janelaDo(destino)
}

// janelaDo exige o lock: é chamada de dentro dele.
func (p *provedor) janelaDo(destino string) bool {
	if aberta, controlada := p.janelas[destino]; controlada {
		return aberta
	}
	return p.aberta
}

// templateDoProvedor é a forma que o adaptador lê em `GET /v1/templates`. O `body` vai como o
// provedor de verdade o manda: um JSON em texto, com cabeçalho, corpo e rodapé.
type templateDoProvedor struct {
	ID         string   `json:"id"`
	Nome       string   `json:"name"`
	Categoria  string   `json:"category"`
	Corpo      string   `json:"body"`
	Variaveis  []string `json:"variables,omitempty"`
	Origem     string   `json:"source,omitempty"`
	StatusMeta string   `json:"metaStatus"`
	IdiomaMeta string   `json:"metaLanguage"`
	Enviavel   bool     `json:"sendable"`
}

// enviado é o que o falso guarda de cada envio aceito. O valor do token **não** entra: registra-se
// que a credencial veio, e não ela.
type enviado struct {
	Quando              time.Time         `json:"quando"`
	Destino             string            `json:"destinationNumber"`
	Texto               string            `json:"text,omitempty"`
	Template            string            `json:"templateId,omitempty"`
	Variaveis           map[string]string `json:"variables,omitempty"`
	ChaveDeIdempotencia string            `json:"chaveDeIdempotencia"`
	CredencialPresente  bool              `json:"credencialPresente"`
	NumeroPresente      bool              `json:"numeroPresente"`
}

// catalogoDoFalso cobre o que a tela precisa decidir: um com variáveis, um sem, um de marketing
// (que o produto mostra sem envio, por falta de opt-in) e um que ainda não foi aprovado.
func catalogoDoFalso() []templateDoProvedor {
	return []templateDoProvedor{
		{
			ID: "tpl_visita", Nome: "retomar_visita", Categoria: "UTILITY",
			Corpo:     `{"body":{"text":"Olá {{nome}}, a visita de {{dia}} continua de pé?"},"footer":{"text":"Escola de natação"}}`,
			Variaveis: []string{"nome", "dia"}, StatusMeta: "APPROVED", IdiomaMeta: "pt_BR", Enviavel: true,
		},
		{
			ID: "tpl_confirmacao", Nome: "confirmacao_aula", Categoria: "UTILITY",
			Corpo:      `{"body":{"text":"Sua aula está confirmada. Até breve!"}}`,
			StatusMeta: "APPROVED", IdiomaMeta: "pt_BR", Enviavel: true,
		},
		{
			ID: "tpl_matricula", Nome: "matricula_aberta", Categoria: "MARKETING",
			Corpo:     `{"header":{"text":"Matrículas abertas"},"body":{"text":"As matrículas para {{turma}} abriram!"}}`,
			Variaveis: []string{"turma"}, StatusMeta: "APPROVED", IdiomaMeta: "pt_BR", Enviavel: true,
		},
		{
			ID: "tpl_pendente", Nome: "aguardando_aprovacao", Categoria: "UTILITY",
			Corpo:      `{"body":{"text":"Este template ainda não foi aprovado."}}`,
			StatusMeta: "PENDING", IdiomaMeta: "pt_BR", Enviavel: false,
		},
	}
}

func (p *provedor) listarTemplates(w http.ResponseWriter, _ *http.Request) {
	p.mu.Lock()
	defer p.mu.Unlock()
	responder(w, http.StatusOK, p.templates)
}

// janela responde a janela de mensagem livre. Aberta, ela vale 24 horas a partir de uma hora atrás;
// fechada, a última entrada é de ontem, que é o que a regra local também diria (ADR-017, regra 5).
func (p *provedor) janela(w http.ResponseWriter, r *http.Request) {
	destino := r.URL.Query().Get("destinationNumber")
	aberta := p.estadoDo(destino)

	agora := time.Now().UTC()
	resposta := map[string]any{
		"open":          aberta,
		"windowType":    "STANDARD",
		"lastInboundAt": agora.Add(-time.Hour).Format(time.RFC3339),
		"expiresAt":     agora.Add(23 * time.Hour).Format(time.RFC3339),
	}
	if !aberta {
		resposta["open"] = false
		resposta["windowType"] = "CLOSED"
		resposta["lastInboundAt"] = agora.Add(-25 * time.Hour).Format(time.RFC3339)
		resposta["expiresAt"] = agora.Add(-time.Hour).Format(time.RFC3339)
	}
	log.Printf("janela: destinationNumber=%s → %v", destino, resposta["open"])
	responder(w, http.StatusOK, resposta)
}

// enviar é o aceite: guarda o que chegou e devolve o id que o produto usa como comprovante.
func (p *provedor) enviar(w http.ResponseWriter, r *http.Request) {
	var corpo struct {
		DestinationNumber string            `json:"destinationNumber"`
		Text              string            `json:"text"`
		TemplateID        string            `json:"templateId"`
		Variables         map[string]string `json:"variables"`
	}
	if err := json.NewDecoder(r.Body).Decode(&corpo); err != nil {
		responder(w, http.StatusBadRequest, map[string]string{"error": "corpo ilegível"})
		return
	}

	p.mu.Lock()
	registro := enviado{
		Quando: time.Now().UTC(), Destino: corpo.DestinationNumber, Texto: corpo.Text,
		Template: corpo.TemplateID, Variaveis: corpo.Variables,
		ChaveDeIdempotencia: r.Header.Get(cabecalhoChave),
		CredencialPresente:  r.Header.Get(cabecalhoCredencial) != "",
		NumeroPresente:      r.Header.Get(cabecalhoNumero) != "",
	}
	p.enviados = append(p.enviados, registro)
	p.aceitos++
	aceito := p.aceitos
	p.mu.Unlock()

	log.Printf("envio aceito: destino=%s template=%q texto=%q (chave %q)",
		registro.Destino, registro.Template, registro.Texto, registro.ChaveDeIdempotencia)
	responder(w, http.StatusCreated, map[string]string{
		"id":            fmt.Sprintf("fake-%d", aceito),
		"correlationId": fmt.Sprintf("corr-%d", aceito),
		"createdAt":     registro.Quando.Format(time.RFC3339),
	})
}

// controlarJanela é do **teste**, e não do provedor: é o que faz a janela fechar no meio da
// digitação, para o caso que o produto precisa provar.
func (p *provedor) controlarJanela(w http.ResponseWriter, r *http.Request) {
	var corpo struct {
		Destino string `json:"destino"`
		Aberta  *bool  `json:"aberta"`
	}
	if err := json.NewDecoder(r.Body).Decode(&corpo); err != nil || corpo.Aberta == nil || corpo.Destino == "" {
		responder(w, http.StatusBadRequest, map[string]string{"error": "informe {\"destino\": \"+55...\", \"aberta\": true|false}"})
		return
	}
	p.mu.Lock()
	p.janelas[corpo.Destino] = *corpo.Aberta
	p.mu.Unlock()
	log.Printf("controle: janela de %s %v", corpo.Destino, *corpo.Aberta)
	responder(w, http.StatusOK, map[string]any{"destino": corpo.Destino, "aberta": *corpo.Aberta})
}

// listarEnviados devolve o que ele recebeu. Com `destino`, só o daquele número: dois casos em
// paralelo não podem ler (nem limpar) o envio um do outro.
func (p *provedor) listarEnviados(w http.ResponseWriter, r *http.Request) {
	destino := r.URL.Query().Get("destino")
	p.mu.Lock()
	defer p.mu.Unlock()
	enviados := make([]enviado, 0, len(p.enviados))
	for _, e := range p.enviados {
		if destino == "" || e.Destino == destino {
			enviados = append(enviados, e)
		}
	}
	responder(w, http.StatusOK, map[string]any{"data": enviados, "meta": map[string]int{"total": len(enviados)}})
}

func (p *provedor) limpar(w http.ResponseWriter, r *http.Request) {
	destino := r.URL.Query().Get("destino")
	p.mu.Lock()
	if destino == "" {
		p.enviados = []enviado{}
	} else {
		filtrados := make([]enviado, 0, len(p.enviados))
		for _, e := range p.enviados {
			if e.Destino != destino {
				filtrados = append(filtrados, e)
			}
		}
		p.enviados = filtrados
	}
	p.mu.Unlock()
	responder(w, http.StatusOK, map[string]int{"total": 0})
}

func responder(w http.ResponseWriter, status int, corpo any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(corpo); err != nil {
		log.Printf("provedor falso: escrever a resposta: %v", err)
	}
}
