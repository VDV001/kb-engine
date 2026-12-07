package weblink

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"testing"
)

func TestPublicDialUsesCheckedAddresses(t *testing.T) {
	var attempted []string
	failed := errors.New("test dial")
	_, err := dialPublicAddresses(t.Context(), "tcp", "443", []netip.Addr{
		netip.MustParseAddr("192.168.0.10"),
		netip.MustParseAddr("::ffff:100.64.1.1"),
		netip.MustParseAddr("2606:4700:4700::1111"),
		netip.MustParseAddr("1.1.1.1"),
	}, func(_ context.Context, _, address string) (net.Conn, error) {
		attempted = append(attempted, address)
		return nil, failed
	})
	if !errors.Is(err, failed) || !slices.Equal(attempted, []string{"[2606:4700:4700::1111]:443", "1.1.1.1:443"}) {
		t.Fatalf("attempted %v, error %v", attempted, err)
	}
}

func TestPublicRedirectChecksDestination(t *testing.T) {
	for _, test := range []struct {
		target string
		allow  bool
	}{
		{"https://example.org/file", true},
		{"http://localhost./", false},
		{"http://[fe80::1%25en0]/", false},
		{"http://[64:ff9b::7f00:1]/", false},
		{"file:///tmp/document", false},
	} {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, test.target, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := publicHTTP.CheckRedirect(req, nil); (err == nil) != test.allow {
			t.Errorf("%s: redirect policy returned %v, allow = %v", test.target, err, test.allow)
		}
	}
	request := &http.Request{URL: &url.URL{Scheme: "https", Host: "example.org"}}
	if err := publicHTTP.CheckRedirect(request, make([]*http.Request, 10)); err == nil {
		t.Fatal("redirect limit was not enforced")
	}
}
