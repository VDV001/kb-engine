package main

import (
	"bytes"
	"encoding/json/v2"
	"net"
	"net/http"
	"strings"
	"testing"
)

func TestNetworkProbeReportsHTTPReachabilityWithoutSecrets(t *testing.T) {
	targets := []routeProbeTarget{
		{"public refusal", "https://refusal.example/"},
		{"public redirect", "https://redirect.example/"},
		{"DNS failure", "https://dns.example/"},
	}
	transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.Method != http.MethodHead || req.Body != nil || req.Header.Get("Authorization") != "" {
			t.Error("probe must be a credential-free HEAD request")
		}
		switch req.URL.Host {
		case "refusal.example":
			return wbFixtureResponse(http.StatusForbidden, ""), nil
		case "redirect.example":
			resp := wbFixtureResponse(http.StatusFound, "")
			resp.Header.Set("Location", "https://outside.example/private")
			return resp, nil
		case "dns.example":
			return nil, &net.DNSError{Name: "private.example", Err: "private DNS result"}
		default:
			t.Error("probe followed a redirect outside the targets")
			return wbFixtureResponse(http.StatusNotFound, ""), nil
		}
	})
	var out bytes.Buffer
	if err := probeNetworkRoutes(t.Context(), &out, transport, targets); err == nil || !strings.Contains(err.Error(), "1 из 3") {
		t.Fatalf("failed probe should return a failing exit status: %v", err)
	}
	if strings.Contains(out.String(), "private") {
		t.Fatal("probe exposed transport details")
	}
	var results []routeProbeResult
	if err := json.Unmarshal(out.Bytes(), &results); err != nil {
		t.Fatal(err)
	}
	if len(results) != 3 || results[0].HTTP != 403 || results[1].HTTP != 302 || !strings.Contains(results[2].Error, "DNS") {
		t.Fatalf("unexpected probe results: %+v", results)
	}
}
