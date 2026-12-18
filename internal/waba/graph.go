// Package waba integrates the official WhatsApp Business Cloud API (WABA)
// Calling API: Graph API call actions and the "calls" webhook.
//
// Reference: https://developers.facebook.com/docs/whatsapp/cloud-api/calling
package waba

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// DefaultGraphVersion is used when a connection does not set its own version.
const DefaultGraphVersion = "v23.0"

// DefaultGraphBaseURL is the Graph API host.
const DefaultGraphBaseURL = "https://graph.facebook.com"

// ErrInvalidVersion is returned for a Graph API version that is not like "v24.0".
var ErrInvalidVersion = errors.New("versão da Graph API inválida: use o formato v24.0")

var versionRe = regexp.MustCompile(`^v[0-9]{1,3}\.[0-9]{1,2}$`)

// ValidVersion reports whether v is a well-formed Graph API version.
func ValidVersion(v string) bool { return versionRe.MatchString(v) }

// withoutURL drops the request URL that net/http puts in its errors: the code
// exchange URL carries the app secret, and these errors reach API clients and logs.
func withoutURL(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return fmt.Errorf("graph api: falha na requisição: %w", ue.Err)
	}
	return err
}

// Call actions accepted by POST /{PHONE_NUMBER_ID}/calls.
const (
	ActionConnect   = "connect"
	ActionPreAccept = "pre_accept"
	ActionAccept    = "accept"
	ActionReject    = "reject"
	ActionTerminate = "terminate"
)

// Error codes the Calling API returns that the UI explains.
const (
	ErrCodeNoCallPermission = 138006
	// ErrCodeAlreadyPermitted answers a permission request to a user who already allowed calls for good.
	ErrCodeAlreadyPermitted = 138017
	ErrCodeCallLimit        = 138037
	ErrCodeNotEligible      = 138039
	ErrCodeAppTooOld        = 131026
)

// Client calls the Graph API for one WhatsApp Business phone number.
type Client struct {
	BaseURL       string
	Version       string
	PhoneNumberID string
	AccessToken   string
	HTTP          *http.Client
}

// NewClient builds a Graph client for a phone number.
func NewClient(phoneNumberID, accessToken, version string) *Client {
	if version == "" {
		version = DefaultGraphVersion
	}
	return &Client{
		BaseURL:       DefaultGraphBaseURL,
		Version:       version,
		PhoneNumberID: phoneNumberID,
		AccessToken:   accessToken,
		HTTP:          &http.Client{Timeout: 20 * time.Second},
	}
}

// Session carries an SDP for a call action.
type Session struct {
	SDPType string `json:"sdp_type"`
	SDP     string `json:"sdp"`
}

// CallRequest is the body of POST /{PHONE_NUMBER_ID}/calls.
type CallRequest struct {
	MessagingProduct      string   `json:"messaging_product"`
	To                    string   `json:"to,omitempty"`
	CallID                string   `json:"call_id,omitempty"`
	Action                string   `json:"action"`
	Session               *Session `json:"session,omitempty"`
	BizOpaqueCallbackData string   `json:"biz_opaque_callback_data,omitempty"`
}

// APIError is a Graph API error.
type APIError struct {
	Status    int    `json:"-"`
	Message   string `json:"message"`
	Type      string `json:"type"`
	Code      int    `json:"code"`
	Subcode   int    `json:"error_subcode"`
	FBTraceID string `json:"fbtrace_id"`
	ErrorData struct {
		Details string `json:"details"`
	} `json:"error_data"`
}

func (e *APIError) Error() string {
	msg := e.Message
	if e.ErrorData.Details != "" {
		msg += ": " + e.ErrorData.Details
	}
	return fmt.Sprintf("graph api %d (code %d): %s", e.Status, e.Code, msg)
}

// Hint returns a human explanation for known calling error codes.
func (e *APIError) Hint() string {
	switch e.Code {
	case ErrCodeNoCallPermission:
		return "este usuário não deu permissão de ligação: envie um pedido de permissão antes"
	case ErrCodeAlreadyPermitted:
		return "este cliente já deu permissão de ligação"
	case ErrCodeCallLimit:
		return "limite de ligações feitas pela empresa atingido neste número"
	case ErrCodeNotEligible:
		return "este número não pode fazer ligações pela empresa"
	case ErrCodeAppTooOld:
		return "a versão do WhatsApp do usuário não suporta ligações"
	case 190:
		return "token de acesso inválido ou expirado"
	}
	if strings.Contains(e.Message, "SIP enabled") {
		return "este número está conectado a outro provedor por SIP: veja qual é e desative na aba Ligações do painel da API oficial"
	}
	return ""
}

func (c *Client) endpoint(path string) string {
	return strings.TrimRight(c.BaseURL, "/") + "/" + c.Version + "/" + strings.TrimLeft(path, "/")
}

func (c *Client) do(ctx context.Context, method, path string, body any, out any) error {
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.endpoint(path), rdr)
	if err != nil {
		return withoutURL(err)
	}
	req.Header.Set("Authorization", "Bearer "+c.AccessToken)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	hc := c.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	resp, err := hc.Do(req)
	if err != nil {
		return withoutURL(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 300 {
		var wrap struct {
			Error *APIError `json:"error"`
		}
		if json.Unmarshal(raw, &wrap) == nil && wrap.Error != nil {
			wrap.Error.Status = resp.StatusCode
			return wrap.Error
		}
		return &APIError{Status: resp.StatusCode, Message: strings.TrimSpace(string(raw))}
	}
	if out != nil && len(raw) > 0 {
		return json.Unmarshal(raw, out)
	}
	return nil
}

// Connect starts a business-initiated call with an SDP offer and returns the call ID.
func (c *Client) Connect(ctx context.Context, to, sdpOffer, opaque string) (string, error) {
	var out struct {
		Calls []struct {
			ID string `json:"id"`
		} `json:"calls"`
	}
	err := c.do(ctx, http.MethodPost, c.PhoneNumberID+"/calls", CallRequest{
		MessagingProduct:      "whatsapp",
		To:                    to,
		Action:                ActionConnect,
		Session:               &Session{SDPType: "offer", SDP: sdpOffer},
		BizOpaqueCallbackData: opaque,
	}, &out)
	if err != nil {
		return "", err
	}
	if len(out.Calls) == 0 || out.Calls[0].ID == "" {
		return "", fmt.Errorf("graph api: connect returned no call id")
	}
	return out.Calls[0].ID, nil
}

// PreAccept sends the SDP answer for a user-initiated call before it is accepted,
// so media can be negotiated while the operator decides.
func (c *Client) PreAccept(ctx context.Context, callID, sdpAnswer string) error {
	return c.do(ctx, http.MethodPost, c.PhoneNumberID+"/calls", CallRequest{
		MessagingProduct: "whatsapp", CallID: callID, Action: ActionPreAccept,
		Session: &Session{SDPType: "answer", SDP: sdpAnswer},
	}, nil)
}

// Accept accepts a user-initiated call. The SDP must match the pre_accept one.
func (c *Client) Accept(ctx context.Context, callID, sdpAnswer, opaque string) error {
	return c.do(ctx, http.MethodPost, c.PhoneNumberID+"/calls", CallRequest{
		MessagingProduct: "whatsapp", CallID: callID, Action: ActionAccept,
		Session:               &Session{SDPType: "answer", SDP: sdpAnswer},
		BizOpaqueCallbackData: opaque,
	}, nil)
}

// Reject declines a user-initiated call.
func (c *Client) Reject(ctx context.Context, callID string) error {
	return c.do(ctx, http.MethodPost, c.PhoneNumberID+"/calls", CallRequest{
		MessagingProduct: "whatsapp", CallID: callID, Action: ActionReject,
	}, nil)
}

// Terminate ends a call.
func (c *Client) Terminate(ctx context.Context, callID string) error {
	return c.do(ctx, http.MethodPost, c.PhoneNumberID+"/calls", CallRequest{
		MessagingProduct: "whatsapp", CallID: callID, Action: ActionTerminate,
	}, nil)
}

// PhoneInfo is the subset of the phone number node WaCalls shows.
type PhoneInfo struct {
	ID                 string `json:"id"`
	DisplayPhoneNumber string `json:"display_phone_number"`
	VerifiedName       string `json:"verified_name"`
	QualityRating      string `json:"quality_rating"`
}

// GetPhoneInfo validates the token and returns the phone number details.
func (c *Client) GetPhoneInfo(ctx context.Context) (*PhoneInfo, error) {
	var out PhoneInfo
	q := url.Values{"fields": {"id,display_phone_number,verified_name,quality_rating"}}
	if err := c.do(ctx, http.MethodGet, c.PhoneNumberID+"?"+q.Encode(), nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// GetSettings returns the raw phone number settings (calling included).
func (c *Client) GetSettings(ctx context.Context) (map[string]any, error) {
	var out map[string]any
	if err := c.do(ctx, http.MethodGet, c.PhoneNumberID+"/settings", nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// CallingSettings is the "calling" object of POST /{PHONE_NUMBER_ID}/settings.
type CallingSettings struct {
	Status                   string `json:"status"`
	CallIconVisibility       string `json:"call_icon_visibility,omitempty"`
	CallbackPermissionStatus string `json:"callback_permission_status,omitempty"`
}

// UpdateCallingSettings enables or disables calling on the phone number.
func (c *Client) UpdateCallingSettings(ctx context.Context, s CallingSettings) error {
	return c.do(ctx, http.MethodPost, c.PhoneNumberID+"/settings", map[string]any{"calling": s}, nil)
}

// SIPServer is a provider's SIP endpoint registered on the phone number.
type SIPServer struct {
	Hostname string      `json:"hostname"`
	Port     int         `json:"port,omitempty"`
	AppID    json.Number `json:"app_id,omitempty"`
}

// SIPSettings is the "calling.sip" object of the phone number settings. While
// its status is ENABLED Meta refuses calls made through the Graph API.
type SIPSettings struct {
	Status  string      `json:"status"`
	Servers []SIPServer `json:"servers"`
	// KeyExchange is how the audio keys are agreed: DTLS (Meta's default, the one
	// WebRTC needs) or SDES (used by SIP providers; Meta then offers no ICE/DTLS).
	KeyExchange string `json:"key_exchange"`
}

// GetSIP returns which SIP servers the number is connected to, if any.
func (c *Client) GetSIP(ctx context.Context) (SIPSettings, error) {
	var out struct {
		Calling struct {
			SIP         SIPSettings `json:"sip"`
			KeyExchange string      `json:"srtp_key_exchange_protocol"`
		} `json:"calling"`
	}
	if err := c.do(ctx, http.MethodGet, c.PhoneNumberID+"/settings", nil, &out); err != nil {
		return SIPSettings{}, err
	}
	sip := out.Calling.SIP
	if sip.Status == "" {
		sip.Status = "DISABLED" // Meta's default when SIP was never configured
	}
	if sip.KeyExchange = out.Calling.KeyExchange; sip.KeyExchange == "" {
		sip.KeyExchange = "DTLS"
	}
	if sip.Servers == nil {
		sip.Servers = []SIPServer{}
	}
	return sip, nil
}

// DisableSIP turns SIP signaling off, puts the audio key exchange back to DTLS
// and leaves the other calling settings as they are. Meta keeps the registered servers, so SIP can be enabled again.
func (c *Client) DisableSIP(ctx context.Context) error {
	body := map[string]any{"calling": map[string]any{
		"sip":                        map[string]any{"status": "DISABLED"},
		"srtp_key_exchange_protocol": "DTLS",
	}}
	return c.do(ctx, http.MethodPost, c.PhoneNumberID+"/settings", body, nil)
}

// CallPermission is the answer of GET /{PHONE_NUMBER_ID}/call_permissions.
type CallPermission struct {
	Permission struct {
		Status         string `json:"status"`
		ExpirationTime int64  `json:"expiration_time,omitempty"`
	} `json:"permission"`
	Actions []struct {
		ActionName       string `json:"action_name"`
		CanPerformAction bool   `json:"can_perform_action"`
	} `json:"actions"`
}

// GetCallPermission reports whether the business may call a user.
func (c *Client) GetCallPermission(ctx context.Context, userWaID string) (*CallPermission, error) {
	var out CallPermission
	q := url.Values{"user_wa_id": {userWaID}}
	if err := c.do(ctx, http.MethodGet, c.PhoneNumberID+"/call_permissions?"+q.Encode(), nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// SendCallPermissionRequest sends the interactive call_permission_request message.
// It only works inside an open customer service window.
func (c *Client) SendCallPermissionRequest(ctx context.Context, to, bodyText string) (string, error) {
	interactive := map[string]any{
		"type":   "call_permission_request",
		"action": map[string]any{"name": "call_permission_request"},
	}
	if bodyText != "" {
		interactive["body"] = map[string]any{"text": bodyText}
	}
	var out struct {
		Messages []struct {
			ID string `json:"id"`
		} `json:"messages"`
	}
	err := c.do(ctx, http.MethodPost, c.PhoneNumberID+"/messages", map[string]any{
		"messaging_product": "whatsapp",
		"recipient_type":    "individual",
		"to":                to,
		"type":              "interactive",
		"interactive":       interactive,
	}, &out)
	if err != nil {
		return "", err
	}
	if len(out.Messages) > 0 {
		return out.Messages[0].ID, nil
	}
	return "", nil
}

// ---- Tech Provider (one app for many client WABAs) ----

// ExchangeCode trades the Embedded Signup "code" for a business integration
// system user access token of the client's WABA. The code expires in ~30 s.
func ExchangeCode(ctx context.Context, baseURL, version, appID, appSecret, code string) (string, error) {
	if version == "" {
		version = DefaultGraphVersion
	}
	if !ValidVersion(version) {
		return "", ErrInvalidVersion
	}
	if baseURL == "" {
		baseURL = DefaultGraphBaseURL
	}
	q := url.Values{"client_id": {appID}, "client_secret": {appSecret}, "code": {code}}
	c := &Client{BaseURL: baseURL, Version: version, HTTP: &http.Client{Timeout: 20 * time.Second}}
	var out struct {
		AccessToken string `json:"access_token"`
	}
	if err := c.doNoAuth(ctx, "oauth/access_token?"+q.Encode(), &out); err != nil {
		return "", err
	}
	if out.AccessToken == "" {
		return "", fmt.Errorf("graph api: code exchange returned no token")
	}
	return out.AccessToken, nil
}

func (c *Client) doNoAuth(ctx context.Context, path string, out any) error {
	saved := c.AccessToken
	c.AccessToken = ""
	defer func() { c.AccessToken = saved }()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.endpoint(path), nil)
	if err != nil {
		return withoutURL(err)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return withoutURL(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 300 {
		var wrap struct {
			Error *APIError `json:"error"`
		}
		if json.Unmarshal(raw, &wrap) == nil && wrap.Error != nil {
			wrap.Error.Status = resp.StatusCode
			return wrap.Error
		}
		return &APIError{Status: resp.StatusCode, Message: strings.TrimSpace(string(raw))}
	}
	return json.Unmarshal(raw, out)
}

// SubscribeApp subscribes the app that owns the token to the WABA's webhooks.
func (c *Client) SubscribeApp(ctx context.Context, wabaID string) error {
	return c.do(ctx, http.MethodPost, wabaID+"/subscribed_apps", map[string]any{}, nil)
}

// RegisterPhone registers the number on Cloud API with a two-step verification PIN.
func (c *Client) RegisterPhone(ctx context.Context, pin string) error {
	return c.do(ctx, http.MethodPost, c.PhoneNumberID+"/register", map[string]any{
		"messaging_product": "whatsapp", "pin": pin,
	}, nil)
}

// WebhookRoute tells where Meta delivers this number's webhooks. Meta uses the
// number's own URL first, then the WhatsApp Business Account's, then the app's.
type WebhookRoute struct {
	Source string `json:"source"` // phone_number | waba | app
	URL    string `json:"url"`
}

// GetWebhookRoute reads the callback URL currently in effect for the number.
func (c *Client) GetWebhookRoute(ctx context.Context) (WebhookRoute, error) {
	var out struct {
		Config struct {
			PhoneNumber string `json:"phone_number"`
			WABA        string `json:"whatsapp_business_account"`
			Application string `json:"application"`
		} `json:"webhook_configuration"`
	}
	if err := c.do(ctx, http.MethodGet, c.PhoneNumberID+"?fields=webhook_configuration", nil, &out); err != nil {
		return WebhookRoute{}, err
	}
	switch cfg := out.Config; {
	case cfg.PhoneNumber != "":
		return WebhookRoute{Source: "phone_number", URL: cfg.PhoneNumber}, nil
	case cfg.WABA != "":
		return WebhookRoute{Source: "waba", URL: cfg.WABA}, nil
	default:
		return WebhookRoute{Source: "app", URL: cfg.Application}, nil
	}
}

// SetWebhookOverride routes this phone number's webhooks to callbackURL instead of
// the app's default callback (Meta verifies it with verifyToken). An empty
// callbackURL removes the override.
func (c *Client) SetWebhookOverride(ctx context.Context, callbackURL, verifyToken string) error {
	cfg := map[string]any{"override_callback_uri": callbackURL, "verify_token": verifyToken}
	if callbackURL == "" {
		cfg = map[string]any{"override_callback_uri": ""}
	}
	return c.do(ctx, http.MethodPost, c.PhoneNumberID, map[string]any{"webhook_configuration": cfg}, nil)
}
