package main

import (
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
)

const (
	upstreamTimeout = 30 * time.Second
	dialTimeout     = 10 * time.Second
	preflightMaxAge = "86400"
	allowedMethods  = "GET,HEAD,POST,PUT,DELETE,PATCH,OPTIONS"
)

// strippedRequestHeaders are never forwarded upstream: hop-by-hop headers
// (RFC 9110 section 7.6.1) plus the caller's cookies for the proxy domain.
var strippedRequestHeaders = []string{
	"Connection", "Keep-Alive", "Proxy-Authenticate", "Proxy-Authorization",
	"Proxy-Connection", "Te", "Trailer", "Transfer-Encoding", "Upgrade", "Cookie",
}

type proxy struct {
	allowedOrigins map[string]bool
	client         *http.Client
}

func newProxy(origins []string, allow func(netip.AddrPort) bool) *proxy {
	allowed := make(map[string]bool, len(origins))
	for _, o := range origins {
		allowed[o] = true
	}
	dialer := &net.Dialer{Timeout: dialTimeout, Control: dialControl(allow)}
	transport := &http.Transport{
		Proxy:               nil,
		DialContext:         dialer.DialContext,
		ForceAttemptHTTP2:   true,
		TLSHandshakeTimeout: dialTimeout,
		MaxIdleConns:        100,
		IdleConnTimeout:     90 * time.Second,
	}
	return &proxy{
		allowedOrigins: allowed,
		client:         &http.Client{Timeout: upstreamTimeout, Transport: transport},
	}
}

func (p *proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	origin := r.Header.Get("Origin")
	if !p.allowedOrigins[origin] {
		http.Error(w, "Origin not allowed", http.StatusForbidden)
		return
	}
	setCORSHeaders(w, origin)

	if r.Method == http.MethodOptions {
		w.Header().Set("Access-Control-Allow-Headers", r.Header.Get("Access-Control-Request-Headers"))
		w.Header().Set("Access-Control-Max-Age", preflightMaxAge)
		w.WriteHeader(http.StatusNoContent)
		return
	}

	target, ok := parseTarget(r.URL.Query().Get("url"))
	if !ok {
		http.Error(w, "Invalid target URL", http.StatusBadRequest)
		return
	}
	p.forward(w, r, target)
}

func (p *proxy) forward(w http.ResponseWriter, r *http.Request, target *url.URL) {
	req, err := http.NewRequestWithContext(r.Context(), r.Method, target.String(), r.Body)
	if err != nil {
		slog.Error("failed to build upstream request", "target_host", target.Host, "error", err)
		http.Error(w, "Invalid target URL", http.StatusBadRequest)
		return
	}
	req.Header = r.Header.Clone()
	for _, h := range strippedRequestHeaders {
		req.Header.Del(h)
	}

	resp, err := p.client.Do(req)
	if err != nil {
		slog.Warn("upstream request failed", "target_host", target.Host, "error", err)
		http.Error(w, "Upstream request failed", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()

	for k, vv := range resp.Header {
		if strings.HasPrefix(strings.ToLower(k), "access-control-") || strings.EqualFold(k, "Set-Cookie") {
			continue
		}
		for _, v := range vv {
			w.Header().Add(k, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	if _, err := io.Copy(w, resp.Body); err != nil {
		slog.Warn("failed to copy upstream response", "target_host", target.Host, "error", err)
	}
}

func setCORSHeaders(w http.ResponseWriter, origin string) {
	w.Header().Set("Access-Control-Allow-Origin", origin)
	w.Header().Set("Access-Control-Allow-Methods", allowedMethods)
	w.Header().Set("Vary", "Origin")
}

func parseTarget(raw string) (*url.URL, bool) {
	if raw == "" {
		return nil, false
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return nil, false
	}
	return u, true
}
