package waba

import (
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
