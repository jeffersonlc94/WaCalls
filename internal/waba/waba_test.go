package waba

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestVerifySignature(t *testing.T) {
	body := []byte(`{"object":"whatsapp_business_account"}`)
	mac := hmac.New(sha256.New, []byte("secret"))
	mac.Write(body)
	good := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	if !VerifySignature("secret", body, good) {
		t.Fatal("valid signature rejected")
	}
	if VerifySignature("other", body, good) {
		t.Fatal("wrong secret accepted")
	}
	if VerifySignature("secret", body, "sha1=abc") || VerifySignature("", body, good) {
		t.Fatal("malformed accepted")
	}
}

const connectWebhook = `{
  "object": "whatsapp_business_account",
  "entry": [{
    "id": "WABA_ID",
    "changes": [{
      "field": "calls",
      "value": {
        "messaging_product": "whatsapp",
        "metadata": {"display_phone_number": "15550001111", "phone_number_id": "PNID"},
        "contacts": [{"profile": {"name": "Ana"}, "wa_id": "5511999990000"}],
        "calls": [{
          "id": "wacid.ABC", "to": "15550001111", "from": "5511999990000",
          "event": "connect", "timestamp": "1700000000", "direction": "USER_INITIATED",
          "session": {"sdp_type": "offer", "sdp": "v=0..."}
        }]
      }
    }]
  }]
}`

func TestParseWebhook(t *testing.T) {
	w, _, err := ParseWebhook([]byte(connectWebhook))
	if err != nil {
		t.Fatal(err)
	}
	if ids := w.PhoneNumberIDs(); len(ids) != 1 || ids[0] != "PNID" {
		t.Fatalf("phone ids = %v", ids)
	}
	c := w.Entry[0].Changes[0].Value.Calls[0]
	if c.Event != "connect" || c.ID != "wacid.ABC" || c.Session == nil || c.Session.SDPType != "offer" {
		t.Fatalf("bad call event: %+v", c)
	}
}

func TestClientActions(t *testing.T) {
	var got []CallRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer TOKEN" {
			t.Errorf("missing bearer")
		}
		if !strings.HasSuffix(r.URL.Path, "/v99.0/PNID/calls") {
			t.Errorf("path = %s", r.URL.Path)
		}
		b, _ := io.ReadAll(r.Body)
		var req CallRequest
		_ = json.Unmarshal(b, &req)
		got = append(got, req)
		switch req.Action {
		case ActionConnect:
			if req.To == "5511" && req.Session.SDPType == "offer" {
				_, _ = w.Write([]byte(`{"messaging_product":"whatsapp","calls":[{"id":"wacid.NEW"}]}`))
				return
			}
			w.WriteHeader(400)
			_, _ = w.Write([]byte(`{"error":{"message":"No permission","code":138006}}`))
		default:
			_, _ = w.Write([]byte(`{"messaging_product":"whatsapp","success":true}`))
		}
	}))
	defer srv.Close()

	c := NewClient("PNID", "TOKEN", "v99.0")
	c.BaseURL = srv.URL
	ctx := context.Background()

	id, err := c.Connect(ctx, "5511", "v=0", "")
	if err != nil || id != "wacid.NEW" {
		t.Fatalf("connect = %q, %v", id, err)
	}
	_, err = c.Connect(ctx, "999", "v=0", "")
	var ae *APIError
	if !errors.As(err, &ae) || ae.Code != ErrCodeNoCallPermission || ae.Hint() == "" {
		t.Fatalf("expected permission error, got %v", err)
	}
	if err := c.PreAccept(ctx, "wacid.X", "ans"); err != nil {
		t.Fatal(err)
	}
	if err := c.Accept(ctx, "wacid.X", "ans", ""); err != nil {
		t.Fatal(err)
	}
	if err := c.Terminate(ctx, "wacid.X"); err != nil {
		t.Fatal(err)
	}
	last := got[len(got)-1]
	if last.Action != ActionTerminate || last.CallID != "wacid.X" || last.MessagingProduct != "whatsapp" {
		t.Fatalf("bad terminate body: %+v", last)
	}
	if got[2].Session == nil || got[2].Session.SDPType != "answer" {
		t.Fatalf("pre_accept must send an answer sdp: %+v", got[2])
	}
}

// TestRelayNegotiation runs a full offer/answer between a fake "Meta" peer and
// the relay's Meta leg, and checks the answer is a complete Opus SDP.
func TestRelayNegotiation(t *testing.T) {
	metaSide, err := NewRelay(RelayConfig{}, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	defer metaSide.Close()
	offer, err := metaSide.CreateMetaOffer()
	if err != nil {
		t.Fatal(err)
	}
	r, err := NewRelay(RelayConfig{}, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	answer, err := r.AnswerMetaOffer(offer)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"opus/48000/2", "a=fingerprint:", "a=candidate:"} {
		if !strings.Contains(answer, want) {
			t.Fatalf("answer missing %q:\n%s", want, answer)
		}
	}
	if err := metaSide.ApplyMetaAnswer(answer); err != nil {
		t.Fatal(err)
	}
}
