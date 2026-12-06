package main

import (
	"errors"
	"fmt"
	"net/netip"
	"syscall"
)

var errDestinationNotAllowed = errors.New("destination address not allowed")

// blockedPrefixes covers special-purpose ranges that netip.Addr predicates miss.
var blockedPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("2001:db8::/32"),
}

func isPublicAddr(addr netip.Addr) bool {
	addr = addr.Unmap()
	if !addr.IsGlobalUnicast() || addr.IsPrivate() {
		return false
	}
	for _, p := range blockedPrefixes {
		if p.Contains(addr) {
			return false
		}
	}
	return true
}

// dialControl rejects connections whose resolved address fails allow. It runs
// after DNS resolution for every dial, redirects included.
func dialControl(allow func(netip.AddrPort) bool) func(string, string, syscall.RawConn) error {
	return func(_, address string, _ syscall.RawConn) error {
		ap, err := netip.ParseAddrPort(address)
		if err != nil {
			return fmt.Errorf("failed to parse dial address %q: %w", address, err)
		}
		if !allow(netip.AddrPortFrom(ap.Addr().Unmap(), ap.Port())) {
			return fmt.Errorf("%w: %s", errDestinationNotAllowed, ap.Addr())
		}
		return nil
	}
}
