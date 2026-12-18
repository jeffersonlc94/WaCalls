<div align="center">

# 📞 WaCalls (Go)

**Native WhatsApp voice calls in pure Go, straight from the browser.**
Built for native VoIP media, multi-account (multi-session) operation, and a modern browser client.

[![Go](https://img.shields.io/badge/Go-1.26+-00ADD8?logo=go&logoColor=white)](https://go.dev)
[![React](https://img.shields.io/badge/React-19-61DAFB?logo=react&logoColor=black)](https://react.dev)
[![whatsmeow](https://img.shields.io/badge/whatsmeow-VoIP-25D366?logo=whatsapp&logoColor=white)](https://github.com/tulir/whatsmeow)
[![pion](https://img.shields.io/badge/pion-WebRTC-FF6B6B)](https://github.com/pion/webrtc)
[![License](https://img.shields.io/badge/license-MIT-blue.svg)](#license)

[Overview](#overview) · [Architecture](#architecture) · [Quick Start](#quick-start) · [API](#api) · [Security](#security)

</div>

---

## Overview

WaCalls pairs one or more WhatsApp accounts via **QR code** and lets you **place and
receive 1:1 voice calls** from any browser on the LAN. The browser microphone is sent
as **raw 16 kHz PCM over a WebRTC data channel** to the Go server, which encodes it with
Meta's **MLow** codec and injects the media into WhatsApp's **SRTP relay** mesh — and the
reverse path brings the peer's audio back to the browser.

The entire VoIP stack runs **natively in pure Go**: the MLow voice codec, **RTP/SRTP**
packetization, **STUN**, the **WebRTC/SCTP relay** transport and the `<call>` signaling,
integrated with [**whatsmeow**](https://github.com/tulir/whatsmeow) and served to a
**React 19** client. There is **no cgo and no native DLL** — the MLow codec is a vendored
pure-Go package, so a plain `go build` produces a self-contained binary with live audio.

Multiple WhatsApp accounts can be paired and operated side by side, each with its own
pairing QR, connection status, and history. A single account can also run **several
concurrent 1:1 calls** at once — one per browser operator — routed independently by call ID.

> **Status:** stable. Outgoing and incoming 1:1 calls reach `ACTIVE` with bidirectional
> audio, and a single account can hold several of them concurrently. Sessions persist in
> `wacalls.db` (pure-Go SQLite).
>
> **Note on incoming calls and max-calls-per-session:** When the configured call limit is
> reached and a new incoming call arrives, the WaCalls device does NOT send a reject
> stanza to the caller. This allows other devices linked to the same WhatsApp account
> (e.g., the phone) to continue ringing and accept the call normally.

### Two ways to connect a number

| | QR code (linked device) | Official API (WABA / Cloud API) |
|---|---|---|
| Pairing | Scan a QR in WhatsApp → Linked devices | Phone number ID + access token |
| Signaling | `<call>` stanzas over whatsmeow | Graph API `POST /{phone-number-id}/calls` + `calls` webhook |
| Media | MLow over WhatsApp SRTP relays | WebRTC (ICE + DTLS-SRTP, Opus) relayed by the server |
| Outgoing calls | Any number | Needs the user's call permission |

Both kinds live side by side in the same sidebar, share the dialer, incoming-call modal,
call cards, history and the same `/api/sessions/{sid}/calls/...` routes.
See [Official WhatsApp Cloud API (WABA)](#official-whatsapp-cloud-api-waba).

---

## Architecture

```
┌──────────────────────────────────────────────────────────────────────────┐
│                          BROWSER (React client)                            │
│   mic + speaker  ·  WebRTC data channel (16 kHz PCM)  ·  HTTP + SSE         │
└───────────────────────────────┬──────────────────────────────────────────┘
                                 │  POST /api/sessions/{sid}/calls/{id}/webrtc  (SDP)
                                 │  GET  /api/events                            (SSE)
                                 ▼
┌──────────────────────────── GO SERVER (cmd/server) ────────────────────────┐
│  SessionManager   registry of accounts (client + CallManager + bridge)     │
│  Broker           SSE hub (sessions, auth, call lifecycle fan-out)          │
│  Bridge           pion WebRTC bridge (16 kHz PCM data channel ⇄ call core)  │
│                                                                            │
│  internal/wa      VoipSocket adapter over whatsmeow                        │
│  internal/voip    call · signaling · media · transport · core · wanode     │
└───────────────┬──────────────────────────────────────┬────────────────────┘
                │ <call> signaling (Signal/USync)       │ SRTP media
                ▼                                        ▼
        ┌───────────────┐                    ┌──────────────────────┐
        │  WhatsApp WS  │                    │   WhatsApp relay      │
        │  (whatsmeow)  │                    │  (SRTP over SCTP/DC)  │
        └───────────────┘                    └──────────────────────┘
```

### Layout

| Path | Responsibility |
|---|---|
| `cmd/server` | HTTP/SSE broker, session manager + store, WebRTC bridge, process lifecycle |
| `internal/wa` | `VoipSocket` — sends/receives `<call>` stanzas via whatsmeow |
| `internal/voip/core` | Domain types, constants, the `VoipSocket` interface |
| `internal/voip/wanode` | Shared WhatsApp-node and JID helpers |
| `internal/voip/media` | MLow codec (vendored pure-Go `mlow/`), RTP, SRTP, SSRC, PCM helpers, key derivation |
| `internal/voip/transport` | SCTP relay, STUN, subscription encoding |
| `internal/voip/signaling` | `<call>` stanza build/parse, call-key crypto, relay-ack parsing |
| `internal/voip/call` | `CallManager` — orchestrates a single call end to end |
| `client/` | React 19 + Vite + Tailwind v4 + shadcn/ui (dialer, call cards, sessions, history) |

---

## How a call flows

The core is `internal/voip/call.CallManager`, which drives a call end to end. Outgoing
call sequence:

```
1. POST .../calls            → CallManager.StartCall(peerJid)
                               generates a callID, builds the <call> offer, sends it

2. Browser opens WebRTC      → POST .../calls/{id}/webrtc (SDP offer)
                               the bridge answers with an SDP answer (pion)

3. Peer accepts              → events.CallAccept → HandleCallAccept
                               server receives <relay> + hop-by-hop keys

4. Relay transport           → STUN binding/allocate on WhatsApp relays
                               ICE + DTLS + SCTP DataChannel connect (pion)

5. SRTP media flowing        → state goes ACTIVE
   ├── uplink   (you → peer): browser 16 kHz PCM (data channel) → MLow encode → SRTP → relay
   └── downlink (peer → you): relay → SRTP → MLow decode → 16 kHz PCM (data channel) → browser

6. Teardown                  → DELETE .../calls/{id} or events.CallTerminate
                               CallManager.EndCall + bridge cleanup
```

Each protocol step (hop-by-hop SRTP key derivation, RTP packetization at `PT=120`/16 kHz,
STUN relay registration, relay-ack and `<call>` stanza parsing) is implemented and covered
by tests in `internal/voip` (`go test ./...`).

---

## Media transport (WebRTC / WebSocket)

Each browser leg carries raw PCM16 (mono, 16 kHz) either over a WebRTC data
channel (default) or over a WebSocket at
`GET /api/sessions/{sid}/calls/{id}/ws` (subprotocol `pcm16`).

Selection order (`client/src/lib/transport.ts`):

1. `?transport=ws|webrtc` in the panel URL
2. `localStorage["wacalls.transport"]`
3. `WACALLS_DEFAULT_TRANSPORT`, injected into `index.html` by the server as
   `window.__WACALLS_DEFAULT_TRANSPORT`
4. `auto` (default)

`auto` opens WebRTC and, if ICE does not connect within 6 s (UDP blocked by a
proxy or firewall), closes it and falls back to the WebSocket, which traverses
any HTTP reverse proxy on 443 and needs no media port. Forcing a mode disables
the fallback.

To pin the reliable transport per instance, set:

```
WACALLS_DEFAULT_TRANSPORT=websocket
```

Values: `websocket`/`ws`, `webrtc`, `auto`. The value is read whenever
`index.html` is served (and `index.html` is served with `Cache-Control:
no-cache`), so reload the panel after changing it.

### Short-lived media ticket (optional)

Besides `X-API-Key`/`?apiKey=`, the WebSocket route also accepts a short-lived
ticket, so a backend that already authorized the operator can hand the browser
a credential that never reveals the API key:

```
POST /api/sessions/{sid}/calls/{id}/ws-ticket   (requires the API key)
→ { "ticket": "...", "expires_in": 60 }

GET  /api/sessions/{sid}/calls/{id}/ws?ticket=...   (subprotocol pcm16)
```

The ticket is HMAC-SHA256-signed with a key derived from `WACALLS_API_KEY`,
scoped to one `sid` + `callId` and valid for 60 s. It only authorizes opening
the socket — the call must still exist in the session registry. `?apiKey=`
stays supported for existing integrations, and no other `/api/*` route accepts
tickets.

Limits of the WebSocket transport:

- Audio only (no video), like the panel itself.
- TCP ordering/integrity only while the socket lives: there is no
  application-level retransmission, send queue or automatic reconnect. If the
  socket drops, the server ends the call (same as a dead WebRTC bridge).
- Frames captured while the socket is not `OPEN` are dropped (a warning is
  logged once); downlink writes are blocking, so a slow consumer applies TCP
  backpressure instead of growing a buffer.
- It still depends on the server and the network path; idle proxy timeouts are
  countered with WebSocket pings every 20 s.

## Call recording

Recording is **on by default** — no extra configuration is required. Each call is
encoded server-side to a stereo **MP3** (left = operator/browser mic, right = peer),
sampled at 16 kHz with the pure-Go [hostfog/mp3](https://github.com/hostfog/mp3)
encoder (no cgo, no ffmpeg, so the plain `go build` stays self-contained).

- The two legs are tapped in parallel (`OnOperatorAudio` / `OnPeerAudio`); feeding
  the recorder never blocks or delays the live media path.
- Files are written to `<record-dir>/<session>/<callId>.mp3` (default
  `<db dir>/recordings`, i.e. `/data/recordings` in Docker via the `/data` volume).
- Each file is **deleted automatically 60 minutes after creation** (`-record-ttl`).
- Disable globally with `-record=false` (or `WACALLS_RECORD=false`). A call can
  also opt out per request with `"record": false` in `POST .../calls`; omitting
  the field follows the server default. The panel's record toggle defaults to on.

Download with the normal API key:

```
GET /api/sessions/{sid}/calls/{id}/recording      (X-API-Key or ?apiKey=)
→ 200 audio/mpeg          # attachment; filename="<callId>.mp3"
→ 404                     # unknown session, unknown call or expired file
```

The lookup is scoped by `(sid, callId)`, so a recording can only be fetched
under the session that produced it. Like the rest of the API, there is no
per-user authorization — anyone with the API key can download.

## Official WhatsApp Cloud API (WABA)

A Cloud API session connects a WhatsApp Business number through Meta's official
[Calling API](https://developers.facebook.com/docs/whatsapp/cloud-api/calling) using a
token, instead of a QR code. In the UI: **Official API (WABA)** in the sidebar.

```
WhatsApp user ⇄ Meta (WebRTC, Opus) ⇄ WaCalls server (pion relay) ⇄ browser operator (WebRTC, Opus)
                  ▲                         │
  calls webhook ──┘                         └── Graph API: connect / pre_accept / accept / reject / terminate
```

The server keeps the Meta media leg itself and forwards Opus RTP to the operator's
browser without transcoding, so the browser never talks to Meta directly.

**Incoming (user-initiated) call:** the `calls` webhook brings `event: connect` with an
SDP offer → WaCalls answers it, sends `pre_accept` at once and rings the operators →
on *Accept* it sends `accept` (same SDP) and starts forwarding the microphone →
`event: terminate` (or *End call* → `terminate`) closes it.

**Outgoing (business-initiated) call:** WaCalls creates an SDP offer and sends
`connect` → the `calls` webhook returns the SDP answer → `statuses` `RINGING` /
`ACCEPTED` / `REJECTED` drive the call card. The user must have granted call
permission (send a request from the panel; error `138006` means no permission).

### Setup

1. In Meta's App dashboard, have a Cloud API number with a system-user token
   (`whatsapp_business_messaging`, plus `whatsapp_business_management` for settings).
2. In WaCalls: **Official API (WABA)** → phone number ID, token, app secret.
   The token is validated against the Graph API before the account is saved.
3. Webhook: in *WhatsApp → Configuration* set the callback URL shown in the panel
   (`https://<your-host>/webhook/waba/<sid>`, or `/webhook/waba` for all numbers routed
   by `phone_number_id`) and its verify token, then subscribe to **`calls`** (and
   `messages` for call-permission replies). Meta needs a public HTTPS URL: put WaCalls
   behind a reverse proxy/tunnel.
4. Panel → **Enable calling** (`POST /{phone-number-id}/settings`).

### Tech Provider mode (one app, many clients)

When you are a Meta **Tech Provider** and clients connect their numbers through *your*
app, choose **My Tech Provider app** in *New session · Official API*:

- Configure the app once (building icon next to the button): App ID, App secret,
  Embedded Signup configuration ID, public URL and verify token. The app secret
  verifies the signature of every client's webhook.
- **Embedded Signup** (*Connect with Facebook*): the client logs in, picks their WABA and
  number; WaCalls exchanges the code for the client's business token
  (`/oauth/access_token`), subscribes your app to the WABA (`/{waba-id}/subscribed_apps`)
  and, with a PIN, registers the number (`/{phone-number-id}/register`). The page's
  domain must be in the app's *Allowed domains for the JavaScript SDK* (HTTPS).
- **Already onboarded** numbers: paste the phone number ID and the token your platform has.
- Webhooks: point the app webhook to `https://<public-url>/webhook/waba` (routed by
  `phone_number_id`) and set *Forward webhooks to* your platform — numbers without a
  WaCalls session are relayed too. Or keep the app webhook on your platform and use
  *Route this number's webhooks to WaCalls* in a session panel (phone-number
  `webhook_configuration.override_callback_uri`).

**Client's own app** keeps the per-session token + app secret flow described above.

### When another system already receives your webhooks

Meta allows one webhook URL per app. Either:

- **WaCalls first:** point Meta at WaCalls and set **Forward webhooks to** — WaCalls
  relays every raw payload (with its `X-Hub-Signature-256`) to your system; or
- **Your system first:** keep Meta pointed at your system and have it POST the raw
  payload of the `calls` field (and permission replies) to
  `/webhook/waba/<sid>` with header `X-WaCalls-Token: <verify token>`, or forward
  Meta's original signature header.

Webhook auth: a valid Meta signature (when the app secret is set) **or** the session's
verify token in `X-WaCalls-Token` / `?token=`. Without an app secret unsigned payloads are
accepted — only for trusted networks.

### Limits

Cloud API calls use an Opus audio track over WebRTC. Hold, transfer, pickup, recording and
the WebSocket transport work only on QR sessions; those routes answer `501` here.

### Media / NAT

The Meta leg is a full ICE agent; Meta's side is reachable publicly, so outbound
connectivity is enough in most networks. Flags: `-waba-stun` (default Google STUN, empty
to disable) and `-waba-public-ip` for 1:1 NAT hosts (cloud VMs).

### WABA API

| Method | Route | Purpose |
|---|---|---|
| `POST` | `/api/waba/sessions` | Create a Cloud API session (`{ name, phone_number_id, access_token, app_secret?, verify_token?, waba_id?, graph_version?, forward_url? }`) |
| `GET` | `/api/waba/sessions/{sid}` | Config (secrets masked) and webhook path |
| `PUT` | `/api/waba/sessions/{sid}` | Update config (empty token/secret = keep) |
| `POST` | `/api/waba/sessions/{sid}/validate` | Re-validate the token |
| `GET` | `/api/waba/sessions/{sid}/settings` | Phone number settings from Meta |
| `POST` | `/api/waba/sessions/{sid}/calling` | Enable/disable calling (`{ enabled }`) |
| `GET` | `/api/waba/sessions/{sid}/sip` | SIP status and the provider servers registered on the number |
| `POST` | `/api/waba/sessions/{sid}/sip/disable` | Disable SIP (Meta refuses Graph API calls while it is enabled) and set the audio key exchange back to DTLS (with SDES the calls have no ICE) |
| `GET` | `/api/waba/sessions/{sid}/permission?phone=` | User call permission |
| `POST` | `/api/waba/sessions/{sid}/permission-request` | Send `call_permission_request` (`{ phone, body }`); answers `{ already_permitted: true }` when the user already allowed calls |
| `GET/PUT` | `/api/waba/app` | Tech Provider app settings (secret masked) |
| `POST` | `/api/waba/embedded-signup` | Finish Embedded Signup (`{ code, waba_id, phone_number_id, name, pin? }`) |
| `POST` | `/api/waba/sessions/{sid}/subscribe` | Subscribe the app to the session's WABA |
| `GET` | `/api/waba/sessions/{sid}/webhook-route` | Callback URL in effect for this number (`{ source: phone_number \| waba \| app, url }`) |
| `POST` | `/api/waba/sessions/{sid}/webhook-override` | Route this number's webhooks to WaCalls (`{ remove? , callback_url? }`) |
| `GET/POST` | `/webhook/waba[/{sid}]` | Meta webhook (verification + events) |

`DELETE /api/sessions/{sid}`, `logout` (drop calls, stop ringing) and `pair`
(re-validate token) also work on Cloud API sessions.

---

## Requirements

- **Go 1.26+**
- **Node 22+** and **npm** (only to build/run the React client)

No C compiler, cgo, or native libraries are required — the MLow codec is vendored
pure Go (`internal/voip/media/mlow`).

---

## Quick Start

```bash
# clone and enter the project
git clone <repo-url> wacalls-go
cd wacalls-go

# Go dependencies
go mod download

# React client dependencies
cd client && npm install && cd ..
```

### Run

```bash
go run ./cmd/server -addr :8080          # add -debug for verbose logs
```

Live audio works out of the box — the MLow codec is pure Go, so a plain build
includes it. No build tags, no `CGO_ENABLED`, no DLLs.

Open `http://localhost:8080`, click **New session**, and scan the QR shown in the browser
(it is also printed in the terminal) with **WhatsApp → Linked devices**. Add more accounts
the same way and switch between them in the sidebar.

### React client in dev mode

```bash
cd client
npm run dev      # Vite on :5173, proxies /api → http://localhost:8080
```

For production, build the static client and serve it from the Go server:

```bash
cd client && npm run build && cd ..
go run ./cmd/server -static client/dist -addr :8080
```

### Server flags

| Flag | Default | Meaning |
|---|---|---|
| `-addr` | `:8080` | HTTP listen address |
| `-db` | `wacalls.db` | SQLite session database path |
| `-static` | `client/dist` | Static client directory (optional) |
| `-debug` | `false` | Verbose logging (includes whatsmeow's internal log) |
| `-max-calls-per-session` | `1` | Max concurrent calls per session (`0` = unlimited) |
| `-record` | `true` | Record calls by default (also `WACALLS_RECORD`; `-record=false` disables) |
| `-record-dir` | `<db dir>/recordings` | Directory for call recordings (also `WACALLS_RECORD_DIR`) |
| `-record-ttl` | `60m` | Retention before each recording is deleted (also `WACALLS_RECORD_TTL`) |
| `-wa-version-url` | WuzAPI sources | Comma-separated `waversion.json` sources (also `WACALLS_WA_VERSION_URL`) |
| `-waba-stun` | Google STUN | STUN/TURN URLs for the Cloud API media leg (also `WACALLS_WABA_STUN`; empty = none) |
| `-waba-public-ip` | — | Public IPs announced on the Cloud API media leg (also `WACALLS_WABA_PUBLIC_IP`) |
| `-waba-ports` | any | UDP port range for the Cloud API media leg (also `WACALLS_WABA_PORTS`) |

#### WhatsApp Web version

Before every connect/pairing, WaCalls fetches the current WhatsApp Web version from the
same sources used by WuzAPI and applies it with `store.SetWAVersion()`. The result is
cached for 24h. The remote version is only applied when it is newer than the version
embedded in whatsmeow; if every source fails, the embedded version is kept and the
server logs a warning (a fetch failure never aborts startup or the connection).

### Docker

Put your settings in a `.env` file next to `docker-compose.yml` (it is git-ignored):

```
WACALLS_API_KEY=<a long random key>   # empty = a new key is generated and logged on each start
WACALLS_PUBLIC_IP=auto                # 127.0.0.1 when testing on your own computer
```

```bash
docker compose up -d --build                 # UI on http://localhost:8082
docker compose --profile tunnel up -d        # + public HTTPS for /webhook/waba only
docker compose logs tunnel                   # shows https://<random>.trycloudflare.com
```

---

## API

All routes are session-scoped. Events stream over a single SSE channel, tagged with the
originating `sessionId`.

| Method | Route | Purpose |
|---|---|---|
| `GET` | `/api/sessions` | List accounts (id, name, jid, status, paired) |
| `POST` | `/api/sessions` | Create an account and begin QR pairing |
| `DELETE` | `/api/sessions/{sid}` | Log out and remove an account |
| `POST` | `/api/sessions/{sid}/logout` | Disconnect an account (keep it for re-pairing) |
| `POST` | `/api/sessions/{sid}/pair` | Re-pair an account (emit a fresh QR) |
| `POST` | `/api/sessions/{sid}/calls` | Start an outgoing call (`{ phone, duration_ms?, record? }`) |
| `POST` | `/api/sessions/{sid}/calls/{id}/webrtc` | Exchange the browser WebRTC SDP |
| `POST` | `/api/sessions/{sid}/calls/{id}/accept` | Accept an incoming call |
| `POST` | `/api/sessions/{sid}/calls/{id}/reject` | Reject an incoming call |
| `DELETE` | `/api/sessions/{sid}/calls/{id}` | End an active call |
| `GET` | `/api/sessions/{sid}/calls/{id}/recording` | Download the call recording (MP3) |
| `GET` | `/api/sessions/{sid}/history` | Recent call history (up to 50 records) |
| `GET` | `/api/sessions/{sid}/proxy` | Get the channel's proxy config (password masked) |
| `POST` | `/api/sessions/{sid}/proxy` | Save proxy config and reconnect the channel |
| `POST` | `/api/sessions/{sid}/proxy/test` | Test proxy reachability without saving |
| `GET` | `/api/events` | Server-sent events (sessions, auth, call lifecycle) |

### Proxy

Each channel can route its WhatsApp connections (websocket + media) through an
**HTTP**, **HTTPS**, or **SOCKS5** proxy, independent per channel. The proxy is
applied when the whatsmeow client is created — so saving a new proxy disconnects
and reconnects the channel. **Hang up active calls before changing the proxy**
(the server returns `409` otherwise).

Persisted columns on the `sessions` table (added idempotently on first boot —
no manual migration needed):

| Column | Type | Notes |
|---|---|---|
| `proxy_enabled` | INTEGER | `0`/`1` |
| `proxy_type` | TEXT | `HTTP` / `HTTPS` / `SOCKS5` |
| `proxy_host` | TEXT | required when enabled |
| `proxy_port` | INTEGER | 1–65535 |
| `proxy_username` | TEXT | optional |
| `proxy_password` | TEXT | stored in plaintext (same as whatsmeow keys); **never returned** |

The password is **never** exposed: `GET …/proxy` and `SessionInfo.proxy` return
`proxyPassword` as `""` plus `proxySet` (`true` if a password is stored). Leave the
password blank on save to **preserve** the current one.

#### POST `/api/sessions/{sid}/proxy` — save

```json
{
  "proxyEnabled": true,
  "proxyType": "SOCKS5",
  "proxyHost": "proxy.meudominio.com",
  "proxyPort": 1080,
  "proxyUsername": "usuario",
  "proxyPassword": "senha"
}
```

Returns `{"ok": true}` and reconnects. Codes: `200`, `400` (invalid config),
`404` (no session), `409` (active calls), `500`.

#### POST `/api/sessions/{sid}/proxy/test` — test (no save)

Body: the same `ProxyConfig` above, plus optional `timeoutMs` (default 10000,
max 30000). An empty body tests the persisted config. The backend does a short
HTTPS `GET` through the proxy (SOCKS5 via `golang.org/x/net/proxy`) to fetch the
exit IP — it does **not** boot a whatsmeow client.

Response:

```json
{ "success": true, "latencyMs": 123, "exitIP": "203.0.113.5", "errorCategory": "" }
```

On failure `success` is `false` and `errorCategory` is one of: `timeout`,
`auth`, `host_invalid`, `scheme_invalid`, `connection_failed`, `http_error`,
`invalid`, `unknown`. Codes: `200` (always — the body carries success/failure),
`400` (invalid config), `404` (no session).

---

## Tests

```bash
go test ./...                 # media stack: SRTP, STUN, RTP, relay-ack, codec, state, proxy
cd client && npm run build    # client type-check + production build
```

Proxy probe tests hit live proxies and are gated behind a build tag + env so the
default suite never flakes offline:

```bash
WACALLS_PROXY_NETTEST=1 WACALLS_TEST_PROXY_HTTP=http://user:pass@host:port \
  go test -tags=proxynet ./cmd/server/ -run TestProbe -v
```

---

## Security

The API has **no authentication** — anyone with HTTP access can create accounts, place
calls, and read history. **Run it only on a trusted LAN.** `wacalls.db` holds WhatsApp
session credentials (secrets) and Cloud API access tokens / app secrets: **do not commit it**
and keep it protected. The `/webhook/waba` routes must be reachable by Meta (public HTTPS);
expose only those paths, not `/api`.

---

## Contributors

This project builds on the work of:

<div align="center">

<a href="https://github.com/jotadev66"><img src="https://github.com/jotadev66.png" width="72" height="72" style="border-radius:50%" alt="jotadev66"/></a>
<a href="https://github.com/jobasfernandes"><img src="https://github.com/jobasfernandes.png" width="72" height="72" style="border-radius:50%" alt="jobasfernandes"/></a>
<a href="https://github.com/edgardmessias"><img src="https://github.com/edgardmessias.png" width="72" height="72" style="border-radius:50%" alt="edgardmessias"/></a>
<a href="https://github.com/w3nder"><img src="https://github.com/w3nder.png" width="72" height="72" style="border-radius:50%" alt="w3nder"/></a>

[**@jotadev66**](https://github.com/jotadev66) · [**@jobasfernandes**](https://github.com/jobasfernandes) · [**@edgardmessias**](https://github.com/edgardmessias) · [**@w3nder**](https://github.com/w3nder)

</div>

---

## Acknowledgements

- [**whatsmeow**](https://github.com/tulir/whatsmeow) — Go WhatsApp Web protocol library
- [**pion/webrtc**](https://github.com/pion/webrtc) — pure-Go WebRTC stack (ICE + DTLS + SCTP)
- [**whatsapp-rust**](https://github.com/oxidezap/whatsapp-rust) — reference MLow codec implementation (ported to the vendored pure-Go `internal/voip/media/mlow`)
- [**zapo**](https://github.com/w3nder/zapo) — VoIP media-stack reference

---

## License

[MIT](./LICENSE)
