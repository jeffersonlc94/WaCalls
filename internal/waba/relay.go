package waba

import (
	"errors"
	"io"
	"log/slog"
	"sync"
	"sync/atomic"

	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4"
)

// RelayConfig configures the WebRTC legs used for Cloud API calls.
type RelayConfig struct {
	// ICEServers are used by the Meta leg (STUN helps when the server is behind NAT).
	ICEServers []webrtc.ICEServer
	// PublicIPs, when set, are announced as host candidates (1:1 NAT, e.g. a cloud VM).
	PublicIPs []string
	// BrowserSettings, when set, provides the network settings of the operator's
	// browser leg (announced IP, fixed UDP/TCP port) shared with the QR bridge.
	BrowserSettings func() webrtc.SettingEngine
	// PortMin/PortMax restrict the UDP ports used by the Meta leg (0 = any).
	PortMin, PortMax uint16
}

// Relay forwards Opus RTP between two WebRTC peer connections:
//
//	Meta (WhatsApp Cloud API) ⇄ WaCalls server ⇄ browser operator
//
// No transcoding: both legs negotiate Opus, so packets are forwarded as is.
// The Meta leg is owned by the server and lives for the whole call; the browser
// leg is attached when an operator takes the call and can be replaced.
type Relay struct {
	cfg RelayConfig
	log *slog.Logger

	meta      *webrtc.PeerConnection
	toMeta    *webrtc.TrackLocalStaticRTP // browser mic → Meta
	toBrowser *webrtc.TrackLocalStaticRTP // Meta audio → browser

	mu      sync.Mutex
	browser *webrtc.PeerConnection

	uplink atomic.Bool // forward browser audio to Meta only once the call is accepted
	closed atomic.Bool

	// OnMetaState fires on Meta leg connection state changes.
	OnMetaState func(webrtc.PeerConnectionState)
	// OnBrowserGone fires when the browser leg fails or closes.
	OnBrowserGone func()
}

func newAPI(cfg RelayConfig, browser bool) (*webrtc.API, error) {
	me := &webrtc.MediaEngine{}
	if err := me.RegisterCodec(webrtc.RTPCodecParameters{
		RTPCodecCapability: webrtc.RTPCodecCapability{
			MimeType: webrtc.MimeTypeOpus, ClockRate: 48000, Channels: 2,
			SDPFmtpLine: "minptime=10;useinbandfec=1",
		},
		PayloadType: 111,
	}, webrtc.RTPCodecTypeAudio); err != nil {
		return nil, err
	}
	se := webrtc.SettingEngine{}
	if browser {
		if cfg.BrowserSettings != nil {
			se = cfg.BrowserSettings()
		}
		return webrtc.NewAPI(webrtc.WithMediaEngine(me), webrtc.WithSettingEngine(se)), nil
	}
	if len(cfg.PublicIPs) > 0 {
		se.SetNAT1To1IPs(cfg.PublicIPs, webrtc.ICECandidateTypeHost)
	}
	if cfg.PortMin > 0 && cfg.PortMax >= cfg.PortMin {
		if err := se.SetEphemeralUDPPortRange(cfg.PortMin, cfg.PortMax); err != nil {
			return nil, err
		}
	}
	return webrtc.NewAPI(webrtc.WithMediaEngine(me), webrtc.WithSettingEngine(se)), nil
}

func opusTrack(id string) (*webrtc.TrackLocalStaticRTP, error) {
	return webrtc.NewTrackLocalStaticRTP(
		webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeOpus, ClockRate: 48000, Channels: 2},
		id, "wacalls",
	)
}

// NewRelay creates the Meta leg (not yet negotiated).
func NewRelay(cfg RelayConfig, log *slog.Logger) (*Relay, error) {
	api, err := newAPI(cfg, false)
	if err != nil {
		return nil, err
	}
	pc, err := api.NewPeerConnection(webrtc.Configuration{ICEServers: cfg.ICEServers})
	if err != nil {
		return nil, err
	}
	toMeta, err := opusTrack("to-meta")
	if err != nil {
		pc.Close()
		return nil, err
	}
	toBrowser, err := opusTrack("to-browser")
	if err != nil {
		pc.Close()
		return nil, err
	}
	r := &Relay{cfg: cfg, log: log, meta: pc, toMeta: toMeta, toBrowser: toBrowser}

	sender, err := pc.AddTrack(toMeta)
	if err != nil {
		pc.Close()
		return nil, err
	}
	go drainRTCP(sender)

	pc.OnTrack(func(t *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
		log.Debug("waba meta track", "codec", t.Codec().MimeType)
		go r.pump(t, r.toBrowser, nil)
	})
	pc.OnConnectionStateChange(func(s webrtc.PeerConnectionState) {
		log.Debug("waba meta leg state", "state", s.String())
		if cb := r.OnMetaState; cb != nil {
			cb(s)
		}
	})
	return r, nil
}

func drainRTCP(s *webrtc.RTPSender) {
	buf := make([]byte, 1500)
	for {
		if _, _, err := s.Read(buf); err != nil {
			return
		}
	}
}

func (r *Relay) pump(src *webrtc.TrackRemote, dst *webrtc.TrackLocalStaticRTP, gate *atomic.Bool) {
	for {
		pkt, _, err := src.ReadRTP()
		if err != nil {
			if !errors.Is(err, io.EOF) && !r.closed.Load() {
				r.log.Debug("waba relay read ended", "err", err)
			}
			return
		}
		if gate != nil && !gate.Load() {
			continue
		}
		// Header extension IDs are negotiated per leg, so they are dropped rather
		// than forwarded with IDs the other leg never agreed to.
		h := pkt.Header
		h.Extension = false
		h.Extensions = nil
		h.ExtensionProfile = 0
		if err := dst.WriteRTP(&rtp.Packet{Header: h, Payload: pkt.Payload}); err != nil && errors.Is(err, io.ErrClosedPipe) {
			return
		}
	}
}

func gather(pc *webrtc.PeerConnection, desc webrtc.SessionDescription) (string, error) {
	done := webrtc.GatheringCompletePromise(pc)
	if err := pc.SetLocalDescription(desc); err != nil {
		return "", err
	}
	<-done
	return pc.LocalDescription().SDP, nil
}

// AnswerMetaOffer applies Meta's SDP offer (user-initiated call) and returns the
// full (non-trickle) SDP answer for pre_accept/accept.
func (r *Relay) AnswerMetaOffer(offer string) (string, error) {
	if err := r.meta.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: offer}); err != nil {
		return "", err
	}
	ans, err := r.meta.CreateAnswer(nil)
	if err != nil {
		return "", err
	}
	return gather(r.meta, ans)
}

// CreateMetaOffer builds the SDP offer for a business-initiated "connect".
func (r *Relay) CreateMetaOffer() (string, error) {
	offer, err := r.meta.CreateOffer(nil)
	if err != nil {
		return "", err
	}
	return gather(r.meta, offer)
}

// ApplyMetaAnswer applies Meta's SDP answer (business-initiated call webhook).
func (r *Relay) ApplyMetaAnswer(answer string) error {
	if r.meta.RemoteDescription() != nil {
		return nil
	}
	return r.meta.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: answer})
}

// EnableUplink starts forwarding the operator's microphone to Meta.
func (r *Relay) EnableUplink() { r.uplink.Store(true) }

// AttachBrowser negotiates the browser leg from the browser's SDP offer (it must
// carry one audio track) and returns the SDP answer. A previous browser leg is closed.
func (r *Relay) AttachBrowser(offer string) (string, error) {
	api, err := newAPI(r.cfg, true)
	if err != nil {
		return "", err
	}
	pc, err := api.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		return "", err
	}
	if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: offer}); err != nil {
		pc.Close()
		return "", err
	}
	sender, err := pc.AddTrack(r.toBrowser)
	if err != nil {
		pc.Close()
		return "", err
	}
	go drainRTCP(sender)

	pc.OnTrack(func(t *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
		go r.pump(t, r.toMeta, &r.uplink)
	})
	pc.OnConnectionStateChange(func(s webrtc.PeerConnectionState) {
		if s == webrtc.PeerConnectionStateFailed || s == webrtc.PeerConnectionStateClosed {
			r.mu.Lock()
			current := r.browser == pc
			r.mu.Unlock()
			if current && !r.closed.Load() && r.OnBrowserGone != nil {
				r.OnBrowserGone()
			}
		}
	})

	ans, err := pc.CreateAnswer(nil)
	if err != nil {
		pc.Close()
		return "", err
	}
	sdp, err := gather(pc, ans)
	if err != nil {
		pc.Close()
		return "", err
	}

	r.mu.Lock()
	old := r.browser
	r.browser = pc
	r.mu.Unlock()
	if old != nil {
		_ = old.Close()
	}
	return sdp, nil
}

// Close tears down both legs.
func (r *Relay) Close() {
	if r.closed.Swap(true) {
		return
	}
	r.mu.Lock()
	b := r.browser
	r.browser = nil
	r.mu.Unlock()
	if b != nil {
		_ = b.Close()
	}
	_ = r.meta.Close()
}
