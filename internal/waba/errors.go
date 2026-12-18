package waba

import (
	"fmt"
	"strings"
)

const (
	hintPermission = "O token deste número não tem permissão para esta ação. Gere um novo token com as permissões whatsapp_business_messaging e whatsapp_business_management, com acesso total à conta do WhatsApp, e cole na aba Conexão."
	hintToken      = "O token de acesso venceu ou não é válido. Gere um novo token na Meta e cole na aba Conexão."
	hintBusy       = "Muitas solicitações em pouco tempo. Aguarde alguns minutos e tente de novo."
	hintRestricted = "A conta do WhatsApp deste número está restrita ou bloqueada pela Meta. Veja o motivo no Gerenciador do WhatsApp."
	hintPayment    = "Há um problema com a forma de pagamento da conta do WhatsApp. Confira o pagamento no Gerenciador de Negócios da Meta."
	hintRegister   = "Este número ainda não está registrado na API oficial. Registre o número na Meta e tente de novo."
	hintDropped    = "A ligação caiu por falha de conexão. Tente de novo."
)

// hints explains, to who uses the panel, the codes documented by Meta at
// cloud-api/support/error-codes and cloud-api/calling/troubleshooting.
var hints = map[int]string{
	0:   hintToken,
	190: hintToken,

	3:      hintPermission,
	10:     hintPermission,
	131005: hintPermission,

	4:      hintBusy,
	613:    hintBusy,
	80007:  hintBusy,
	130429: hintBusy,
	138005: hintBusy,

	368:    hintRestricted,
	131031: hintRestricted,

	131042: hintPayment,
	131044: hintPayment,

	131045: hintRegister,
	133010: hintRegister,

	100:    "A Meta não aceitou os dados enviados. Confira o ID do número, o ID da conta (WABA) e o telefone digitado.",
	131008: "Faltou uma informação obrigatória. Confira os dados e tente de novo.",
	131009: "Algum dado enviado não é válido. Confira o telefone digitado, com DDI e DDD.",
	130497: "A conta do WhatsApp não pode falar com clientes desse país.",
	131000: "A Meta teve uma falha ao processar o pedido. Tente de novo em alguns minutos.",
	131016: "O serviço da Meta está fora do ar no momento. Tente de novo em alguns minutos.",
	131026: "Não foi possível entregar ao cliente. O número pode não ter WhatsApp ou usar uma versão antiga do aplicativo.",
	131030: "Este telefone não está na lista de destinatários do número de teste. Adicione-o em WhatsApp, Configuração da API, na Meta.",
	131037: "O nome de exibição deste número ainda não foi aprovado pela Meta.",
	131047: "Já passaram mais de 24 horas desde a última mensagem do cliente. Ele precisa mandar uma mensagem antes de receber o pedido.",
	131048: "A Meta limitou os envios deste número porque muitas mensagens foram bloqueadas ou marcadas como spam.",
	131056: "Muitas mensagens para este mesmo cliente em pouco tempo. Aguarde um pouco e tente de novo.",
	131057: "A conta do WhatsApp está em manutenção na Meta. Tente de novo mais tarde.",

	138000:                  "As ligações estão desativadas neste número. Ative na aba Ligações.",
	138001:                  "Não é possível ligar para este cliente. O número pode não ter WhatsApp ou usar uma versão antiga do aplicativo.",
	138002:                  "Este número já atingiu o limite de ligações ao mesmo tempo. Aguarde uma terminar.",
	138003:                  "Já existe uma ligação em andamento com este cliente.",
	138004:                  "Não foi possível conectar a ligação. Tente de novo.",
	ErrCodeNoCallPermission: "Este cliente ainda não deu permissão de ligação. Envie o pedido na aba Permissão de ligação.",
	138007:                  "A ligação demorou demais para conectar. Tente de novo.",
	138009:                  "Você já enviou o máximo de pedidos de permissão para este cliente. Aguarde antes de pedir de novo.",
	138012:                  "Limite de ligações para este cliente nas últimas 24 horas atingido. Tente mais tarde.",
	138013:                  "A Meta não permite que este número faça ligações para clientes. Ele ainda pode receber.",
	138014:                  "A Meta suspendeu por um tempo as ligações deste número por baixa qualidade.",
	138015:                  "Ainda não é possível ativar ligações neste número. A Meta exige um limite de mensagens de 2.000 ou mais.",
	ErrCodeAlreadyPermitted: "Este cliente já deu permissão de ligação. Pode ligar direto pelo discador.",
	138018:                  "Falta configurar o webhook de ligações. Na Meta, assine o campo calls no app e inscreva o app na conta do WhatsApp.",
	138019:                  hintDropped,
	138020:                  hintDropped,
	138021:                  hintDropped,
	138022:                  hintDropped,
	138023:                  hintDropped,
	ErrCodeCallLimit:        "Este número atingiu o limite de ligações das últimas 24 horas. Tente mais tarde.",
	ErrCodeNotEligible:      "A Meta não permite que este número faça ligações para clientes.",
}

// Hint explains the error in plain Portuguese and says what to do. Unknown codes get a generic text.
func (e *APIError) Hint() string {
	if strings.Contains(e.Message+e.ErrorData.Details, "SIP enabled") {
		return "Este número está conectado a outro provedor por SIP. Veja qual é e desative na aba Ligações."
	}
	if h, ok := hints[e.Code]; ok && (e.Code != 0 || e.Type != "") {
		return h
	}
	if e.Code >= 200 && e.Code <= 299 {
		return hintPermission
	}
	return "A Meta recusou esta ação. Tente de novo e, se continuar, informe o código do erro ao suporte."
}

// Explain is Hint followed by the code, for texts that have no separate place for it.
func (e *APIError) Explain() string {
	return fmt.Sprintf("%s (erro %d)", e.Hint(), e.Code)
}
