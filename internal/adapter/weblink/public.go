package weblink

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
)

// The document loader can be invoked by a paired phone. Dial only addresses
// checked here, so a second DNS lookup cannot change the destination.
var publicHTTP = &http.Client{
	Timeout: 30 * time.Second,
	Transport: &http.Transport{
		DialContext:         dialPublic,
		ForceAttemptHTTP2:   true,
		MaxIdleConns:        32,
		IdleConnTimeout:     90 * time.Second,
		TLSHandshakeTimeout: 10 * time.Second,
	},
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		return checkPublicURL(req.URL)
	},
}

func checkPublicURL(target *url.URL) error {
	host := strings.ToLower(strings.TrimSuffix(target.Hostname(), "."))
	if (target.Scheme != "http" && target.Scheme != "https") || host == "" || target.User != nil {
		return ErrBadURL
	}
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return ErrNonPublic
	}
	if ip, err := netip.ParseAddr(host); err == nil && !isPublicAddress(ip) {
		return ErrNonPublic
	}
	return nil
}

// IsGlobalUnicast also includes some special-purpose ranges. Exclude shared,
// benchmarking, documentation, transition, and reserved addresses explicitly.
var nonPublicPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("2001::/23"),
	netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("2002::/16"),
	netip.MustParsePrefix("3fff::/20"),
}

var globalIPv6 = netip.MustParsePrefix("2000::/3")

func isPublicAddress(ip netip.Addr) bool {
	ip = ip.Unmap()
	if ip.Zone() != "" || !ip.IsGlobalUnicast() || ip.IsPrivate() ||
		(ip.Is6() && !globalIPv6.Contains(ip)) {
		return false
	}
	for _, prefix := range nonPublicPrefixes {
		if prefix.Contains(ip) {
			return false
		}
	}
	return true
}

func dialPublic(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	addresses, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, err
	}
	dialer := net.Dialer{Timeout: 5 * time.Second}
	return dialPublicAddresses(ctx, network, port, addresses, dialer.DialContext)
}

func dialPublicAddresses(ctx context.Context, network, port string, addresses []netip.Addr,
	dial func(context.Context, string, string) (net.Conn, error),
) (net.Conn, error) {
	var failures []error
	for _, ip := range addresses {
		if !isPublicAddress(ip) {
			continue
		}
		conn, err := dial(ctx, network, net.JoinHostPort(ip.Unmap().String(), port))
		if err == nil {
			return conn, nil
		}
		failures = append(failures, err)
	}
	if len(failures) == 0 {
		return nil, ErrNonPublic
	}
	return nil, errors.Join(failures...)
}
