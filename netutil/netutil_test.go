package netutil

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"testing"
)

func TestCheckIPAndPolicy(t *testing.T) {
	prod := MustGuard(Policy{})
	for _, bad := range []string{
		"127.0.0.1:80", "[::1]:443", "169.254.169.254:80", "10.0.0.1:80",
		"172.16.5.1:80", "192.168.1.1:80", "[fc00::1]:80", "100.64.0.1:80",
		"100.100.100.200:80", "0.0.0.0:80", "198.18.0.1:80", "240.0.0.1:80",
	} {
		if err := prod.DialControl("tcp", bad, nil); !IsBlocked(err) || !errors.Is(err, ErrProhibitedIP) {
			t.Fatalf("prod DialControl(%s) = %v, want ErrProhibitedIP", bad, err)
		}
	}
	if err := prod.DialControl("tcp", "93.184.216.34:443", nil); err != nil {
		t.Fatalf("public IP unexpectedly blocked: %v", err)
	}

	priv := MustGuard(Policy{AllowPrivate: true})
	if err := priv.DialControl("tcp", "192.168.1.10:80", nil); err != nil {
		t.Fatalf("AllowPrivate blocked RFC1918: %v", err)
	}
	if err := priv.DialControl("tcp", "100.64.0.1:80", nil); !errors.Is(err, ErrProhibitedIP) {
		t.Fatalf("AllowPrivate unexpectedly allowed CGNAT: %v", err)
	}
	if err := priv.DialControl("tcp", "127.0.0.1:80", nil); !errors.Is(err, ErrProhibitedIP) {
		t.Fatalf("AllowPrivate unexpectedly allowed loopback: %v", err)
	}

	cgnat := MustGuard(Policy{AllowPrivate: true, AllowCGNAT: true})
	if err := cgnat.DialControl("tcp", "100.64.0.1:80", nil); err != nil {
		t.Fatalf("AllowCGNAT blocked 100.64.0.1: %v", err)
	}

	portGuard := MustGuard(Policy{AllowedPorts: []uint16{80, 443}})
	if err := portGuard.DialControl("tcp", "93.184.216.34:8080", nil); !errors.Is(err, ErrProhibitedPort) {
		t.Fatalf("AllowedPorts allowed 8080: %v", err)
	}
}

func TestValidateTrustedHostAndNames(t *testing.T) {
	for _, bad := range []string{"", "localhost", "api.localhost", "127.0.0.1", "[::1]:8080", "169.254.169.254", "10.0.0.1", "100.64.0.1", "example.com:70000"} {
		if err := ValidateTrustedHost(bad); err == nil {
			t.Fatalf("ValidateTrustedHost(%q) = nil, want error", bad)
		}
	}
	for _, good := range []string{"books.example.com", "books.example.com:8443", "93.184.216.34", "[2001:4860:4860::8888]:443"} {
		if err := ValidateTrustedHost(good); err != nil {
			t.Fatalf("ValidateTrustedHost(%q) unexpected err: %v", good, err)
		}
	}

	strict, err := NewGuard(Policy{StrictTrustedHosts: true, TrustedHosts: []string{"127.0.0.1"}})
	if err == nil || strict != nil {
		t.Fatalf("expected StrictTrustedHosts failure for 127.0.0.1")
	}

	g := MustGuard(Policy{TrustedHosts: []string{"books.example.com", "custom.example.com:8443"}})
	u80, _ := url.Parse("http://books.example.com/feed")
	u8080, _ := url.Parse("http://books.example.com:8080/feed")
	uCust, _ := url.Parse("https://custom.example.com:8443/api")
	if !g.IsTrustedURL(u80) || g.IsTrustedURL(u8080) || !g.IsTrustedURL(uCust) {
		t.Fatalf("trusted host port rules failed")
	}
	if !g.IsBlockedHostname("komga") || !g.IsBlockedHostname("nas.local") || g.IsBlockedHostname("10.0.0.1") {
		t.Fatalf("hostname policy mismatch")
	}
	internal := MustGuard(Policy{AllowInternalNames: true})
	if internal.IsBlockedHostname("komga") || !internal.IsBlockedHostname("localhost") {
		t.Fatalf("AllowInternalNames mismatch")
	}
}

func TestRedirectPolicyAndURLSanitization(t *testing.T) {
	if got := SanitizeURL("https://user:pw@example.com/path?token=secret#frag"); got != "https://example.com/path" {
		t.Fatalf("SanitizeURL = %q", got)
	}
	var target *httptest.Server
	target = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/start" {
			http.Redirect(w, r, target.URL+"/end", http.StatusFound)
			return
		}
		if r.Header.Get("Authorization") != "" || r.Header.Get("X-Custom") != "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()

	// Cross-origin redirect to a second loopback port strips Authorization & X-Custom.
	dest := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" || r.Header.Get("X-Custom") != "" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer dest.Close()

	bounce := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		code := http.StatusFound
		if r.Method == http.MethodPost {
			code = http.StatusTemporaryRedirect
		}
		http.Redirect(w, r, dest.URL+"/ok", code)
	}))
	defer bounce.Close()

	g := MustGuard(Policy{AllowLoopback: true})
	hc := &http.Client{
		Transport: &http.Transport{DialContext: g.Dialer().DialContext},
		CheckRedirect: RedirectPolicy{
			MaxRedirects:               5,
			BlockCredentialedDowngrade: true,
			BlockCrossOriginBody:       true,
			StripHeadersOnCrossOrigin:  []string{"X-Custom"},
			ValidateURL:                g.ValidateURL,
		}.CheckFunc(),
	}

	req, err := http.NewRequest(http.MethodGet, bounce.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer top-secret")
	req.Header.Set("Cookie", "sid=1")
	req.Header.Set("X-Custom", "k")
	resp, err := hc.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("cross-origin strip failed, status=%d", resp.StatusCode)
	}

	// Cross-origin POST with body is rejected.
	postReq, err := http.NewRequest(http.MethodPost, bounce.URL, bytes.NewBufferString("payload"))
	if err != nil {
		t.Fatal(err)
	}
	_, postErr := hc.Do(postReq)
	if postErr == nil || !IsBlocked(postErr) {
		t.Fatalf("expected cross-origin POST redirect block, got %v", postErr)
	}

	// LookupAndCheckHost enforces DNS IP checks cleanly and concurrently under -race.
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			ips, lerr := g.LookupAndCheckHost(context.Background(), "books.example.com", func(context.Context, string) ([]netip.Addr, error) {
				if idx%2 == 0 {
					return []netip.Addr{netip.MustParseAddr("169.254.169.254")}, nil
				}
				return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
			})
			if idx%2 == 0 && !errors.Is(lerr, ErrProhibitedIP) {
				t.Errorf("expected ErrProhibitedIP, got %v", lerr)
			}
			if idx%2 == 1 && (lerr != nil || len(ips) != 1 || !strings.Contains(ips[0].String(), "93.184")) {
				t.Errorf("unexpected public lookup failure: ips=%v err=%v", ips, lerr)
			}
		}(i)
	}
	wg.Wait()
}
