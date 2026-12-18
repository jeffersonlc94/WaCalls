package waba

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestParseWebhookToleratesUnexpectedTypes(t *testing.T) {
	const body = `{"entry":[{"changes":[{"field":"calls","value":{"metadata":{"phone_number_id":"PNID"},
		"calls":[{"id":"wacid.1","event":"terminate","status":["FAILED"],"timestamp":1671644824,"duration":"12"},
		         {"id":"wacid.2","event":"terminate","status":"COMPLETED"}],
		"messages":[{"from":"5511","type":"interactive","interactive":{"call_permission_reply":{"response":"accept","expiration_timestamp":1671644999}}}]}}]}]}`
	hook, skipped, err := ParseWebhook([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(skipped, "timestamp") {
		t.Errorf("ignored field not reported: %q", skipped)
	}
	v := hook.Entry[0].Changes[0].Value
	if len(v.Calls) != 2 || v.Calls[0].Status != "FAILED" || v.Calls[0].Event != "terminate" || v.Calls[1].ID != "wacid.2" || v.Calls[1].Status != "COMPLETED" {
		t.Errorf("calls: %+v", v.Calls)
	}
	if r := v.Messages[0].Interactive.CallPermissionReply; r.Response != "accept" || r.ExpirationTimestamp != "1671644999" {
		t.Errorf("permission reply: %+v", r)
	}
	for _, bad := range []string{"", "{", "[]", `"x"`} {
		if _, _, err := ParseWebhook([]byte(bad)); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestGetWebhookRoutePrecedence(t *testing.T) {
	for body, want := range map[string]WebhookRoute{
		`{"phone_number":"https://p","whatsapp_business_account":"https://w","application":"https://a"}`: {"phone_number", "https://p"},
		`{"whatsapp_business_account":"https://w","application":"https://a"}`:                            {"waba", "https://w"},
		`{"phone_number":"","application":"https://a"}`:                                                  {"app", "https://a"},
		`{}`: {"app", ""},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !strings.HasSuffix(r.URL.Path, "/PNID") || r.URL.Query().Get("fields") != "webhook_configuration" {
				w.WriteHeader(404)
				return
			}
			_, _ = w.Write([]byte(`{"id":"PNID","webhook_configuration":` + body + `}`))
		}))
		c := NewClient("PNID", "TOKEN", "v24.0")
		c.BaseURL = srv.URL
		got, err := c.GetWebhookRoute(context.Background())
		srv.Close()
		if err != nil || got != want {
			t.Errorf("%s: got %+v, %v", body, got, err)
		}
	}
}
