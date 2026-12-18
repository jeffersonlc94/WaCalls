package main

import (
	"strconv"
	"strings"

	"github.com/pion/webrtc/v4"
)

// Browser-leg network settings shared by the QR bridge and the WABA relay.
// With no flags set they keep pion's defaults; in Docker they pin a published
// UDP port range and announce a reachable IP (e.g. 127.0.0.1) to the browser.
var browserWebRTC = webrtc.NewAPI()

func splitList(s string) []string {
	var out []string
	for _, x := range strings.Split(s, ",") {
		if x = strings.TrimSpace(x); x != "" {
			out = append(out, x)
		}
	}
	return out
}

func parsePortRange(s string) (uint16, uint16) {
	lo, hi, ok := strings.Cut(strings.TrimSpace(s), "-")
	if !ok {
		return 0, 0
	}
	a, err1 := strconv.Atoi(strings.TrimSpace(lo))
	b, err2 := strconv.Atoi(strings.TrimSpace(hi))
	if err1 != nil || err2 != nil || a <= 0 || b < a || b > 65535 {
		return 0, 0
	}
	return uint16(a), uint16(b)
}

func setBrowserWebRTC(ports, browserIPs string) {
	se := webrtc.SettingEngine{}
	if lo, hi := parsePortRange(ports); lo > 0 {
		_ = se.SetEphemeralUDPPortRange(lo, hi)
	}
	if ips := splitList(browserIPs); len(ips) > 0 {
		se.SetNAT1To1IPs(ips, webrtc.ICECandidateTypeHost)
	}
	browserWebRTC = webrtc.NewAPI(webrtc.WithSettingEngine(se))
}

func browserAPI() *webrtc.API { return browserWebRTC }
