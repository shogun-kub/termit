package web_test

import (
	"strings"
	"testing"

	"github.com/shogun-kub/termit/internal/mn/web"
)

func spec() web.SiteSpec {
	return web.SiteSpec{
		Domain:         "mn.example.com",
		BackendAddr:    "127.0.0.1:9443",
		ACMEWebroot:    "/var/www/termit/mn-acme",
		AccessLog:      "/var/log/nginx/termit-mn.access.log",
		ErrorLog:       "/var/log/nginx/termit-mn.error.log",
		HTTP2Directive: true,
	}
}

func TestHTTPShapeServesOnlyTheChallenge(t *testing.T) {
	t.Parallel()
	out, err := web.GenerateSite(spec())
	if err != nil {
		t.Fatalf("GenerateSite: %v", err)
	}
	text := string(out)
	for _, want := range []string{
		"listen       80;",
		"server_name  mn.example.com;",
		"location ^~ /.well-known/acme-challenge/",
		"root         /var/www/termit/mn-acme;",
		"return 404;",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("HTTP vhost lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "proxy_pass") || strings.Contains(text, "ssl_certificate") {
		t.Errorf("the pre-certificate vhost proxies or terminates TLS:\n%s", text)
	}
}

func TestTLSShapeProxiesToLoopbackWithRealIP(t *testing.T) {
	t.Parallel()
	s := spec()
	s.CertPath = "/var/lib/termit/mn/certs/fullchain.pem"
	s.KeyPath = "/var/lib/termit/mn/certs/privkey.pem"
	out, err := web.GenerateSite(s)
	if err != nil {
		t.Fatalf("GenerateSite: %v", err)
	}
	text := string(out)
	for _, want := range []string{
		"listen               443 ssl;",
		"http2                on;",
		"server_name          mn.example.com;",
		"ssl_certificate      /var/lib/termit/mn/certs/fullchain.pem;",
		"ssl_certificate_key  /var/lib/termit/mn/certs/privkey.pem;",
		"proxy_pass              http://127.0.0.1:9443;",
		"proxy_set_header        X-Real-IP $remote_addr;",
		"return 301 https://$host$request_uri;",
		"root         /var/www/termit/mn-acme;",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("TLS vhost lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "ssl http2") && s.HTTP2Directive {
		t.Errorf("the 1.25+ shape still carries http2 as a listen parameter:\n%s", text)
	}
}

func TestOldNginxGetsTheListenParameter(t *testing.T) {
	t.Parallel()
	s := spec()
	s.HTTP2Directive = false
	s.CertPath = "/cert.pem"
	s.KeyPath = "/key.pem"
	out, err := web.GenerateSite(s)
	if err != nil {
		t.Fatalf("GenerateSite: %v", err)
	}
	text := string(out)
	if !strings.Contains(text, "listen               443 ssl http2;") {
		t.Errorf("old-nginx vhost lacks the listen parameter:\n%s", text)
	}
	if strings.Contains(text, "http2                on;") {
		t.Errorf("old-nginx vhost carries the standalone directive:\n%s", text)
	}
}

func TestSpecRejectsUnsafeValues(t *testing.T) {
	t.Parallel()
	cases := map[string]func(*web.SiteSpec){
		"public backend":   func(s *web.SiteSpec) { s.BackendAddr = "203.0.113.7:9443" },
		"empty backend":    func(s *web.SiteSpec) { s.BackendAddr = "" },
		"relative webroot": func(s *web.SiteSpec) { s.ACMEWebroot = "acme" },
		"bad domain":       func(s *web.SiteSpec) { s.Domain = "not a domain" },
		"newline in path":  func(s *web.SiteSpec) { s.AccessLog = "/tmp/x\n;" },
		"cert without key": func(s *web.SiteSpec) { s.CertPath = "/cert.pem" },
	}
	for name, mutate := range cases {
		s := spec()
		mutate(&s)
		if _, err := web.GenerateSite(s); err == nil {
			t.Errorf("%s: GenerateSite accepted the spec", name)
		}
	}
}
