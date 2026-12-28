package main

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/net/idna"
)

const networkRoutesFile = "network-routes.json"

const routeCredentialPrefix = "network-proxy:"

type networkRoute struct {
	proxy   *url.URL
	account string
}

type networkRoutes map[string]networkRoute

type proxyCredentialLookup func(account string) (string, error)

var (
	errNetworkRoutes    = errors.New("не удалось применить сетевые маршруты DVK — обратитесь к администратору")
	errProxyAccess      = errors.New("нет доступа к сетевому маршруту DVK — обратитесь к администратору")
	errProxyUnavailable = errors.New("сетевой прокси DVK не открыл соединение с сервисом — обратитесь к администратору")
)

var publicRouteName = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)+$`)

var routeCredentialName = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{0,63}$`)

// loadNetworkRoutes reads the operator's route policy. An empty policy or a missing
// file does not require any network setup for the existing app profile.
// ponytail: the policy is read at startup. Add reload or managed distribution
// when an operator needs to change routes without restarting Desktop.
func loadNetworkRoutes(path string) (networkRoutes, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return parseNetworkRoutes(data)
}

func parseNetworkRoutes(data []byte) (networkRoutes, error) {
	var entries map[string]jsontext.Value
	if err := json.Unmarshal(data, &entries); err != nil || entries == nil {
		return nil, errors.New("ожидается JSON с именами сервисов и их маршрутами")
	}
	routes := make(networkRoutes, len(entries))
	for host, value := range entries {
		ip, _ := netip.ParseAddr(host)
		if !publicRouteName.MatchString(host) || len(host) > 253 || ip.IsValid() || localRouteHost(host) {
			return nil, errors.New("маршрут требует точного имени внешнего сервиса строчными буквами")
		}
		var rule struct {
			Proxy      string `json:"proxy"`
			Credential string `json:"credential"`
		}
		if err := json.Unmarshal(value, &rule.Proxy); err != nil {
			if err := json.Unmarshal(value, &rule, json.RejectUnknownMembers(true)); err != nil ||
				!routeCredentialName.MatchString(rule.Credential) {
				return nil, fmt.Errorf("неверная настройка учетной записи маршрута для %s", host)
			}
		}
		if rule.Proxy == "direct" && rule.Credential == "" {
			routes[host] = networkRoute{}
			continue
		}
		proxy, err := url.Parse(rule.Proxy)
		if err != nil || proxy.Scheme != "https" || proxy.Hostname() == "" || proxy.User != nil || strings.HasSuffix(proxy.Host, ":") ||
			(proxy.Path != "" && proxy.Path != "/") || proxy.ForceQuery || proxy.RawQuery != "" || proxy.Fragment != "" {
			return nil, fmt.Errorf("маршрут для %s должен быть адресом HTTPS-прокси без учетных данных, пути и параметров", host)
		}
		if port := proxy.Port(); port != "" {
			n, err := strconv.Atoi(port)
			if err != nil || n < 1 || n > 65535 {
				return nil, fmt.Errorf("недопустимый порт HTTPS-прокси для %s", host)
			}
		}
		routes[host] = networkRoute{proxy: proxy, account: rule.Credential}
	}
	return routes, nil
}

// transport keeps the existing behavior for hosts outside the policy and
// selects exactly one path before sending a request. A failed route is not
// replaced by another route after the operation has started.
func (routes networkRoutes) transport(base *http.Transport, credentials proxyCredentialLookup) *http.Transport {
	tr := base.Clone()
	tr.Proxy = func(req *http.Request) (*url.URL, error) {
		host, err := routeHostname(req.URL)
		if err != nil {
			return nil, err
		}
		if route, ok := routes[host]; ok {
			if req.URL.Scheme != "https" {
				return nil, errors.New("для настроенного маршрута сервис должен использовать HTTPS")
			}
			return route.proxy, nil
		}
		if base.Proxy != nil {
			return base.Proxy(req)
		}
		return nil, nil
	}
	tr.GetProxyConnectHeader = func(ctx context.Context, proxy *url.URL, target string) (http.Header, error) {
		route := routes.connectRoute(target)
		if route.account != "" {
			if route.proxy.String() != proxy.String() || credentials == nil {
				return nil, errProxyAccess
			}
			secret, err := credentials(routeCredentialPrefix + route.account)
			user, password, ok := strings.Cut(secret, ":")
			if err != nil || !ok || user == "" || password == "" || len(secret) > 4096 {
				return nil, errProxyAccess
			}
			// SetBasicAuth formats the standard value. Only the CONNECT header
			// is returned. The provider request keeps its own Authorization.
			connect := &http.Request{Header: make(http.Header)}
			connect.SetBasicAuth(user, password)
			return http.Header{"Proxy-Authorization": connect.Header.Values("Authorization")}, nil
		}
		if base.GetProxyConnectHeader != nil {
			return base.GetProxyConnectHeader(ctx, proxy, target)
		}
		return base.ProxyConnectHeader.Clone(), nil
	}
	tr.OnProxyConnectResponse = func(ctx context.Context, proxy *url.URL, req *http.Request, resp *http.Response) error {
		route := routes.connectRoute(req.Host)
		if route.proxy != nil && route.proxy.String() == proxy.String() && resp.StatusCode != http.StatusOK {
			if resp.StatusCode == http.StatusProxyAuthRequired {
				return errProxyAccess
			}
			// Status text belongs to the proxy and can echo the credentials.
			return errProxyUnavailable
		}
		if base.OnProxyConnectResponse != nil {
			return base.OnProxyConnectResponse(ctx, proxy, req, resp)
		}
		return nil
	}
	return tr
}

func (routes networkRoutes) connectRoute(target string) networkRoute {
	host, _, err := net.SplitHostPort(target)
	if err != nil {
		return networkRoute{}
	}
	return routes[strings.TrimSuffix(strings.ToLower(host), ".")]
}

func routeHostname(target *url.URL) (string, error) {
	host := target.Hostname()
	if strings.ContainsFunc(host, func(r rune) bool { return r > 127 }) {
		normalized, err := idna.Lookup.ToASCII(host)
		if err != nil {
			return "", errors.New("не удалось прочитать имя сетевого сервиса")
		}
		host = normalized
	}
	return strings.TrimSuffix(strings.ToLower(host), "."), nil
}

func localRouteHost(host string) bool {
	if ip, err := netip.ParseAddr(host); err == nil {
		addr := ip.Unmap()
		return addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast()
	}
	return host == "localhost" || strings.HasSuffix(host, ".local") ||
		strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".internal") ||
		strings.HasSuffix(host, ".home.arpa")
}

func configuredNetworkTransport(path string, base *http.Transport, credentials proxyCredentialLookup) (*http.Transport, error) {
	routes, err := loadNetworkRoutes(path)
	if err != nil {
		// A broken explicit policy cannot silently send keys via a different
		// route. Local connections remain usable while the file is repaired.
		blocked := base.Clone()
		blocked.Proxy = func(req *http.Request) (*url.URL, error) {
			host, err := routeHostname(req.URL)
			if err != nil || !localRouteHost(host) {
				return nil, errNetworkRoutes
			}
			if base.Proxy != nil {
				return base.Proxy(req)
			}
			return nil, nil
		}
		return blocked, err
	}
	if len(routes) == 0 {
		return base, nil
	}
	return routes.transport(base, credentials), nil
}

// installNetworkRoutes runs before Desktop starts any of its workers.
// Custom transports for loopback, the browser socket and public-link
// validation keep their own routing.
func installNetworkRoutes(path string) error {
	base, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		return errors.New("не удалось настроить маршруты стандартного HTTP-клиента")
	}
	tr, err := configuredNetworkTransport(path, base, keychainTokens().Get)
	http.DefaultTransport = tr
	return err
}
