package llm

import (
	"cmp"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"math/big"
	"regexp"
	"strconv"
	"strings"

	"github.com/daniil/kb-engine/internal/domain"
	"github.com/daniil/kb-engine/internal/usecase/chat"
)

// wireAccounting is shared by JSON replies and SSE events. Decode optional
// accounting separately so malformed or overflowing values cannot spoil text.
type wireAccounting struct {
	Model            jsontext.Value `json:"model"`
	Provider         jsontext.Value `json:"provider"`
	Usage            jsontext.Value `json:"usage"`
	ProviderMetadata jsontext.Value `json:"providerMetadata"`
}

// ponytail: Only explicit OpenAI-compatible counters and gateway routing
// fields are known. Extend with fixtures for additional provider schemas.
type wireUsage struct {
	PromptTokens     jsontext.Value `json:"prompt_tokens"`
	CompletionTokens jsontext.Value `json:"completion_tokens"`
	Cost             jsontext.Value `json:"cost"`
	PromptDetails    struct {
		Cached jsontext.Value `json:"cached_tokens"`
		Write  jsontext.Value `json:"cache_write_tokens"`
	} `json:"prompt_tokens_details"`
	CompletionDetails struct {
		Reasoning jsontext.Value `json:"reasoning_tokens"`
	} `json:"completion_tokens_details"`
	CacheRead  jsontext.Value `json:"cache_read_input_tokens"`
	CacheWrite jsontext.Value `json:"cache_creation_input_tokens"`
}

type wireMetadata struct {
	Gateway struct {
		Cost        jsontext.Value `json:"cost"`
		GatewayCost jsontext.Value `json:"gatewayCost"`
		Routing     struct {
			FinalProvider jsontext.Value `json:"finalProvider"`
		} `json:"routing"`
	} `json:"gateway"`
}

type replyRoute struct {
	model     routeID
	providers [3]routeID
}

// apply merges snapshots, never deltas. Model and price may arrive separately
// from token totals, and a repeated usage event must not charge twice.
func (w wireAccounting) apply(u *chat.Usage, costRank *int, providerMetadata []byte) replyRoute {
	var usage wireUsage
	var meta, nested wireMetadata
	if len(w.Usage) > 0 {
		_ = json.Unmarshal(w.Usage, &usage)
	}
	if len(w.ProviderMetadata) > 0 {
		_ = json.Unmarshal(w.ProviderMetadata, &meta)
	}
	if len(providerMetadata) > 0 {
		_ = json.Unmarshal(providerMetadata, &nested)
	}
	in, out := tokens(usage.PromptTokens), tokens(usage.CompletionTokens)
	if in != nil && out != nil {
		u.In, u.Out, u.Counted = *in, *out, true
	}
	d := &u.Details
	prices := []jsontext.Value{nested.Gateway.GatewayCost, meta.Gateway.GatewayCost, nested.Gateway.Cost, meta.Gateway.Cost, usage.Cost}
	for i, raw := range prices {
		if len(raw) == 0 || raw.Kind() == 'n' {
			continue
		}
		if cost := picodollars(raw); cost != nil {
			if rank := len(prices) - i; rank >= *costRank {
				*costRank, u.CostPico, d.CostInvalid = rank, cost, false
			}
			break
		}
		d.CostInvalid = u.CostPico == nil
	}
	route := replyRoute{model: wireID(w.Model), providers: [3]routeID{
		wireID(nested.Gateway.Routing.FinalProvider), wireID(meta.Gateway.Routing.FinalProvider), wireID(w.Provider),
	}}
	d.ResponseModel = cmp.Or(route.model.value, d.ResponseModel)
	d.Provider = cmp.Or(route.providers[0].value, route.providers[1].value, d.Provider, route.providers[2].value)
	d.Reasoning = cmp.Or(tokens(usage.CompletionDetails.Reasoning), d.Reasoning)
	d.CacheRead = cmp.Or(tokens(usage.PromptDetails.Cached), tokens(usage.CacheRead), d.CacheRead)
	d.CacheWrite = cmp.Or(tokens(usage.PromptDetails.Write), tokens(usage.CacheWrite), d.CacheWrite)
	return route
}

// Keep decimal digits intact for both quoted and numeric prices.
func picodollars(raw jsontext.Value) *int64 {
	var dollars string
	switch raw.Kind() {
	case '0':
		dollars = string(raw)
	case '"':
		if json.Unmarshal(raw, &dollars) != nil {
			return nil
		}
	default:
		return nil
	}
	dollars, ok := decimalCost(dollars)
	if !ok {
		return nil
	}
	cost, err := domain.ParseDollars(dollars)
	if err != nil {
		return nil
	}
	return new(cost)
}

func decimalCost(dollars string) (string, bool) {
	// JSON numbers may use scientific notation for small prices. Convert
	// exactly, with the same precision limit as the existing decimal parser.
	i := strings.IndexAny(dollars, "eE")
	if i < 0 {
		return dollars, true
	}
	exponent, err := strconv.Atoi(dollars[i+1:])
	if err != nil || len(dollars) > 128 || exponent < -128 || exponent > 128 || strings.Trim(dollars[:i], "0123456789.") != "" {
		return "", false
	}
	exact, ok := new(big.Rat).SetString(dollars)
	if !ok {
		return "", false
	}
	decimal := exact.FloatString(12)
	rounded, _ := new(big.Rat).SetString(decimal)
	return decimal, exact.Cmp(rounded) == 0
}

func tokens(raw jsontext.Value) *int {
	var n *int
	if len(raw) == 0 || json.Unmarshal(raw, &n) != nil || n == nil || *n < 0 {
		return nil
	}
	return n
}

type routeID struct {
	value   string
	invalid bool
}

func (id routeID) conflicts(expected string) bool {
	return id.invalid || (id.value != "" && id.value != expected)
}

func wireID(raw jsontext.Value) routeID {
	if len(raw) == 0 || raw.Kind() == 'n' {
		return routeID{}
	}
	var id string
	if json.Unmarshal(raw, &id) != nil {
		return routeID{invalid: true}
	}
	value := identifier(id)
	return routeID{value: value, invalid: value == ""}
}

// Only short model/provider identifiers may reach the journal. No URLs,
// header lines, credentials or arbitrary gateway metadata.
var idPattern = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.+/-]*(:[a-zA-Z0-9_.+-]+)?$`)

func identifier(id string) string {
	lower := strings.ToLower(id)
	if len(id) > 200 || !idPattern.MatchString(id) || strings.Contains(id, "//") ||
		strings.HasPrefix(lower, "sk-") || strings.HasPrefix(lower, "vck_") ||
		strings.HasPrefix(lower, "authorization:") || strings.HasPrefix(lower, "x-api-key:") {
		return ""
	}
	return id
}
