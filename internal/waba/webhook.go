package waba

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
)

// Webhook is the envelope Meta POSTs to the webhook URL.
type Webhook struct {
	Object string  `json:"object"`
	Entry  []Entry `json:"entry"`
}

// Entry is one WhatsApp Business Account entry.
type Entry struct {
	ID      string   `json:"id"`
	Changes []Change `json:"changes"`
}

// Change is one field change ("calls", "messages", ...).
type Change struct {
	Field string `json:"field"`
	Value Value  `json:"value"`
}

// Value carries the calls, statuses and messages of a change.
type Value struct {
	MessagingProduct string `json:"messaging_product"`
	Metadata         struct {
		DisplayPhoneNumber string `json:"display_phone_number"`
		PhoneNumberID      string `json:"phone_number_id"`
	} `json:"metadata"`
	Contacts []Contact      `json:"contacts"`
	Calls    []CallEvent    `json:"calls"`
	Statuses []StatusEvent  `json:"statuses"`
	Messages []MessageEvent `json:"messages"`
	Errors   []EventError   `json:"errors"`
}

// Contact is the user profile attached to a webhook.
type Contact struct {
	WaID    string `json:"wa_id"`
	Profile struct {
		Name string `json:"name"`
	} `json:"profile"`
}

// CallEvent is one entry of value.calls.
type CallEvent struct {
	ID                    string       `json:"id"`
	To                    string       `json:"to"`
	From                  string       `json:"from"`
	Event                 string       `json:"event"` // connect | terminate | ...
	Timestamp             string       `json:"timestamp"`
	Direction             string       `json:"direction"` // USER_INITIATED | BUSINESS_INITIATED
	Status                string       `json:"status"`    // COMPLETED | FAILED (terminate)
	StartTime             string       `json:"start_time"`
	EndTime               string       `json:"end_time"`
	Duration              int          `json:"duration"`
	BizOpaqueCallbackData string       `json:"biz_opaque_callback_data"`
	Session               *Session     `json:"session"`
	Errors                []EventError `json:"errors"`
}

// StatusEvent is one entry of value.statuses (business-initiated calls).
type StatusEvent struct {
	ID                    string `json:"id"`
	Timestamp             string `json:"timestamp"`
	Type                  string `json:"type"`   // "call"
	Status                string `json:"status"` // RINGING | ACCEPTED | REJECTED
	RecipientID           string `json:"recipient_id"`
	BizOpaqueCallbackData string `json:"biz_opaque_callback_data"`
}

// MessageEvent is the subset of value.messages WaCalls reads: call permission replies.
type MessageEvent struct {
	ID          string `json:"id"`
	From        string `json:"from"`
	Type        string `json:"type"`
	Interactive *struct {
		Type                string `json:"type"`
		CallPermissionReply *struct {
			Response            string `json:"response"`
			IsPermanent         bool   `json:"is_permanent"`
			ExpirationTimestamp string `json:"expiration_timestamp"`
			ResponseSource      string `json:"response_source"`
		} `json:"call_permission_reply"`
	} `json:"interactive"`
}

// EventError is a webhook-level error.
type EventError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Title   string `json:"title"`
}

// ParseWebhook decodes a webhook body.
func ParseWebhook(body []byte) (*Webhook, error) {
	var w Webhook
	if err := json.Unmarshal(body, &w); err != nil {
		return nil, err
	}
	return &w, nil
}

// PhoneNumberIDs lists every phone_number_id the webhook refers to.
func (w *Webhook) PhoneNumberIDs() []string {
	seen := map[string]bool{}
	var out []string
	for _, e := range w.Entry {
		for _, c := range e.Changes {
			id := c.Value.Metadata.PhoneNumberID
			if id != "" && !seen[id] {
				seen[id] = true
				out = append(out, id)
			}
		}
	}
	return out
}

// VerifySignature checks X-Hub-Signature-256 ("sha256=<hex>") against the app secret.
func VerifySignature(appSecret string, body []byte, header string) bool {
	if appSecret == "" || header == "" {
		return false
	}
	sig, ok := strings.CutPrefix(header, "sha256=")
	if !ok {
		return false
	}
	want, err := hex.DecodeString(sig)
	if err != nil {
		return false
	}
	mac := hmac.New(sha256.New, []byte(appSecret))
	mac.Write(body)
	return hmac.Equal(mac.Sum(nil), want)
}
