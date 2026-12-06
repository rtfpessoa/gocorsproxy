package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
)

const testOrigin = "https://allowed.example"

func allowAll(netip.AddrPort) bool { return true }

func newTestProxy(allow func(netip.AddrPort) bool) http.Handler {
	return newProxy([]string{testOrigin}, allow)
}

func proxyURL(target string) string {
	return "/?url=" + url.QueryEscape(target)
}

type countingUpstream struct {
	*httptest.Server
	hits atomic.Int32
}

func newUpstream(t *testing.T, h http.HandlerFunc) *countingUpstream {
	t.Helper()
	u := &countingUpstream{}
	u.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u.hits.Add(1)
		h(w, r)
	}))
	t.Cleanup(u.Close)
	return u
}

func TestIsPublicAddr(t *testing.T) {
	tests := []struct {
		addr string
		want bool
	}{
		{"1.1.1.1", true},
		{"93.184.216.34", true},
		{"2606:4700:4700::1111", true},
		{"127.0.0.1", false},
		{"127.10.0.1", false},
		{"::1", false},
		{"0.0.0.0", false},
		{"::", false},
		{"10.0.0.1", false},
		{"172.16.0.1", false},
		{"172.19.0.4", false},
		{"192.168.1.1", false},
		{"169.254.169.254", false},
		{"fe80::1", false},
		{"fc00::1", false},
		{"fd12:3456::1", false},
		{"100.64.0.1", false},
		{"198.18.0.1", false},
		{"192.0.0.1", false},
		{"224.0.0.1", false},
		{"ff02::1", false},
		{"255.255.255.255", false},
		{"240.0.0.1", false},
		{"::ffff:127.0.0.1", false},
		{"::ffff:169.254.169.254", false},
		{"64:ff9b::a9fe:a9fe", false},
	}
	for _, tt := range tests {
		t.Run(tt.addr, func(t *testing.T) {
			if got := isPublicAddr(netip.MustParseAddr(tt.addr)); got != tt.want {
				t.Errorf("isPublicAddr(%s) = %v, want %v", tt.addr, got, tt.want)
			}
		})
	}
}

func TestProxyRejectsBadRequests(t *testing.T) {
	upstream := newUpstream(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	tests := []struct {
		name   string
		method string
		origin string
		target string
		want   int
	}{
		{"should reject when origin is missing", http.MethodGet, "", proxyURL(upstream.URL), http.StatusForbidden},
		{"should reject when origin is not allowed", http.MethodGet, "https://evil.example", proxyURL(upstream.URL), http.StatusForbidden},
		{"should reject preflight when origin is missing", http.MethodOptions, "", proxyURL(upstream.URL), http.StatusForbidden},
		{"should reject when url is missing", http.MethodGet, testOrigin, "/", http.StatusBadRequest},
		{"should reject file scheme", http.MethodGet, testOrigin, proxyURL("file:///etc/passwd"), http.StatusBadRequest},
		{"should reject gopher scheme", http.MethodGet, testOrigin, proxyURL("gopher://example.com/"), http.StatusBadRequest},
		{"should reject url without host", http.MethodGet, testOrigin, proxyURL("http:///path"), http.StatusBadRequest},
	}
	h := newTestProxy(allowAll)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(tt.method, tt.target, nil)
			if tt.origin != "" {
				req.Header.Set("Origin", tt.origin)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != tt.want {
				t.Errorf("status = %d, want %d", rec.Code, tt.want)
			}
		})
	}
	if n := upstream.hits.Load(); n != 0 {
		t.Errorf("upstream was hit %d times, want 0", n)
	}
}

func TestProxyBlocksNonPublicDestinations(t *testing.T) {
	upstream := newUpstream(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	port := upstream.URL[strings.LastIndex(upstream.URL, ":"):]
	targets := map[string]string{
		"should block loopback ip":                    upstream.URL,
		"should block hostname resolving to loopback": "http://localhost" + port,
	}
	h := newProxy([]string{testOrigin}, func(ap netip.AddrPort) bool { return isPublicAddr(ap.Addr()) })
	for name, target := range targets {
		t.Run(name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, proxyURL(target), nil)
			req.Header.Set("Origin", testOrigin)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusBadGateway {
				t.Errorf("status = %d, want %d", rec.Code, http.StatusBadGateway)
			}
			if body := rec.Body.String(); strings.Contains(body, "127.0.0.1") || strings.Contains(body, "dial") {
				t.Errorf("error body leaks internals: %q", body)
			}
		})
	}
	if n := upstream.hits.Load(); n != 0 {
		t.Errorf("upstream was hit %d times, want 0", n)
	}
}

func TestProxyBlocksRedirectToDisallowedDestination(t *testing.T) {
	internal := newUpstream(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	public := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, internal.URL, http.StatusFound)
	})
	publicAddr := netip.MustParseAddrPort(strings.TrimPrefix(public.URL, "http://"))
	h := newProxy([]string{testOrigin}, func(ap netip.AddrPort) bool { return ap == publicAddr })

	req := httptest.NewRequest(http.MethodGet, proxyURL(public.URL), nil)
	req.Header.Set("Origin", testOrigin)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadGateway {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusBadGateway)
	}
	if public.hits.Load() != 1 || internal.hits.Load() != 0 {
		t.Errorf("hits public=%d internal=%d, want 1 and 0", public.hits.Load(), internal.hits.Load())
	}
}

func TestProxyForwardsAllowedRequest(t *testing.T) {
	var gotAuth, gotCookie, gotBody, gotMethod string
	upstream := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotCookie = r.Header.Get("Cookie")
		gotMethod = r.Method
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		w.Header().Set("Access-Control-Allow-Origin", "https://upstream.example")
		w.Header().Set("Set-Cookie", "upstream=1")
		w.Header().Set("X-Upstream", "yes")
		w.WriteHeader(http.StatusTeapot)
		_, _ = io.WriteString(w, "payload")
	})
	h := newTestProxy(allowAll)

	req := httptest.NewRequest(http.MethodPost, proxyURL(upstream.URL+"/x?y=1"), strings.NewReader("body"))
	req.Header.Set("Origin", testOrigin)
	req.Header.Set("Authorization", "Bearer token")
	req.Header.Set("Cookie", "session=secret")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	checks := []struct {
		name, got, want string
	}{
		{"status", http.StatusText(rec.Code), http.StatusText(http.StatusTeapot)},
		{"body", rec.Body.String(), "payload"},
		{"method", gotMethod, http.MethodPost},
		{"upstream body", gotBody, "body"},
		{"authorization forwarded", gotAuth, "Bearer token"},
		{"cookie stripped", gotCookie, ""},
		{"allow origin", rec.Header().Get("Access-Control-Allow-Origin"), testOrigin},
		{"set-cookie stripped", rec.Header().Get("Set-Cookie"), ""},
		{"upstream header kept", rec.Header().Get("X-Upstream"), "yes"},
		{"vary", rec.Header().Get("Vary"), "Origin"},
	}
	for _, c := range checks {
		if c.got != c.want {
			t.Errorf("%s = %q, want %q", c.name, c.got, c.want)
		}
	}
}

func TestProxyAnswersAllowedPreflight(t *testing.T) {
	h := newTestProxy(allowAll)
	req := httptest.NewRequest(http.MethodOptions, proxyURL("https://api.example.com/"), nil)
	req.Header.Set("Origin", testOrigin)
	req.Header.Set("Access-Control-Request-Headers", "authorization")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusNoContent)
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != testOrigin {
		t.Errorf("allow origin = %q, want %q", got, testOrigin)
	}
	if got := rec.Header().Get("Access-Control-Allow-Headers"); got != "authorization" {
		t.Errorf("allow headers = %q, want %q", got, "authorization")
	}
}
