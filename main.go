package main

import (
	"log/slog"
	"net/http"
	"net/netip"
	"os"
	"time"
)

const (
	listenAddr        = ":8111"
	readHeaderTimeout = 10 * time.Second
)

var allowedOrigins = []string{
	"https://debridui-alt.vercel.app",
}

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))

	allowPublic := func(ap netip.AddrPort) bool { return isPublicAddr(ap.Addr()) }
	srv := &http.Server{
		Addr:              listenAddr,
		Handler:           newProxy(allowedOrigins, allowPublic),
		ReadHeaderTimeout: readHeaderTimeout,
	}

	slog.Info("cors proxy listening", "addr", listenAddr, "allowed_origins", allowedOrigins)
	if err := srv.ListenAndServe(); err != nil {
		slog.Error("server stopped", "error", err)
		os.Exit(1)
	}
}
