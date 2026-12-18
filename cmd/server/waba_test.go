package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"wacalls/internal/waba"
)

type fakeGraph struct {
	mu      sync.Mutex
	actions []waba.CallRequest
}

func (f *fakeGraph) handler(t *testing.T) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/oauth/access_token") {
			if r.URL.Query().Get("client_secret") == "PROVIDERSECRET" && r.URL.Query().Get("code") == "CODE" {
				_, _ = w.Write([]byte(`{"access_token":"TOKEN","token_type":"bearer"}`))
				return
			}
			w.WriteHeader(400)
			_, _ = w.Write([]byte(`{"error":{"message":"bad code","code":100}}`))
			return
		}
		if strings.HasSuffix(r.URL.Path, "/WABA1/subscribed_apps") {
			f.mu.Lock()
			f.actions = append(f.actions, waba.CallRequest{Action: "subscribed_apps"})
			f.mu.Unlock()
			_, _ = w.Write([]byte(`{"success":true}`))
			return
		}
		if r.Header.Get("Authorization") != "Bearer TOKEN" {
			w.WriteHeader(401)
			_, _ = w.Write([]byte(`{"error":{"message":"bad token","code":190}}`))
			return
		}
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/PNID") {
			_, _ = w.Write([]byte(`{"id":"PNID","display_phone_number":"+1 555 000 1111","verified_name":"Acme"}`))
			return
		}
		if strings.HasSuffix(r.URL.Path, "/PNID/calls") {
			b, _ := io.ReadAll(r.Body)
			var req waba.CallRequest
			_ = json.Unmarshal(b, &req)
			f.mu.Lock()
			f.actions = append(f.actions, req)
			f.mu.Unlock()
			_, _ = w.Write([]byte(`{"messaging_product":"whatsapp","success":true}`))
			return
		}
		w.WriteHeader(404)
	})
}

func (f *fakeGraph) waitAction(t *testing.T, action string) waba.CallRequest {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		f.mu.Lock()
		for _, a := range f.actions {
			if a.Action == action {
				f.mu.Unlock()
				return a
			}
		}
		f.mu.Unlock()
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("graph action %q never sent", action)
	return waba.CallRequest{}
}

func newWabaTestServer(t *testing.T, graphURL string) *server {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	db, err := sql.Open("sqlite", "file:"+filepath.Join(t.TempDir(), "waba.db")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	store, err := newWabaStore(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	broker := NewBroker()
	wm := newWabaManager(ctx, broker, store, slog.Default(), 0, waba.RelayConfig{})
	wm.graphBaseURL = graphURL
	t.Cleanup(wm.shutdownAll)
	return &server{broker: broker, waba: wm, log: slog.Default()}
}

func sign(secret string, body []byte) string {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write(body)
	return "sha256=" + hex.EncodeToString(m.Sum(nil))
}

func callsWebhook(event map[string]any) []byte {
	b, _ := json.Marshal(map[string]any{
		"object": "whatsapp_business_account",
		"entry": []any{map[string]any{"id": "WABA", "changes": []any{map[string]any{
			"field": "calls",
			"value": map[string]any{
				"messaging_product": "whatsapp",
				"metadata":          map[string]any{"display_phone_number": "15550001111", "phone_number_id": "PNID"},
				"calls":             []any{event},
			},
		}}}},
	})
	return b
}

func TestWabaIncomingCallFlow(t *testing.T) {
	fg := &fakeGraph{}
	graph := httptest.NewServer(fg.handler(t))
	defer graph.Close()

	s := newWabaTestServer(t, graph.URL)
	mux := http.NewServeMux()
	s.wabaRoutes(mux)
	mux.HandleFunc("POST /api/sessions/{sid}/calls/{id}/accept", s.handleAccept)
	mux.HandleFunc("DELETE /api/sessions/{sid}/calls/{id}", s.handleEndCall)
	api := httptest.NewServer(mux)
	defer api.Close()

	ws, err := s.waba.Create(context.Background(), wabaConfig{
		Name: "Test", PhoneNumberID: "PNID", AccessToken: "TOKEN", AppSecret: "APPSECRET", VerifyToken: "VT",
	})
	if err != nil {
		t.Fatal(err)
	}
	if ws.info().State != "open" || ws.info().JID != "15550001111@s.whatsapp.net" {
		t.Fatalf("unexpected info %+v", ws.info())
	}

	// Webhook verification handshake.
	resp, err := http.Get(api.URL + "/webhook/waba?hub.mode=subscribe&hub.verify_token=VT&hub.challenge=42")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || string(body) != "42" {
		t.Fatalf("verify: %d %q", resp.StatusCode, body)
	}

	// A WhatsApp user calls: the "user" offer is produced by a real pion peer.
	user, err := waba.NewRelay(waba.RelayConfig{}, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	defer user.Close()
	offer, err := user.CreateMetaOffer()
	if err != nil {
		t.Fatal(err)
	}
	payload := callsWebhook(map[string]any{
		"id": "wacid.1", "from": "5511999990000", "to": "15550001111", "event": "connect",
		"direction": "USER_INITIATED", "session": map[string]any{"sdp_type": "offer", "sdp": offer},
	})

	// Unsigned payload is refused because an app secret is set.
	resp, _ = http.Post(api.URL+"/webhook/waba", "application/json", bytes.NewReader(payload))
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unsigned webhook status = %d", resp.StatusCode)
	}

	req, _ := http.NewRequest(http.MethodPost, api.URL+"/webhook/waba", bytes.NewReader(payload))
	req.Header.Set("X-Hub-Signature-256", sign("APPSECRET", payload))
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("signed webhook status = %d", resp.StatusCode)
	}

	pre := fg.waitAction(t, waba.ActionPreAccept)
	if pre.CallID != "wacid.1" || pre.Session == nil || !strings.Contains(pre.Session.SDP, "opus/48000/2") {
		t.Fatalf("bad pre_accept: %+v", pre)
	}
	// The call is published right after Meta answers pre_accept.
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if _, ok := s.broker.getCall("wacid.1"); ok {
			break
		}
	}
	if rec, ok := s.broker.getCall("wacid.1"); !ok || rec.Status != StatusRinging || rec.Peer != "5511999990000@s.whatsapp.net" {
		t.Fatalf("call not ringing: %+v", rec)
	}

	// Operator accepts from the browser.
	req, _ = http.NewRequest(http.MethodPost, api.URL+"/api/sessions/"+ws.id()+"/calls/wacid.1/accept", nil)
	req.Header.Set("X-Client-Id", "op1")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("accept status = %d", resp.StatusCode)
	}
	acc := fg.waitAction(t, waba.ActionAccept)
	if acc.Session == nil || acc.Session.SDP != pre.Session.SDP {
		t.Fatal("accept SDP must equal the pre_accept SDP")
	}
	if rec, _ := s.broker.getCall("wacid.1"); rec == nil || rec.Status != StatusConnected || rec.Owner == nil || *rec.Owner != "op1" {
		t.Fatalf("call not connected/owned: %+v", rec)
	}

	// The user hangs up: forwarded by another system with the token.
	term := callsWebhook(map[string]any{
		"id": "wacid.1", "from": "5511999990000", "to": "15550001111", "event": "terminate",
		"status": "COMPLETED", "duration": 12,
	})
	req, _ = http.NewRequest(http.MethodPost, api.URL+"/webhook/waba/"+ws.id(), bytes.NewReader(term))
	req.Header.Set("X-WaCalls-Token", "VT")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("forwarded webhook status = %d", resp.StatusCode)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, ok := s.broker.getCall("wacid.1"); !ok {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	rows := s.broker.historyRows(ws.id(), 10)
	if len(rows) != 1 || rows[0].EndReason != "completed" {
		t.Fatalf("history = %+v", rows)
	}
	if _, ok := ws.getCall("wacid.1"); ok {
		t.Fatal("call still registered after terminate")
	}
}

func TestWabaCreateRejectsBadToken(t *testing.T) {
	fg := &fakeGraph{}
	graph := httptest.NewServer(fg.handler(t))
	defer graph.Close()
	s := newWabaTestServer(t, graph.URL)
	if _, err := s.waba.Create(context.Background(), wabaConfig{PhoneNumberID: "PNID", AccessToken: "WRONG"}); err == nil {
		t.Fatal("expected token validation error")
	}
	if len(s.waba.infos()) != 0 {
		t.Fatal("session must not be saved on failed validation")
	}
}

func TestWabaTechProviderFlow(t *testing.T) {
	fg := &fakeGraph{}
	graph := httptest.NewServer(fg.handler(t))
	defer graph.Close()
	s := newWabaTestServer(t, graph.URL)

	var forwarded sync.WaitGroup
	forwarded.Add(1)
	var fwdSig string
	platform := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fwdSig = r.Header.Get("X-Hub-Signature-256")
		forwarded.Done()
	}))
	defer platform.Close()

	if _, err := s.waba.SetApp(context.Background(), wabaApp{
		AppID: "APP", AppSecret: "PROVIDERSECRET", VerifyToken: "APPVT", ForwardURL: platform.URL,
	}); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	s.wabaRoutes(mux)
	api := httptest.NewServer(mux)
	defer api.Close()

	// Embedded Signup completes in the browser; the backend exchanges the code.
	b, _ := json.Marshal(map[string]string{"code": "CODE", "waba_id": "WABA1", "phone_number_id": "PNID", "name": "Cliente A"})
	resp, err := http.Post(api.URL+"/api/waba/embedded-signup", "application/json", bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		ID     string         `json:"id"`
		Config map[string]any `json:"config"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&out)
	resp.Body.Close()
	if resp.StatusCode != 200 || out.ID == "" || out.Config["app_mode"] != "provider" {
		t.Fatalf("embedded signup: %d %+v", resp.StatusCode, out)
	}
	fg.waitAction(t, "subscribed_apps")

	// The app-level verify token works on the shared URL.
	resp, _ = http.Get(api.URL + "/webhook/waba?hub.mode=subscribe&hub.verify_token=APPVT&hub.challenge=7")
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("app verify token refused: %d", resp.StatusCode)
	}

	// A webhook signed with the provider app secret reaches the client's session
	// and is relayed, signature intact, to the provider platform.
	payload := callsWebhook(map[string]any{
		"id": "wacid.T", "from": "5511988887777", "event": "terminate", "status": "FAILED",
	})
	req, _ := http.NewRequest(http.MethodPost, api.URL+"/webhook/waba", bytes.NewReader(payload))
	sig := sign("PROVIDERSECRET", payload)
	req.Header.Set("X-Hub-Signature-256", sig)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("provider-signed webhook: %d", resp.StatusCode)
	}
	forwarded.Wait()
	if fwdSig != sig {
		t.Fatal("forwarded webhook lost its signature")
	}

	// Wrong signature is refused.
	req, _ = http.NewRequest(http.MethodPost, api.URL+"/webhook/waba", bytes.NewReader(payload))
	req.Header.Set("X-Hub-Signature-256", sign("OTHER", payload))
	resp, _ = http.DefaultClient.Do(req)
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("bad signature status = %d", resp.StatusCode)
	}
}

// A broken Graph version or an unreachable Graph API must not echo the app secret.
func TestWabaEmbeddedSignupDoesNotLeakAppSecret(t *testing.T) {
	down := httptest.NewServer(http.NotFoundHandler())
	downURL := down.URL
	down.Close()
	s := newWabaTestServer(t, downURL)
	if _, err := s.waba.SetApp(context.Background(), wabaApp{AppID: "APP", AppSecret: "PROVIDERSECRET"}); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	s.wabaRoutes(mux)
	api := httptest.NewServer(mux)
	defer api.Close()

	call := func(method, path, body string) (int, string) {
		t.Helper()
		req, _ := http.NewRequest(method, api.URL+path, strings.NewReader(body))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}

	if code, body := call(http.MethodPut, "/api/waba/app", `{"app_id":"APP","graph_version":"%zz"}`); code != http.StatusBadRequest {
		t.Fatalf("invalid graph version accepted: %d %s", code, body)
	}
	if v := s.waba.App().GraphVersion; v != waba.DefaultGraphVersion {
		t.Fatalf("invalid graph version stored: %q", v)
	}
	code, body := call(http.MethodPost, "/api/waba/embedded-signup", `{"code":"CODE","phone_number_id":"PNID"}`)
	if code != http.StatusBadGateway || strings.Contains(body, "PROVIDERSECRET") {
		t.Fatalf("unexpected answer or leaked secret: %d %s", code, body)
	}
}

// The panel shows which SIP provider holds the number and can disconnect it.
func TestWabaSIPShowAndDisable(t *testing.T) {
	var mu sync.Mutex
	status, posted := "ENABLED", ""
	graph := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case strings.HasSuffix(r.URL.Path, "/PNID/settings") && r.Method == http.MethodPost:
			b, _ := io.ReadAll(r.Body)
			posted, status = string(b), "DISABLED"
			_, _ = w.Write([]byte(`{"success":true}`))
		case strings.HasSuffix(r.URL.Path, "/PNID/settings"):
			_, _ = w.Write([]byte(`{"calling":{"status":"ENABLED","srtp_key_exchange_protocol":"SDES","sip":{"status":"` + status + `","servers":[{"app_id":123456789012345,"hostname":"sip.example.com","port":5062,"sip_user_password":"HIDDEN"}]}}}`))
		case strings.HasSuffix(r.URL.Path, "/PNID/calls"):
			w.WriteHeader(400)
			_, _ = w.Write([]byte(`{"error":{"message":"Method not allowed: Graph API calls are not allowed for SIP enabled numbers","code":131055}}`))
		default:
			_, _ = w.Write([]byte(`{"id":"PNID","display_phone_number":"+1 555 000 1111","verified_name":"Acme"}`))
		}
	}))
	defer graph.Close()
	s := newWabaTestServer(t, graph.URL)
	ws, err := s.waba.Create(context.Background(), wabaConfig{Name: "A", PhoneNumberID: "PNID", AccessToken: "TOKEN"})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	s.wabaRoutes(mux)
	api := httptest.NewServer(mux)
	defer api.Close()

	call := func(method, path string) string {
		t.Helper()
		req, _ := http.NewRequest(method, api.URL+"/api/waba/sessions/"+ws.id()+path, nil)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s %s: %d %s", method, path, resp.StatusCode, b)
		}
		return string(b)
	}

	got := call(http.MethodGet, "/sip")
	if !strings.Contains(got, `"ENABLED"`) || !strings.Contains(got, "sip.example.com") || !strings.Contains(got, "123456789012345") || !strings.Contains(got, `"key_exchange":"SDES"`) || strings.Contains(got, "HIDDEN") {
		t.Fatalf("sip: %s", got)
	}
	if posted != "" {
		t.Fatalf("reading SIP changed the settings: %s", posted)
	}
	if got = call(http.MethodPost, "/sip/disable"); !strings.Contains(got, `"DISABLED"`) {
		t.Fatalf("disable: %s", got)
	}
	if posted != `{"calling":{"sip":{"status":"DISABLED"},"srtp_key_exchange_protocol":"DTLS"}}` {
		t.Fatalf("unexpected settings body: %s", posted)
	}
	hint := (&waba.APIError{Code: 131055, Message: "Graph API calls are not allowed for SIP enabled numbers"}).Hint()
	if !strings.Contains(hint, "SIP") {
		t.Fatalf("no hint for SIP enabled numbers: %q", hint)
	}
}

// Asking a user who already allowed calls is reported as a notice, other refusals as errors.
func TestWabaPermissionRequestAlreadyPermitted(t *testing.T) {
	for code, want := range map[string]struct {
		status int
		body   string
	}{
		"138017": {http.StatusOK, `"already_permitted":true`},
		"131047": {http.StatusBadGateway, `"error"`},
	} {
		graph := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/PNID/messages") {
				w.WriteHeader(400)
				_, _ = w.Write([]byte(`{"error":{"message":"refused","code":` + code + `}}`))
				return
			}
			_, _ = w.Write([]byte(`{"id":"PNID","display_phone_number":"+1 555 000 1111","verified_name":"Acme"}`))
		}))
		s := newWabaTestServer(t, graph.URL)
		ws, err := s.waba.Create(context.Background(), wabaConfig{Name: "A", PhoneNumberID: "PNID", AccessToken: "TOKEN"})
		if err != nil {
			t.Fatal(err)
		}
		mux := http.NewServeMux()
		s.wabaRoutes(mux)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/waba/sessions/"+ws.id()+"/permission-request", strings.NewReader(`{"phone":"5511999990000","body":"oi"}`)))
		graph.Close()
		if rec.Code != want.status || !strings.Contains(rec.Body.String(), want.body) {
			t.Errorf("code %s: got %d %s", code, rec.Code, rec.Body)
		}
	}
}

// The panel gets an explanation plus Meta's code; the raw text stays apart in details.
func TestWabaErrorsAreExplained(t *testing.T) {
	graph := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/PNID/messages") {
			w.WriteHeader(403)
			_, _ = w.Write([]byte(`{"error":{"message":"(#131005) Access denied","type":"OAuthException","code":131005}}`))
			return
		}
		_, _ = w.Write([]byte(`{"id":"PNID","display_phone_number":"+1 555 000 1111","verified_name":"Acme"}`))
	}))
	s := newWabaTestServer(t, graph.URL)
	ws, err := s.waba.Create(context.Background(), wabaConfig{Name: "A", PhoneNumberID: "PNID", AccessToken: "TOKEN"})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	s.wabaRoutes(mux)
	ask := func() (out struct {
		Error, Details string
		Code           int
	}) {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/waba/sessions/"+ws.id()+"/permission-request", strings.NewReader(`{"phone":"5511999990000"}`)))
		if rec.Code != http.StatusBadGateway {
			t.Errorf("status = %d", rec.Code)
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return out
	}
	if got := ask(); got.Code != 131005 || !strings.Contains(got.Error, "não tem permissão") || strings.Contains(got.Error, "Access denied") || !strings.Contains(got.Details, "Access denied") {
		t.Errorf("refused by Meta: %+v", got)
	}
	graph.Close()
	if got := ask(); !strings.Contains(got.Error, "falar com a Meta") || got.Details == "" {
		t.Errorf("Meta unreachable: %+v", got)
	}
}
