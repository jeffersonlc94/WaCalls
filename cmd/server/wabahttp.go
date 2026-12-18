package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"wacalls/internal/voip/core"
	"wacalls/internal/waba"
)

// wabaRoutes registers the Cloud API management routes and the Meta webhook.
func (s *server) wabaRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/waba/app", s.handleWabaAppGet)
	mux.HandleFunc("PUT /api/waba/app", s.handleWabaAppPut)
	mux.HandleFunc("POST /api/waba/embedded-signup", s.handleWabaEmbeddedSignup)
	mux.HandleFunc("POST /api/waba/sessions/{sid}/subscribe", s.handleWabaSubscribe)
	mux.HandleFunc("GET /api/waba/sessions/{sid}/webhook-route", s.handleWabaWebhookRoute)
	mux.HandleFunc("POST /api/waba/sessions/{sid}/webhook-override", s.handleWabaWebhookOverride)
	mux.HandleFunc("POST /api/waba/sessions", s.handleWabaCreate)
	mux.HandleFunc("GET /api/waba/sessions/{sid}", s.handleWabaGet)
	mux.HandleFunc("PUT /api/waba/sessions/{sid}", s.handleWabaUpdate)
	mux.HandleFunc("POST /api/waba/sessions/{sid}/validate", s.handleWabaValidate)
	mux.HandleFunc("GET /api/waba/sessions/{sid}/settings", s.handleWabaSettings)
	mux.HandleFunc("POST /api/waba/sessions/{sid}/calling", s.handleWabaCalling)
	mux.HandleFunc("GET /api/waba/sessions/{sid}/sip", s.handleWabaSIP)
	mux.HandleFunc("POST /api/waba/sessions/{sid}/sip/disable", s.handleWabaSIPDisable)
	mux.HandleFunc("GET /api/waba/sessions/{sid}/permission", s.handleWabaPermission)
	mux.HandleFunc("POST /api/waba/sessions/{sid}/permission-request", s.handleWabaPermissionRequest)

	// Meta webhook: one URL for every number (routed by phone_number_id) or one per session.
	mux.HandleFunc("GET /webhook/waba", s.handleWabaVerify)
	mux.HandleFunc("GET /webhook/waba/{sid}", s.handleWabaVerify)
	mux.HandleFunc("POST /webhook/waba", s.handleWabaWebhook)
	mux.HandleFunc("POST /webhook/waba/{sid}", s.handleWabaWebhook)
}

func (s *server) wabaByID(w http.ResponseWriter, sid string) *WabaSession {
	ws, ok := s.waba.Get(sid)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "no such waba session"})
		return nil
	}
	return ws
}

// writeGraphErr answers with an explanation for who uses the panel and logs what Meta said.
func (s *server) writeGraphErr(w http.ResponseWriter, r *http.Request, err error) {
	s.log.Warn("waba request refused", "method", r.Method, "path", r.URL.Path, "err", err)
	var ae *waba.APIError
	var ne net.Error
	switch {
	case errors.As(err, &ae):
		code := http.StatusBadGateway
		if ae.Code == waba.ErrCodeNoCallPermission {
			code = http.StatusForbidden
		}
		writeJSON(w, code, map[string]any{"error": ae.Hint(), "code": ae.Code, "details": ae.Error()})
	case errors.As(err, &ne):
		writeJSON(w, http.StatusBadGateway, map[string]string{
			"error": "Não foi possível falar com a Meta. Verifique a internet do servidor e tente de novo.", "details": err.Error(),
		})
	default:
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
	}
}

func mask(secret string) string {
	if secret == "" {
		return ""
	}
	if len(secret) <= 8 {
		return "••••"
	}
	return secret[:4] + "…" + secret[len(secret)-4:]
}

// publicConfig is what the UI sees: secrets are masked.
func (s *server) publicConfig(c wabaConfig) map[string]any {
	app := s.waba.App()
	verify, hasSecret := c.VerifyToken, c.AppSecret != ""
	if c.AppMode == appModeProvider {
		hasSecret = app.AppSecret != ""
	}
	return map[string]any{
		"app_mode": c.AppMode, "app_verify_token": app.VerifyToken, "public_url": app.PublicURL,
		"session_verify_token": verify,
		"id":                   c.ID, "name": c.Name, "phone_number_id": c.PhoneNumberID, "waba_id": c.WabaID,
		"access_token": mask(c.AccessToken), "app_secret": mask(c.AppSecret),
		"has_app_secret": hasSecret, "verify_token": c.VerifyToken,
		"graph_version": c.GraphVersion, "forward_url": c.ForwardURL, "display_phone": c.DisplayPhone,
		"webhook_path": "/webhook/waba/" + c.ID,
	}
}

func (s *server) handleWabaCreate(w http.ResponseWriter, r *http.Request) {
	var cfg wabaConfig
	if err := json.NewDecoder(r.Body).Decode(&cfg); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
		return
	}
	ws, err := s.waba.Create(r.Context(), cfg)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": ws.id(), "config": s.publicConfig(ws.config())})
}

func (s *server) handleWabaGet(w http.ResponseWriter, r *http.Request) {
	if ws := s.wabaByID(w, r.PathValue("sid")); ws != nil {
		writeJSON(w, http.StatusOK, map[string]any{"config": s.publicConfig(ws.config()), "info": ws.info()})
	}
}

func (s *server) handleWabaUpdate(w http.ResponseWriter, r *http.Request) {
	sid := r.PathValue("sid")
	var cfg wabaConfig
	if err := json.NewDecoder(r.Body).Decode(&cfg); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
		return
	}
	// Masked values coming back from the form mean "unchanged".
	if strings.Contains(cfg.AccessToken, "…") || strings.Contains(cfg.AccessToken, "••") {
		cfg.AccessToken = ""
	}
	if strings.Contains(cfg.AppSecret, "…") || strings.Contains(cfg.AppSecret, "••") {
		cfg.AppSecret = ""
	}
	if err := s.waba.Update(r.Context(), sid, cfg); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": explainGraphErr(err)})
		return
	}
	ws, _ := s.waba.Get(sid)
	writeJSON(w, http.StatusOK, map[string]any{"config": s.publicConfig(ws.config())})
}

func (s *server) handleWabaValidate(w http.ResponseWriter, r *http.Request) {
	if ws := s.wabaByID(w, r.PathValue("sid")); ws != nil {
		if err := ws.validate(r.Context()); err != nil {
			s.writeGraphErr(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"info": ws.info()})
	}
}

func (s *server) handleWabaSettings(w http.ResponseWriter, r *http.Request) {
	if ws := s.wabaByID(w, r.PathValue("sid")); ws != nil {
		ctx, cancel := context.WithTimeout(r.Context(), wabaGraphTimeout)
		defer cancel()
		out, err := ws.graph().GetSettings(ctx)
		if err != nil {
			s.writeGraphErr(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, out)
	}
}

func (s *server) handleWabaSIP(w http.ResponseWriter, r *http.Request) {
	ws := s.wabaByID(w, r.PathValue("sid"))
	if ws == nil {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), wabaGraphTimeout)
	defer cancel()
	sip, err := ws.graph().GetSIP(ctx)
	if err != nil {
		s.writeGraphErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sip": sip})
}

// handleWabaSIPDisable turns SIP off and answers with what Meta reports afterwards.
func (s *server) handleWabaSIPDisable(w http.ResponseWriter, r *http.Request) {
	ws := s.wabaByID(w, r.PathValue("sid"))
	if ws == nil {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), wabaGraphTimeout)
	defer cancel()
	if err := ws.graph().DisableSIP(ctx); err != nil {
		s.writeGraphErr(w, r, err)
		return
	}
	s.log.Info("waba SIP disabled", "session", ws.id())
	sip, err := ws.graph().GetSIP(ctx)
	if err != nil {
		s.writeGraphErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sip": sip})
}

func (s *server) handleWabaCalling(w http.ResponseWriter, r *http.Request) {
	ws := s.wabaByID(w, r.PathValue("sid"))
	if ws == nil {
		return
	}
	var body struct {
		Enabled              bool   `json:"enabled"`
		CallIconVisibility   string `json:"call_icon_visibility"`
		CallbackPermissionOn *bool  `json:"callback_permission"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	settings := waba.CallingSettings{Status: "DISABLED", CallIconVisibility: body.CallIconVisibility}
	if body.Enabled {
		settings.Status = "ENABLED"
	}
	if body.CallbackPermissionOn != nil {
		settings.CallbackPermissionStatus = "DISABLED"
		if *body.CallbackPermissionOn {
			settings.CallbackPermissionStatus = "ENABLED"
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), wabaGraphTimeout)
	defer cancel()
	if err := ws.graph().UpdateCallingSettings(ctx, settings); err != nil {
		s.writeGraphErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true, "status": settings.Status})
}

func (s *server) handleWabaPermission(w http.ResponseWriter, r *http.Request) {
	ws := s.wabaByID(w, r.PathValue("sid"))
	if ws == nil {
		return
	}
	phone := normalizePhone(r.URL.Query().Get("phone"))
	if phone == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "phone required"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), wabaGraphTimeout)
	defer cancel()
	out, err := ws.graph().GetCallPermission(ctx, phone)
	if err != nil {
		s.writeGraphErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *server) handleWabaPermissionRequest(w http.ResponseWriter, r *http.Request) {
	ws := s.wabaByID(w, r.PathValue("sid"))
	if ws == nil {
		return
	}
	var body struct {
		Phone string `json:"phone"`
		Body  string `json:"body"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	phone := normalizePhone(body.Phone)
	if phone == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "phone required"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), wabaGraphTimeout)
	defer cancel()
	id, err := ws.graph().SendCallPermissionRequest(ctx, phone, strings.TrimSpace(body.Body))
	// Not a failure: there is nothing to ask, the business can already call this user.
	var ae *waba.APIError
	if errors.As(err, &ae) && ae.Code == waba.ErrCodeAlreadyPermitted {
		writeJSON(w, http.StatusOK, map[string]any{"already_permitted": true})
		return
	}
	if err != nil {
		s.writeGraphErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"message_id": id})
}

// handleWabaVerify answers Meta's webhook subscription handshake.
func (s *server) handleWabaVerify(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	tok := q.Get("hub.verify_token")
	ok := false
	if sid := r.PathValue("sid"); sid != "" {
		if ws, found := s.waba.Get(sid); found && tok != "" && ws.config().VerifyToken == tok {
			ok = true
		}
	} else {
		ok = s.waba.hasVerifyToken(tok)
	}
	if q.Get("hub.mode") != "subscribe" || !ok {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	w.Header().Set("Content-Type", "text/plain")
	_, _ = w.Write([]byte(q.Get("hub.challenge")))
}

// webhookAuthorized accepts a payload signed by Meta (X-Hub-Signature-256 with
// the app secret) or forwarded by another system that holds the session's
// verify token (X-WaCalls-Token header or ?token=). Without an app secret the
// session trusts unsigned payloads (LAN / forwarder setups).
func webhookAuthorized(cfg wabaConfig, appSecret string, body []byte, r *http.Request) bool {
	if sig := r.Header.Get("X-Hub-Signature-256"); sig != "" && appSecret != "" {
		if waba.VerifySignature(appSecret, body, sig) {
			return true
		}
	}
	tok := r.Header.Get("X-WaCalls-Token")
	if tok == "" {
		tok = r.URL.Query().Get("token")
	}
	if tok != "" && tok == cfg.VerifyToken {
		return true
	}
	return appSecret == ""
}

func (s *server) handleWabaWebhook(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	if err != nil {
		http.Error(w, "bad body", http.StatusBadRequest)
		return
	}
	hook, skipped, err := waba.ParseWebhook(body)
	if err != nil {
		s.log.Warn("waba webhook refused: invalid json", "err", err)
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}

	var targets []*WabaSession
	if sid := r.PathValue("sid"); sid != "" {
		ws, ok := s.waba.Get(sid)
		if !ok {
			http.Error(w, "no such session", http.StatusNotFound)
			return
		}
		targets = append(targets, ws)
	} else {
		for _, pid := range hook.PhoneNumberIDs() {
			if ws, ok := s.waba.byPhoneNumberID(pid); ok {
				targets = append(targets, ws)
			}
		}
	}

	authorized := make([]*WabaSession, 0, len(targets))
	for _, ws := range targets {
		if webhookAuthorized(ws.config(), s.waba.appSecretFor(ws.config()), body, r) {
			authorized = append(authorized, ws)
		} else {
			s.log.Warn("waba webhook rejected: bad signature/token", "session", ws.id())
		}
	}
	if len(targets) > 0 && len(authorized) == 0 {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	forwarded := r.Header.Get("X-WaCalls-Forwarded") != ""
	sig := r.Header.Get("X-Hub-Signature-256")
	if len(targets) == 0 {
		// A WABA of the Tech Provider app that has no WaCalls session: relay it to
		// the provider's platform so it keeps receiving every client's events.
		app := s.waba.App()
		if app.AppSecret != "" && !waba.VerifySignature(app.AppSecret, body, sig) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.WriteHeader(http.StatusOK)
		if app.ForwardURL != "" && !forwarded {
			go s.forwardWebhook(app.ForwardURL, body, sig)
		}
		return
	}
	if skipped != "" {
		s.log.Warn("waba webhook: field with unexpected type ignored", "field", skipped)
	}
	// Meta expects a fast 200; processing happens on each session's queue.
	w.WriteHeader(http.StatusOK)

	sentTo := map[string]bool{}
	for _, ws := range authorized {
		cfg := ws.config()
		if fwd := s.waba.forwardURLFor(cfg); fwd != "" && !forwarded && !sentTo[fwd] {
			sentTo[fwd] = true
			go s.forwardWebhook(fwd, body, sig)
		}
		for _, e := range hook.Entry {
			for _, ch := range e.Changes {
				if pid := ch.Value.Metadata.PhoneNumberID; pid != "" && pid != cfg.PhoneNumberID {
					continue
				}
				v := ch.Value
				ws.enqueue(func() { ws.handleValue(v) })
			}
		}
	}
}

// forwardWebhook relays the raw Meta payload (signature included) to another
// system, so WaCalls can be the app's single webhook URL without breaking the
// system that handles messages.
func (s *server) forwardWebhook(url string, body []byte, sig string) {
	ctx, cancel := context.WithTimeout(s.waba.appCtx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		s.log.Warn("waba forward: bad url", "err", err)
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-WaCalls-Forwarded", "1")
	if sig != "" {
		req.Header.Set("X-Hub-Signature-256", sig)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		s.log.Warn("waba forward failed", "url", url, "err", err)
		return
	}
	resp.Body.Close()
	if resp.StatusCode >= 300 {
		s.log.Warn("waba forward non-2xx", "url", url, "status", resp.StatusCode)
	}
}

// ---- call routes shared with QR sessions ----

func (s *server) wabaStartCall(ws *WabaSession, w http.ResponseWriter, r *http.Request) {
	if ws.info().State != "open" {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "sessão da API oficial não conectada"})
		return
	}
	var body struct {
		Phone string `json:"phone"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || normalizePhone(body.Phone) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "phone required"})
		return
	}
	owner := clientID(r)
	if max := s.waba.maxCalls; max > 0 && ws.callCount() >= max {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "max concurrent calls"})
		return
	}
	c, err := ws.startOutgoing(r.Context(), normalizePhone(body.Phone))
	if err != nil {
		s.writeGraphErr(w, r, err)
		return
	}
	s.broker.upsertCall(CallRecord{
		SessionID: ws.id(), CallID: c.id, Owner: &owner, Direction: "outbound", Peer: c.peer,
		StartedAt: time.Now().UnixMilli(), Status: StatusRinging,
	})
	writeJSON(w, http.StatusOK, map[string]any{"call": map[string]string{"callId": c.id}})
}

func (s *server) wabaGetCall(ws *WabaSession, w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	c, ok := ws.getCall(id)
	rec, live := s.broker.getCall(id)
	if !ok || !live {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "no such call"})
		return
	}
	dir, state := "outgoing", string(core.CallStateRinging)
	if c.direction == "inbound" {
		dir = "incoming"
	}
	if rec.Status == StatusConnected {
		state = string(core.CallStateActive)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id": id, "sid": ws.id(), "peer": c.peer, "state": state, "direction": dir,
	})
}

func (s *server) wabaWebRTC(ws *WabaSession, w http.ResponseWriter, r *http.Request) {
	c, ok := ws.getCall(r.PathValue("id"))
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "no such call"})
		return
	}
	var body struct {
		SDPOffer string `json:"sdp_offer"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.SDPOffer == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "sdp_offer required"})
		return
	}
	answer, err := c.relay.AttachBrowser(body.SDPOffer)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"sdp_answer": answer})
}

func (s *server) wabaAccept(ws *WabaSession, w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, ok := ws.getCall(id); !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "no such call"})
		return
	}
	owner := clientID(r)
	if other := s.broker.ownerActiveCall(owner); other != "" && other != id {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "operator already on a call"})
		return
	}
	if !s.broker.setOwner(id, owner) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "claimed by another client"})
		return
	}
	s.broker.emitIncomingClaimed(ws.id(), id, owner)
	if err := ws.acceptIncoming(r.Context(), id); err != nil {
		s.writeGraphErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"call": map[string]string{"callId": id}})
}

func (s *server) wabaReject(ws *WabaSession, w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, ok := ws.getCall(id); ok {
		ws.hangup(id, string(core.EndCallReasonDeclined))
	} else {
		s.broker.endCall(id, string(core.EndCallReasonDeclined))
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *server) wabaEndCall(ws *WabaSession, w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, ok := ws.getCall(id); ok {
		ws.hangup(id, string(core.EndCallReasonUserEnded))
	} else {
		s.broker.endCall(id, string(core.EndCallReasonUserEnded))
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---- Tech Provider app ----

func (s *server) publicApp(a wabaApp) map[string]any {
	return map[string]any{
		"app_id": a.AppID, "app_secret": mask(a.AppSecret), "has_app_secret": a.AppSecret != "",
		"config_id": a.ConfigID, "verify_token": a.VerifyToken, "graph_version": a.GraphVersion,
		"forward_url": a.ForwardURL, "public_url": a.PublicURL, "webhook_path": "/webhook/waba",
	}
}

func (s *server) handleWabaAppGet(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"app": s.publicApp(s.waba.App())})
}

func (s *server) handleWabaAppPut(w http.ResponseWriter, r *http.Request) {
	var a wabaApp
	if err := json.NewDecoder(r.Body).Decode(&a); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
		return
	}
	if strings.Contains(a.AppSecret, "…") || strings.Contains(a.AppSecret, "••") {
		a.AppSecret = ""
	}
	saved, err := s.waba.SetApp(r.Context(), a)
	if errors.Is(err, waba.ErrInvalidVersion) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"app": s.publicApp(saved)})
}

// handleWabaEmbeddedSignup finishes Meta's Embedded Signup for a client of the
// Tech Provider app: code → business token, subscribe the app to the client's
// WABA, optionally register the number, then create the session.
func (s *server) handleWabaEmbeddedSignup(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Code          string `json:"code"`
		WabaID        string `json:"waba_id"`
		PhoneNumberID string `json:"phone_number_id"`
		Name          string `json:"name"`
		PIN           string `json:"pin"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Code == "" || body.PhoneNumberID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "code and phone_number_id required"})
		return
	}
	app := s.waba.App()
	if app.AppID == "" || app.AppSecret == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "configure primeiro o seu app de Tech Provider (App ID e App secret)"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	token, err := waba.ExchangeCode(ctx, s.waba.graphBaseURL, app.GraphVersion, app.AppID, app.AppSecret, body.Code)
	if err != nil {
		s.writeGraphErr(w, r, err)
		return
	}
	cfg := wabaConfig{
		Name: body.Name, PhoneNumberID: body.PhoneNumberID, WabaID: body.WabaID,
		AccessToken: token, AppMode: appModeProvider, GraphVersion: app.GraphVersion,
	}
	client := s.waba.newClient(cfg)
	var warnings []string
	if body.WabaID != "" {
		if err := client.SubscribeApp(ctx, body.WabaID); err != nil {
			warnings = append(warnings, "inscrever app na WABA: "+explainGraphErr(err))
		}
	}
	if pin := strings.TrimSpace(body.PIN); pin != "" {
		if err := client.RegisterPhone(ctx, pin); err != nil {
			warnings = append(warnings, "registrar número: "+explainGraphErr(err))
		}
	}
	ws, err := s.waba.Create(ctx, cfg)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error(), "warnings": warnings})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": ws.id(), "config": s.publicConfig(ws.config()), "warnings": warnings})
}

func (s *server) handleWabaSubscribe(w http.ResponseWriter, r *http.Request) {
	ws := s.wabaByID(w, r.PathValue("sid"))
	if ws == nil {
		return
	}
	cfg := ws.config()
	if cfg.WabaID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "informe primeiro o WABA ID desta sessão"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), wabaGraphTimeout)
	defer cancel()
	if err := ws.graph().SubscribeApp(ctx, cfg.WabaID); err != nil {
		s.writeGraphErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true})
}

// handleWabaWebhookOverride points this number's webhooks at WaCalls (or back to
// the app default with {"remove": true}), leaving the app's main webhook URL
// with the Tech Provider platform.
func (s *server) handleWabaWebhookRoute(w http.ResponseWriter, r *http.Request) {
	ws := s.wabaByID(w, r.PathValue("sid"))
	if ws == nil {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), wabaGraphTimeout)
	defer cancel()
	route, err := ws.graph().GetWebhookRoute(ctx)
	if err != nil {
		s.writeGraphErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, route)
}

func (s *server) handleWabaWebhookOverride(w http.ResponseWriter, r *http.Request) {
	ws := s.wabaByID(w, r.PathValue("sid"))
	if ws == nil {
		return
	}
	var body struct {
		CallbackURL string `json:"callback_url"`
		Remove      bool   `json:"remove"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	cfg := ws.config()
	callback := strings.TrimSpace(body.CallbackURL)
	if !body.Remove && callback == "" {
		base := s.waba.App().PublicURL
		if base == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "informe a URL pública nas configurações do app de Tech Provider ou envie callback_url"})
			return
		}
		callback = base + "/webhook/waba/" + cfg.ID
	}
	if body.Remove {
		callback = ""
	}
	ctx, cancel := context.WithTimeout(r.Context(), wabaGraphTimeout)
	defer cancel()
	if err := ws.graph().SetWebhookOverride(ctx, callback, cfg.VerifyToken); err != nil {
		s.writeGraphErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true, "callback_url": callback})
}
