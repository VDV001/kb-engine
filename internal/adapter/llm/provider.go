package llm

import (
	"cmp"
	"errors"
	"regexp"
)

const gatewayURL = "https://ai-gateway.vercel.sh/v1"

// ErrProviderRoute reports an invalid provider rule or a rejected strict route.
var ErrProviderRoute = errors.New("invalid or inconsistent model provider route")

// ProviderPolicy controls Vercel routing. The zero value leaves routing to the server.
type ProviderPolicy struct {
	Mode     string
	Provider string
}

var providerSlug = regexp.MustCompile(`^[a-z0-9]+([-_][a-z0-9]+)*$`)

// Check validates the routing mode and provider slug.
func (p ProviderPolicy) Check() error {
	if p == (ProviderPolicy{}) {
		return nil
	}
	if (p.Mode != "prefer" && p.Mode != "strict") || len(p.Provider) >= 80 ||
		!providerSlug.MatchString(p.Provider) || identifier(p.Provider) == "" {
		return ErrProviderRoute
	}
	return nil
}

type providerOptions struct {
	Gateway gatewayOptions `json:"gateway"`
}

type gatewayOptions struct {
	Order []string `json:"order,omitempty"`
	Only  []string `json:"only,omitempty"`
}

func (c Client) route(r *wireRequest) error {
	p := c.ProviderPolicy
	if p == (ProviderPolicy{}) {
		return nil
	}
	if p.Check() != nil || c.BaseURL != gatewayURL {
		return ErrProviderRoute
	}
	r.ProviderOptions = &providerOptions{}
	if p.Mode == "strict" {
		r.ProviderOptions.Gateway.Only = []string{p.Provider}
	} else {
		r.ProviderOptions.Gateway.Order = []string{p.Provider}
	}
	return nil
}

type routeCheck struct {
	seenProvider      string
	ambiguousProvider bool
	rejected          bool
}

// observe remembers route conflicts across the entire stream, independently of journal values.
func (r *routeCheck) observe(c Client, route replyRoute) bool {
	if c.ProviderPolicy.Mode != "strict" {
		return false
	}
	r.rejected = r.rejected || route.model.conflicts(c.Model)
	for _, provider := range route.providers {
		if provider.invalid || (r.seenProvider != "" && provider.conflicts(r.seenProvider)) {
			r.ambiguousProvider = true
		}
		r.seenProvider = cmp.Or(r.seenProvider, provider.value)
		r.rejected = r.rejected || provider.conflicts(c.ProviderPolicy.Provider)
	}
	return r.rejected
}
