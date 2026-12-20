package pilot

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"

	"github.com/rafabene/avantpro-prospecta/apps/api/internal/whatsapp"
)

// A entrega do provedor é assinada no cabeçalho abaixo, e a chave de dedupe vem em
// `Idempotency-Key` — que a Meta **não** põe no envelope, só no cabeçalho (ADR-017, regra 1).
const (
	cabecalhoAssinatura = "x-pilot-status-signature"
	cabecalhoEntrega    = "Idempotency-Key"
)

// Receber valida a entrega do provedor: confere a assinatura sobre o **corpo cru** e devolve o
// corpo para o domínio interpretar.
//
// Não há janela de tempo a conferir: a assinatura cobre só o corpo, e o provedor não manda
// cabeçalho de tempo — a defesa contra repetição é a dedupe pela chave da entrega, e o atraso
// possível é o do retry dele (8 tentativas em cerca de 67 minutos).
func (p *Pilot) Receber(ctx context.Context, cabecalho http.Header, corpo []byte) (whatsapp.Evento, error) {
	// Assinatura primeiro: entrega que não é do provedor não merece nem o relógio.
	if !p.assinaturaConfere(cabecalho.Get(cabecalhoAssinatura), corpo) {
		return whatsapp.Evento{}, whatsapp.ErrAssinaturaInvalida
	}

	evento, err := p.interpretar(corpo, p.cfg.Agora())
	if err != nil {
		return whatsapp.Evento{}, err
	}
	// A chave da entrega é o que a ingestão usa para deduplicar: o provedor manda no cabeçalho, e
	// não no envelope (ADR-017, regra 1).
	evento.Chave = cabecalho.Get(cabecalhoEntrega)
	return evento, nil
}

// assinaturaConfere compara, em tempo constante, o HMAC-SHA256 do corpo **como ele chegou**.
//
// O corpo não pode ser JSON reescrito: `json.Marshal` do mesmo objeto produz outros bytes
// (ordem de chave, escape, espaço), e a assinatura não bate. Por isso o recebedor trabalha com
// `[]byte`, e não com uma struct já decodificada.
func (p *Pilot) assinaturaConfere(assinatura string, corpo []byte) bool {
	// Sem segredo não há assinatura a conferir, e aceitar seria pior que recusar.
	if len(p.cfg.WebhookSecrets) == 0 {
		return false
	}

	// Um segredo por webhook, e os dois entregam na **mesma** rota: a assinatura confere se bater
	// com qualquer um deles. Todos são comparados mesmo depois de um acerto — assim o tempo da
	// resposta não conta quantos segredos existem, nem qual deles bateu.
	confere := false
	for _, segredo := range p.cfg.WebhookSecrets {
		mac := hmac.New(sha256.New, []byte(segredo))
		mac.Write(corpo)
		// `hmac.Equal` compara em tempo constante e já devolve falso para tamanhos diferentes.
		if hmac.Equal([]byte(hex.EncodeToString(mac.Sum(nil))), []byte(assinatura)) {
			confere = true
		}
	}
	return confere
}
