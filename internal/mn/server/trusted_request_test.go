package server

import (
	"net/http"
	"testing"
)

func TestTrustedRequestTakesTheRealIPFromLoopbackOnly(t *testing.T) {
	t.Parallel()
	handler := &Handler{opts: Options{TrustLoopbackHeaders: true}}

	fromProxy := &http.Request{RemoteAddr: "127.0.0.1:5555", Header: http.Header{"X-Real-Ip": {"203.0.113.7"}}}
	if got := sourceIP(handler.trustedRequest(fromProxy)); got != "203.0.113.7" {
		t.Errorf("loopback X-Real-IP = %q, want 203.0.113.7", got)
	}
	if fromProxy.RemoteAddr != "127.0.0.1:5555" {
		t.Errorf("the original request was mutated: %q", fromProxy.RemoteAddr)
	}

	fromPublic := &http.Request{RemoteAddr: "198.51.100.9:5555", Header: http.Header{"X-Real-Ip": {"203.0.113.7"}}}
	if got := sourceIP(handler.trustedRequest(fromPublic)); got != "198.51.100.9" {
		t.Errorf("public X-Real-IP was trusted: %q", got)
	}

	disabled := &Handler{}
	if got := sourceIP(disabled.trustedRequest(fromProxy)); got != "127.0.0.1" {
		t.Errorf("X-Real-IP was trusted with the option off: %q", got)
	}

	invalid := &http.Request{RemoteAddr: "127.0.0.1:5555", Header: http.Header{"X-Real-Ip": {"not-an-ip"}}}
	if got := sourceIP(handler.trustedRequest(invalid)); got != "127.0.0.1" {
		t.Errorf("invalid X-Real-IP changed the peer: %q", got)
	}
}
