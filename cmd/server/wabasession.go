package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"wacalls/internal/voip/core"
	"wacalls/internal/waba"

	"github.com/pion/webrtc/v4"
)

// WABA sessions are the second way to connect a number: the official WhatsApp
// Cloud API (Calling API) authenticated by an access token, next to the QR
// (linked device) sessions. They share the session list, the call registry in
// the Broker, the SSE stream and the /api/sessions/{sid}/calls routes.

const wabaGraphTimeout = 20 * time.Second

type wabaCall struct {
	id        string
	peer      string // JID-style "5511...@s.whatsapp.net", like QR sessions
	phone     string // digits only
	direction string
	relay     *waba.Relay

	mu        sync.Mutex
	answerSDP string // the SDP sent in pre_accept, reused in accept
	accepted  bool
}

// WabaSession is one Cloud API phone number.
type WabaSession struct {
	mgr *WabaManager
	log *slog.Logger

	mu     sync.Mutex
	cfg    wabaConfig
	client *waba.Client
	state  string // open | connecting | logged_out
	err    string
	calls  map[string]*wabaCall

	work chan func()
	quit chan struct{}
}

func newWabaSession(mgr *WabaManager, cfg wabaConfig) *WabaSession {
	s := &WabaSession{
		mgr:    mgr,
		log:    mgr.log.With("session", cfg.ID, "kind", "waba"),
		cfg:    cfg,
		client: mgr.newClient(cfg),
		state:  "connecting",
		calls:  map[string]*wabaCall{},
		work:   make(chan func(), 64),
		quit:   make(chan struct{}),
	}
	go s.loop()
	return s
}

// loop serializes webhook processing per number so connect/terminate keep order.
func (s *WabaSession) loop() {
	for {
		select {
		case fn := <-s.work:
			fn()
		case <-s.quit:
			return
		}
	}
}

func (s *WabaSession) enqueue(fn func()) {
	select {
	case s.work <- fn:
	case <-s.quit:
	}
}

func (s *WabaSession) id() string { return s.cfg.ID }

func (s *WabaSession) config() wabaConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg
}

func (s *WabaSession) graph() *waba.Client {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.client
}

func (s *WabaSession) setState(state, errMsg string) {
	s.mu.Lock()
	s.state, s.err = state, errMsg
	s.mu.Unlock()
	s.mgr.broker.emitAuthState(s.cfg.ID, AuthSnapshot{State: state, Paired: state == "open"})
	s.mgr.notifyList()
}

func (s *WabaSession) info() SessionInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	jid := ""
	if p := normalizePhone(s.cfg.DisplayPhone); p != "" {
		jid = p + "@s.whatsapp.net"
	}
	return SessionInfo{
		ID: s.cfg.ID, Name: s.cfg.Name, JID: jid, State: s.state,
		Paired: s.state == "open", Kind: "waba", Error: s.err,
	}
}

// validate checks the token against the Graph API and refreshes the display number.
func (s *WabaSession) validate(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, wabaGraphTimeout)
	defer cancel()
	info, err := s.graph().GetPhoneInfo(ctx)
	if err != nil {
		s.setState("logged_out", explainGraphErr(err))
		return err
	}
	s.mu.Lock()
	changed := info.DisplayPhoneNumber != "" && info.DisplayPhoneNumber != s.cfg.DisplayPhone
	if changed {
		s.cfg.DisplayPhone = info.DisplayPhoneNumber
	}
	cfg := s.cfg
	s.mu.Unlock()
	if changed {
		_ = s.mgr.store.upsert(s.mgr.appCtx, cfg)
	}
	s.setState("open", "")
	return nil
}

func explainGraphErr(err error) string {
	var ae *waba.APIError
	if errors.As(err, &ae) {
		if h := ae.Hint(); h != "" {
			return h + " (" + ae.Error() + ")"
		}
	}
	return err.Error()
}

func (s *WabaSession) getCall(id string) (*wabaCall, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.calls[id]
	return c, ok
}

func (s *WabaSession) addCall(c *wabaCall) {
	s.mu.Lock()
	s.calls[c.id] = c
	s.mu.Unlock()
}

func (s *WabaSession) takeCall(id string) (*wabaCall, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.calls[id]
	if ok {
		delete(s.calls, id)
	}
	return c, ok
}

func (s *WabaSession) callCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.calls)
}

func (s *WabaSession) newRelay(callID string) (*waba.Relay, error) {
	r, err := waba.NewRelay(s.mgr.relayCfg, s.log.With("call_id", callID))
	if err != nil {
		return nil, err
	}
	s.bindRelay(r, callID)
	return r, nil
}

func (s *WabaSession) bindRelay(r *waba.Relay, callID string) {
	r.OnMetaState = func(st webrtc.PeerConnectionState) {
		if st == webrtc.PeerConnectionStateFailed {
			s.log.Warn("waba media leg failed", "call_id", callID)
			go s.hangup(callID, string(core.EndCallReasonFailed))
		}
	}
	r.OnBrowserGone = func() {
		go s.hangup(callID, string(core.EndCallReasonUserEnded))
	}
}

// finish releases a call locally and records its end.
func (s *WabaSession) finish(callID, reason string) {
	if c, ok := s.takeCall(callID); ok {
		c.relay.Close()
	}
	s.mgr.broker.endCall(callID, reason)
}

// hangup terminates a call on Meta's side and locally.
func (s *WabaSession) hangup(callID, reason string) {
	c, ok := s.getCall(callID)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(s.mgr.appCtx, wabaGraphTimeout)
	defer cancel()
	c.mu.Lock()
	accepted := c.accepted || c.direction == "outbound"
	c.mu.Unlock()
	var err error
	if accepted {
		err = s.graph().Terminate(ctx, callID)
	} else {
		err = s.graph().Reject(ctx, callID)
	}
	if err != nil {
		s.log.Warn("waba hangup failed", "call_id", callID, "err", err)
	}
	s.finish(callID, reason)
}

// ---- outgoing (business-initiated) ----

func (s *WabaSession) startOutgoing(ctx context.Context, phone string) (*wabaCall, error) {
	// The call ID is only known once Meta answers "connect", so callbacks are
	// bound afterwards (the media leg cannot fail before Meta's answer arrives).
	relay, err := waba.NewRelay(s.mgr.relayCfg, s.log)
	if err != nil {
		return nil, err
	}
	offer, err := relay.CreateMetaOffer()
	if err != nil {
		relay.Close()
		return nil, err
	}
	gctx, cancel := context.WithTimeout(ctx, wabaGraphTimeout)
	defer cancel()
	callID, err := s.graph().Connect(gctx, phone, offer, s.cfg.ID)
	if err != nil {
		relay.Close()
		return nil, err
	}
	s.bindRelay(relay, callID)

	c := &wabaCall{id: callID, peer: phone + "@s.whatsapp.net", phone: phone, direction: "outbound", relay: relay}
	s.addCall(c)
	return c, nil
}

// ---- incoming (user-initiated) ----

func (s *WabaSession) acceptIncoming(ctx context.Context, callID string) error {
	c, ok := s.getCall(callID)
	if !ok {
		return fmt.Errorf("no such call")
	}
	c.mu.Lock()
	sdp := c.answerSDP
	c.mu.Unlock()
	gctx, cancel := context.WithTimeout(ctx, wabaGraphTimeout)
	defer cancel()
	if err := s.graph().Accept(gctx, callID, sdp, s.cfg.ID); err != nil {
		return err
	}
	c.mu.Lock()
	c.accepted = true
	c.mu.Unlock()
	// Meta asks to send media only after accept returns 200.
	c.relay.EnableUplink()
	s.upsert(c, StatusConnected)
	return nil
}

func (s *WabaSession) upsert(c *wabaCall, status CallStatus) {
	existing, _ := s.mgr.broker.getCall(c.id)
	rec := CallRecord{
		SessionID: s.cfg.ID, CallID: c.id, Direction: c.direction, Peer: c.peer,
		StartedAt: time.Now().UnixMilli(), Status: status,
	}
	if existing != nil {
		rec.Owner = existing.Owner
		if existing.Status == StatusConnected || status != StatusConnected {
			rec.StartedAt = existing.StartedAt
		}
	}
	s.mgr.broker.upsertCall(rec)
}

// ---- webhook ----

func (s *WabaSession) handleValue(v waba.Value) {
	for _, ev := range v.Calls {
		if ev.Event == "terminate" {
			for _, e := range append(ev.Errors, v.Errors...) {
				s.log.Warn("waba call ended by Meta with error", "call_id", ev.ID, "code", e.Code, "message", e.Message, "details", e.ErrorData.Details)
			}
		}
		s.handleCallEvent(ev)
	}
	for _, st := range v.Statuses {
		if st.Type == "" || st.Type == "call" {
			s.handleStatus(st)
		}
	}
	for _, m := range v.Messages {
		if m.Interactive != nil && m.Interactive.CallPermissionReply != nil {
			r := m.Interactive.CallPermissionReply
			s.mgr.broker.broadcast(map[string]any{
				"type": "waba-permission", "sessionId": s.cfg.ID, "phone": m.From,
				"response": r.Response, "permanent": r.IsPermanent, "expiresAt": r.ExpirationTimestamp,
			})
		}
	}
}

func (s *WabaSession) handleCallEvent(ev waba.CallEvent) {
	switch ev.Event {
	case "connect":
		if c, ok := s.getCall(ev.ID); ok {
			// Business-initiated: Meta answers our offer.
			if ev.Session != nil && strings.EqualFold(ev.Session.SDPType, "answer") {
				if err := c.relay.ApplyMetaAnswer(ev.Session.SDP); err != nil {
					s.log.Error("waba apply answer failed", "call_id", ev.ID, "err", err)
					go s.hangup(ev.ID, string(core.EndCallReasonFailed))
				}
			}
			return
		}
		if ev.Session == nil || !strings.EqualFold(ev.Session.SDPType, "offer") {
			return
		}
		if s.info().State != "open" {
			s.log.Info("waba incoming call ignored: session disconnected", "call_id", ev.ID)
			return
		}
		s.onIncoming(ev)
	case "terminate":
		reason := strings.ToLower(string(ev.Status))
		if reason == "" {
			reason = string(core.EndCallReasonUserEnded)
		}
		if _, ok := s.getCall(ev.ID); ok {
			s.finish(ev.ID, reason)
		} else {
			s.mgr.broker.endCall(ev.ID, reason)
		}
	}
}

func (s *WabaSession) onIncoming(ev waba.CallEvent) {
	phone := normalizePhone(ev.From)
	ctx, cancel := context.WithTimeout(s.mgr.appCtx, wabaGraphTimeout)
	defer cancel()

	if max := s.mgr.maxCalls; max > 0 && s.callCount() >= max {
		_ = s.graph().Reject(ctx, ev.ID)
		s.log.Info("inbound waba call rejected: session at capacity", "call_id", ev.ID)
		return
	}
	relay, err := s.newRelay(ev.ID)
	if err != nil {
		s.log.Error("waba relay failed", "err", err)
		_ = s.graph().Reject(ctx, ev.ID)
		return
	}
	answer, err := relay.AnswerMetaOffer(ev.Session.SDP)
	if err != nil {
		if !strings.Contains(ev.Session.SDP, "a=ice-ufrag") {
			err = fmt.Errorf("a Meta enviou a ligação no formato de SIP (SDES); corrija na aba Ligações do painel: %w", err)
		}
		s.log.Error("waba answer failed", "call_id", ev.ID, "err", err)
		relay.Close()
		_ = s.graph().Reject(ctx, ev.ID)
		return
	}
	c := &wabaCall{id: ev.ID, peer: phone + "@s.whatsapp.net", phone: phone, direction: "inbound", relay: relay, answerSDP: answer}
	s.addCall(c)

	// pre_accept right away so media is negotiated while the operator's browser rings.
	if err := s.graph().PreAccept(ctx, ev.ID, answer); err != nil {
		s.log.Warn("waba pre_accept failed", "call_id", ev.ID, "err", err)
	}
	s.upsert(c, StatusRinging)
	s.mgr.broker.emitIncoming(s.cfg.ID, c.id, c.peer, "")
}

func (s *WabaSession) handleStatus(st waba.StatusEvent) {
	c, ok := s.getCall(st.ID)
	if !ok {
		return
	}
	switch strings.ToUpper(st.Status) {
	case "RINGING":
		s.upsert(c, StatusRinging)
	case "ACCEPTED":
		c.mu.Lock()
		c.accepted = true
		c.mu.Unlock()
		c.relay.EnableUplink()
		s.upsert(c, StatusConnected)
	case "REJECTED":
		s.finish(st.ID, string(core.EndCallReasonDeclined))
	}
}

func (s *WabaSession) shutdown() {
	s.shutdownCalls()
	select {
	case <-s.quit:
	default:
		close(s.quit)
	}
}

// shutdownCalls hangs up every live call of the session.
func (s *WabaSession) shutdownCalls() {
	s.mu.Lock()
	calls := make([]*wabaCall, 0, len(s.calls))
	for _, c := range s.calls {
		calls = append(calls, c)
	}
	s.mu.Unlock()
	for _, c := range calls {
		s.hangup(c.id, string(core.EndCallReasonUserEnded))
	}
}

// ---- manager ----

// WabaManager is the registry of Cloud API sessions.
type WabaManager struct {
	appCtx   context.Context
	broker   *Broker
	store    *wabaStore
	log      *slog.Logger
	maxCalls int
	relayCfg waba.RelayConfig

	notifyList func()
	// graphBaseURL overrides the Graph API host (tests).
	graphBaseURL string

	appMu sync.RWMutex
	app   wabaApp

	mu       sync.RWMutex
	sessions map[string]*WabaSession
	order    []string
}

func newWabaManager(ctx context.Context, broker *Broker, store *wabaStore, log *slog.Logger, maxCalls int, relayCfg waba.RelayConfig) *WabaManager {
	return &WabaManager{
		appCtx: ctx, broker: broker, store: store, log: log, maxCalls: maxCalls, relayCfg: relayCfg,
		notifyList: func() {}, sessions: map[string]*WabaSession{},
	}
}

func (m *WabaManager) newClient(cfg wabaConfig) *waba.Client {
	c := waba.NewClient(cfg.PhoneNumberID, cfg.AccessToken, cfg.GraphVersion)
	if m.graphBaseURL != "" {
		c.BaseURL = m.graphBaseURL
	}
	return c
}

func (m *WabaManager) register(s *WabaSession) {
	m.mu.Lock()
	m.sessions[s.id()] = s
	m.order = append(m.order, s.id())
	m.mu.Unlock()
}

func (m *WabaManager) Get(id string) (*WabaSession, bool) {
	if m == nil { // server without Cloud API support (tests)
		return nil, false
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	s, ok := m.sessions[id]
	return s, ok
}

func (m *WabaManager) all() []*WabaSession {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]*WabaSession, 0, len(m.order))
	for _, id := range m.order {
		if s, ok := m.sessions[id]; ok {
			out = append(out, s)
		}
	}
	return out
}

func (m *WabaManager) infos() []SessionInfo {
	all := m.all()
	out := make([]SessionInfo, 0, len(all))
	for _, s := range all {
		out = append(out, s.info())
	}
	return out
}

// byPhoneNumberID finds the session that owns a Cloud API phone_number_id.
func (m *WabaManager) byPhoneNumberID(id string) (*WabaSession, bool) {
	for _, s := range m.all() {
		if s.config().PhoneNumberID == id {
			return s, true
		}
	}
	return nil, false
}

func (m *WabaManager) hasVerifyToken(tok string) bool {
	if tok == "" {
		return false
	}
	if tok == m.App().VerifyToken {
		return true
	}
	for _, s := range m.all() {
		if s.config().VerifyToken == tok {
			return true
		}
	}
	return false
}

func (m *WabaManager) App() wabaApp {
	m.appMu.RLock()
	defer m.appMu.RUnlock()
	return m.app
}

// SetApp saves the Tech Provider app; empty secret keeps the stored one.
func (m *WabaManager) SetApp(ctx context.Context, a wabaApp) (wabaApp, error) {
	cur := m.App()
	a.AppID = strings.TrimSpace(a.AppID)
	a.AppSecret = strings.TrimSpace(a.AppSecret)
	a.ConfigID = strings.TrimSpace(a.ConfigID)
	a.VerifyToken = strings.TrimSpace(a.VerifyToken)
	a.GraphVersion = strings.TrimSpace(a.GraphVersion)
	a.ForwardURL = strings.TrimSpace(a.ForwardURL)
	a.PublicURL = strings.TrimRight(strings.TrimSpace(a.PublicURL), "/")
	if a.AppSecret == "" {
		a.AppSecret = cur.AppSecret
	}
	if a.VerifyToken == "" {
		a.VerifyToken = cur.VerifyToken
	}
	if a.VerifyToken == "" {
		a.VerifyToken = newSessionID()
	}
	if a.GraphVersion == "" {
		a.GraphVersion = waba.DefaultGraphVersion
	}
	if !waba.ValidVersion(a.GraphVersion) {
		return cur, waba.ErrInvalidVersion
	}
	if err := m.store.setApp(ctx, a); err != nil {
		return cur, err
	}
	m.appMu.Lock()
	m.app = a
	m.appMu.Unlock()
	return a, nil
}

// appSecretFor is the secret that signs a session's webhooks.
func (m *WabaManager) appSecretFor(cfg wabaConfig) string {
	if cfg.AppMode == appModeProvider {
		return m.App().AppSecret
	}
	return cfg.AppSecret
}

// forwardURLFor is where a session's raw webhooks are relayed (session first, then app).
func (m *WabaManager) forwardURLFor(cfg wabaConfig) string {
	if cfg.ForwardURL != "" {
		return cfg.ForwardURL
	}
	if cfg.AppMode == appModeProvider {
		return m.App().ForwardURL
	}
	return ""
}

func (m *WabaManager) Restore(ctx context.Context) error {
	if a, err := m.store.getApp(ctx); err == nil {
		m.appMu.Lock()
		m.app = a
		m.appMu.Unlock()
	} else {
		return err
	}
	rows, err := m.store.list(ctx)
	if err != nil {
		return err
	}
	for _, cfg := range rows {
		s := newWabaSession(m, cfg)
		m.register(s)
		go func() { _ = s.validate(m.appCtx) }()
	}
	m.log.Info("waba sessions restored", "count", len(rows))
	return nil
}

func normalizeWabaConfig(c *wabaConfig) error {
	c.Name = strings.TrimSpace(c.Name)
	c.PhoneNumberID = strings.TrimSpace(c.PhoneNumberID)
	c.AccessToken = strings.TrimSpace(c.AccessToken)
	c.WabaID = strings.TrimSpace(c.WabaID)
	c.AppSecret = strings.TrimSpace(c.AppSecret)
	c.VerifyToken = strings.TrimSpace(c.VerifyToken)
	c.GraphVersion = strings.TrimSpace(c.GraphVersion)
	c.ForwardURL = strings.TrimSpace(c.ForwardURL)
	if c.Name == "" {
		c.Name = "WhatsApp API"
	}
	if c.AppMode != appModeProvider {
		c.AppMode = appModeOwn
	} else {
		c.AppSecret = "" // provider sessions use the Tech Provider app secret
	}
	if c.PhoneNumberID == "" || c.AccessToken == "" {
		return fmt.Errorf("phone_number_id e access_token são obrigatórios")
	}
	if c.VerifyToken == "" {
		c.VerifyToken = newSessionID()
	}
	if c.GraphVersion == "" {
		c.GraphVersion = waba.DefaultGraphVersion
	}
	if !waba.ValidVersion(c.GraphVersion) {
		return waba.ErrInvalidVersion
	}
	return nil
}

func (m *WabaManager) Create(ctx context.Context, cfg wabaConfig) (*WabaSession, error) {
	if cfg.AppMode == appModeProvider && strings.TrimSpace(cfg.GraphVersion) == "" {
		cfg.GraphVersion = m.App().GraphVersion
	}
	if err := normalizeWabaConfig(&cfg); err != nil {
		return nil, err
	}
	if _, dup := m.byPhoneNumberID(cfg.PhoneNumberID); dup {
		return nil, fmt.Errorf("o phone_number_id %s já está conectado", cfg.PhoneNumberID)
	}
	cfg.ID = newSessionID()
	s := newWabaSession(m, cfg)
	if err := s.validate(ctx); err != nil {
		s.shutdown()
		return nil, fmt.Errorf("falha ao validar o token: %s", explainGraphErr(err))
	}
	if err := m.store.upsert(ctx, s.config()); err != nil {
		s.shutdown()
		return nil, err
	}
	m.register(s)
	m.notifyList()
	m.log.Info("waba session created", "session", cfg.ID, "phone_number_id", cfg.PhoneNumberID)
	return s, nil
}

// Update replaces a session's config; empty secrets keep their current values.
func (m *WabaManager) Update(ctx context.Context, id string, in wabaConfig) error {
	s, ok := m.Get(id)
	if !ok {
		return fmt.Errorf("no session %s", id)
	}
	cur := s.config()
	if in.AccessToken == "" {
		in.AccessToken = cur.AccessToken
	}
	if in.AppMode == "" {
		in.AppMode = cur.AppMode
	}
	if in.AppSecret == "" {
		in.AppSecret = cur.AppSecret
	}
	if in.VerifyToken == "" {
		in.VerifyToken = cur.VerifyToken
	}
	if in.PhoneNumberID == "" {
		in.PhoneNumberID = cur.PhoneNumberID
	}
	if in.Name == "" {
		in.Name = cur.Name
	}
	if err := normalizeWabaConfig(&in); err != nil {
		return err
	}
	if other, dup := m.byPhoneNumberID(in.PhoneNumberID); dup && other != s {
		return fmt.Errorf("o phone_number_id %s já está conectado", in.PhoneNumberID)
	}
	in.ID = id
	if in.PhoneNumberID == cur.PhoneNumberID {
		in.DisplayPhone = cur.DisplayPhone
	}
	s.mu.Lock()
	s.cfg = in
	s.client = m.newClient(in)
	s.mu.Unlock()
	if err := m.store.upsert(ctx, in); err != nil {
		return err
	}
	return s.validate(ctx)
}

func (m *WabaManager) Delete(ctx context.Context, id string) error {
	s, ok := m.Get(id)
	if !ok {
		return fmt.Errorf("no session %s", id)
	}
	s.shutdown()
	m.mu.Lock()
	delete(m.sessions, id)
	for i, x := range m.order {
		if x == id {
			m.order = append(m.order[:i], m.order[i+1:]...)
			break
		}
	}
	m.mu.Unlock()
	_ = m.store.delete(ctx, id)
	m.notifyList()
	m.log.Info("waba session deleted", "session", id)
	return nil
}

func (m *WabaManager) shutdownAll() {
	for _, s := range m.all() {
		s.shutdown()
	}
}

// wabaRelayConfig builds the Meta media leg from the -waba-* flags. The browser
// leg shares the port and IP of the QR bridge (WACALLS_UDP_PORT / WACALLS_PUBLIC_IP).
func wabaRelayConfig(stunList, publicIPs, ports string, log *slog.Logger) waba.RelayConfig {
	var cfg waba.RelayConfig
	cfg.PortMin, cfg.PortMax = parsePortRange(ports)
	cfg.BrowserSettings = func() webrtc.SettingEngine { return browserSettings(log) }
	var urls []string
	for _, u := range strings.Split(stunList, ",") {
		if u = strings.TrimSpace(u); u != "" {
			urls = append(urls, u)
		}
	}
	if len(urls) > 0 {
		cfg.ICEServers = []webrtc.ICEServer{{URLs: urls}}
	}
	for _, ip := range strings.Split(publicIPs, ",") {
		if ip = strings.TrimSpace(ip); ip != "" {
			cfg.PublicIPs = append(cfg.PublicIPs, ip)
		}
	}
	return cfg
}
