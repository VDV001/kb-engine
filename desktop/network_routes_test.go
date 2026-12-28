package main

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const routePolicyFixture = `{
	"api-seller.ozon.ru": "direct",
	"mpstats.io": "https://markets-proxy.example:8443",
	"mcp.mpstats.io": "https://markets-proxy.example:8443",
	"ai-gateway.vercel.sh": "https://model-proxy.example",
	"xn--bcher-kva.example": "https://model-proxy.example"
}`

func TestNetworkRoutesSelectPathPerService(t *testing.T) {
	routes, err := parseNetworkRoutes([]byte(routePolicyFixture))
	if err != nil {
		t.Fatal(err)
	}
	ambient := &url.URL{Scheme: "https", Host: "system-proxy.example"}
	base := &http.Transport{Proxy: func(req *http.Request) (*url.URL, error) {
		if req.URL.Hostname() == "localhost" {
			return nil, nil
		}
		return ambient, nil
	}}
	transport := routes.transport(base, nil)
	for _, tc := range []struct {
		address string
		proxy   string
	}{
		{"https://api-seller.ozon.ru/v1/warehouse/list", ""},
		{"https://MPSTATS.io./api/user/report_api_limit", "https://markets-proxy.example:8443"},
		{"https://mcp.mpstats.io/mcp", "https://markets-proxy.example:8443"},
		{"https://ai-gateway.vercel.sh/v1/models", "https://model-proxy.example"},
		{"https://ai-gateway.vercel.sh/v1/chat/completions", "https://model-proxy.example"},
		{"https://mpstats.io.other.example/", ambient.String()},
		{"https://unconfigured.example/", ambient.String()},
		{"https://bücher.example/", "https://model-proxy.example"},
		{"http://localhost:11434/v1/chat/completions", ""},
	} {
		t.Run(tc.address, func(t *testing.T) {
			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, tc.address, nil)
			if err != nil {
				t.Fatal(err)
			}
			proxy, err := transport.Proxy(req)
			if err != nil {
				t.Fatal(err)
			}
			var got string
			if proxy != nil {
				got = proxy.String()
			}
			if got != tc.proxy {
				t.Errorf("proxy = %q, want %q", got, tc.proxy)
			}
		})
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://mpstats.io/report", nil)
	if err != nil {
		t.Fatal(err)
	}
	if proxy, err := transport.Proxy(req); proxy != nil || err == nil {
		t.Fatal("configured host allowed a plain HTTP request")
	}
}

func TestNetworkRoutesRefuseUnsafePolicy(t *testing.T) {
	for _, rule := range []string{
		`null`,
		`{"*.mpstats.io":"direct"}`,
		`{"localhost":"direct"}`,
		`{"127.0.0.1":"direct"}`,
		`{"team.local":"direct"}`,
		`{"mpstats.io":"http://proxy.example"}`,
		`{"mpstats.io":"https://owner:private-key@proxy.example"}`,
		`{"mpstats.io":"https://proxy.example:65536"}`,
		`{"mpstats.io":"https://proxy.example:"}`,
		`{"mpstats.io":"https://proxy.example?key=private-key"}`,
		`{"mpstats.io":"direct","mpstats.io":"https://proxy.example"}`,
		`{"mpstats.io":false}`,
		`{"mpstats.io":{"proxy":"https://proxy.example","credential":"../saved-model-key"}}`,
		`{"mpstats.io":{"proxy":"direct","credential":"markets"}}`,
		`{"mpstats.io":{"proxy":"https://proxy.example","credential":"markets","password":"private-key"}}`,
	} {
		if routes, err := parseNetworkRoutes([]byte(rule)); routes != nil || err == nil || strings.Contains(err.Error(), "private-key") {
			t.Fatalf("expected safe rejection for invalid configuration")
		}
	}
	routes, err := loadNetworkRoutes(filepath.Join(t.TempDir(), networkRoutesFile))
	if err != nil || len(routes) != 0 {
		t.Fatalf("missing policy changed default behavior: %v", err)
	}
}

func TestNetworkRoutesDoNotResendPaidRequest(t *testing.T) {
	routes, err := parseNetworkRoutes([]byte(routePolicyFixture))
	if err != nil {
		t.Fatal(err)
	}
	offline := errors.New("proxy unavailable")
	attempts := make(chan string, 4)
	base := &http.Transport{DialContext: func(_ context.Context, _, address string) (net.Conn, error) {
		attempts <- address
		return nil, offline
	}}
	cl := &http.Client{Transport: routes.transport(base, nil)}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "https://ai-gateway.vercel.sh/v1/chat/completions", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cl.Do(req); !errors.Is(err, offline) {
		t.Fatalf("want original connection error, got %v", err)
	}
	var got []string
	for len(attempts) > 0 {
		got = append(got, <-attempts)
	}
	if !slices.Equal(got, []string{"model-proxy.example:443"}) {
		t.Fatalf("dial attempts = %v", got)
	}
}

func TestNetworkRoutesKeepProviderKeyInsideTLS(t *testing.T) {
	const proxyHost = "model-proxy.example"
	const provider = "ai-gateway.vercel.sh"
	const key = "Bearer fixture-key"
	const proxyAuth = "Basic cmVsYXk6Zml4dHVyZS1wYXNzd29yZA=="
	routes, err := parseNetworkRoutes([]byte(`{
		"ai-gateway.vercel.sh":{"proxy":"https://model-proxy.example","credential":"models"}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	certificate := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		DNSNames:     []string{proxyHost, provider},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, certificate, certificate, publicKey, privateKey)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(cert)
	serverTLS := &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: privateKey}}}
	proxyResult := make(chan error, 1)
	base := &http.Transport{
		TLSClientConfig: &tls.Config{RootCAs: roots},
		DialContext: func(_ context.Context, _, address string) (net.Conn, error) {
			if address != proxyHost+":443" {
				return nil, fmt.Errorf("unexpected dial: %s", address)
			}
			client, server := net.Pipe()
			_ = server.SetDeadline(time.Now().Add(3 * time.Second))
			go func() {
				defer server.Close()
				outer := tls.Server(server, serverTLS)
				proxyResult <- serveRouteFixture(outer, serverTLS, provider, key, proxyAuth)
			}()
			return client, nil
		},
	}
	tr := routes.transport(base, func(account string) (string, error) {
		if account != "network-proxy:models" {
			return "", errors.New("unexpected credential lookup")
		}
		return "relay:fixture-password", nil
	})
	defer tr.CloseIdleConnections()
	cl := &http.Client{Transport: tr, Timeout: 3 * time.Second}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "https://"+provider+"/v1/chat/completions", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", key)
	resp, requestErr := cl.Do(req)
	select {
	case err := <-proxyResult:
		if err != nil {
			t.Fatal(err)
		}
	default:
		if requestErr != nil {
			t.Fatal(requestErr)
		}
	}
	if requestErr != nil {
		t.Fatal(requestErr)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("provider status = %d", resp.StatusCode)
	}
}

func serveRouteFixture(outer *tls.Conn, config *tls.Config, provider, key, proxyAuth string) error {
	connect, err := http.ReadRequest(bufio.NewReader(outer))
	if err != nil {
		return err
	}
	defer connect.Body.Close()
	if connect.Method != http.MethodConnect || connect.Host != provider+":443" ||
		connect.Header.Get("Authorization") != "" || connect.Header.Get("Proxy-Authorization") != proxyAuth {
		return errors.New("CONNECT contained unexpected headers or destination")
	}
	if _, err := io.WriteString(outer, "HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
		return err
	}
	// The synthetic origin terminates the second TLS session inside CONNECT.
	inside := tls.Server(outer, config)
	request, err := http.ReadRequest(bufio.NewReader(inside))
	if err != nil {
		return err
	}
	defer request.Body.Close()
	body, err := io.ReadAll(request.Body)
	if err != nil {
		return err
	}
	if request.Method != http.MethodPost || request.Header.Get("Authorization") != key || request.Header.Get("Proxy-Authorization") != "" || string(body) != "{}" {
		return errors.New("origin did not receive the paid request inside TLS")
	}
	_, err = io.WriteString(inside, "HTTP/1.1 204 No Content\r\n\r\n")
	return err
}

func TestNetworkRoutesDamagedPolicyNeverUsesAmbientRoute(t *testing.T) {
	base := &http.Transport{Proxy: func(*http.Request) (*url.URL, error) {
		return &url.URL{Scheme: "https", Host: "system-proxy.example"}, nil
	}}
	path := filepath.Join(t.TempDir(), networkRoutesFile)
	tr, err := configuredNetworkTransport(path, base, nil)
	if err != nil || tr != base {
		t.Fatal("missing file should preserve the existing transport")
	}

	const damaged = `{"ai-gateway.vercel.sh":"https://model-proxy.example","mpstats.io":"http://invalid.example"}`
	if err := os.WriteFile(path, []byte(damaged), 0600); err != nil {
		t.Fatal(err)
	}
	tr, err = configuredNetworkTransport(path, base, nil)
	if err == nil || tr == base {
		t.Fatal("invalid file should activate a controlled error transport")
	}
	for _, tc := range []struct {
		target  string
		blocked bool
	}{
		{"https://ai-gateway.vercel.sh/v1/chat/completions", true},
		{"https://mpstats.io/api/user/report_api_limit", true},
		{"https://203.0.113.231/status", true},
		{"http://127.0.0.1:11434", false},
		{"http://[::1]:11434", false},
		{"http://192.168.1.10:8080", false},
		{"https://server.local/status", false},
	} {
		t.Run(tc.target, func(t *testing.T) {
			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, tc.target, nil)
			if err != nil {
				t.Fatal(err)
			}
			chosen, err := tr.Proxy(req)
			if tc.blocked {
				if !errors.Is(err, errNetworkRoutes) || chosen != nil {
					t.Fatalf("external request reached an alternate route: %v", err)
				}
				if !strings.Contains(networkNote(err), "сетевые маршруты") {
					t.Fatal("missing actionable in-app notice")
				}
			} else if err != nil || chosen == nil || chosen.Host != "system-proxy.example" {
				t.Fatal("local request lost its original transport")
			}
		})
	}
}

func TestNetworkRoutesProxyRejectsBadCredentialsWithoutLeakingSecrets(t *testing.T) {
	routes, err := parseNetworkRoutes([]byte(`{
		"mpstats.io":{"proxy":"https://proxy.example","credential":"markets"},
		"unconfigured.example":"https://proxy.example"
	}`))
	if err != nil {
		t.Fatal(err)
	}
	proxy := &url.URL{Scheme: "https", Host: "proxy.example"}
	ambient := &url.URL{Scheme: "https", Host: "system-proxy.example"}
	base := &http.Transport{ProxyConnectHeader: http.Header{"X-Fixture": {"original"}}}

	for _, tc := range []struct {
		name   string
		secret string
		err    error
	}{
		{"store unavailable", "", errors.New("private-keychain-detail")},
		{"credential incomplete", "private-keychain-detail", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr := routes.transport(base, func(string) (string, error) { return tc.secret, tc.err })
			h, err := tr.GetProxyConnectHeader(t.Context(), proxy, "MPStats.io.:443")
			if !errors.Is(err, errProxyAccess) || h != nil || strings.Contains(err.Error(), "private") {
				t.Fatalf("invalid credentials not rejected safely: %v", err)
			}
			h, err = tr.GetProxyConnectHeader(t.Context(), ambient, "unconfigured.example:443")
			if err != nil || h.Get("X-Fixture") != "original" || h.Get("Proxy-Authorization") != "" {
				t.Fatalf("unexpected headers passed to unrelated proxy: %v", err)
			}
		})
	}
	tr := routes.transport(base, func(account string) (string, error) {
		t.Fatalf("unmatched proxy looked up credential %q", account)
		return "", nil
	})
	if h, err := tr.GetProxyConnectHeader(t.Context(), ambient, "mpstats.io:443"); !errors.Is(err, errProxyAccess) || h != nil {
		t.Fatal("selected account could be sent to another proxy")
	}
	h, err := tr.GetProxyConnectHeader(t.Context(), proxy, "unconfigured.example:443")
	if err != nil || h.Get("Proxy-Authorization") != "" {
		t.Fatal("separate destination received proxy credentials")
	}
	req := &http.Request{Host: "mpstats.io:443"}
	for _, tc := range []struct {
		code int
		want error
	}{
		{http.StatusProxyAuthRequired, errProxyAccess},
		{http.StatusForbidden, errProxyUnavailable},
		{http.StatusBadGateway, errProxyUnavailable},
	} {
		resp := &http.Response{StatusCode: tc.code, Status: "private-keychain-detail"}
		if err := tr.OnProxyConnectResponse(t.Context(), proxy, req, resp); !errors.Is(err, tc.want) || strings.Contains(err.Error(), "private") {
			t.Fatalf("proxy response %d not classified safely: %v", tc.code, err)
		}
	}
}
