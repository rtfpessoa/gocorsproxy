# gocorsproxy

CORS proxy for browser apps. Usage: `GET https://corsproxy.rtfpessoa.xyz/?url=<encoded target URL>`.

Restrictions:

- Requests must carry an `Origin` header listed in `allowedOrigins` (`main.go`).
- Targets must use `http` or `https`.
- Connections to loopback, private, link-local, CGNAT and other special-purpose addresses are refused after DNS resolution, redirects included.
- `Cookie` and hop-by-hop headers are not forwarded. `Set-Cookie` and upstream `Access-Control-*` headers are not returned.

The image `ghcr.io/rtfpessoa/gocorsproxy:latest` (linux/arm64) is built on every push to `main` and rebuilt weekly.
