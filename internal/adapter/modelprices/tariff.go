package modelprices

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"strings"

	"github.com/daniil/kb-engine/internal/domain"
)

func (p price) amount(key string) string {
	var value string
	if raw, found := p[key]; found {
		_ = json.Unmarshal(raw, &value)
	}
	return value
}

func specialField(key string) bool {
	return strings.HasSuffix(key, "_tiers") || strings.HasPrefix(key, "input_cache_")
}

func (p price) hasTariff() bool {
	for key := range p {
		if specialField(key) {
			return true
		}
	}
	return false
}

func (p price) tariff() domain.ModelTariff {
	var t domain.ModelTariff
	fields := map[string]*[]domain.TokenTier{
		"input": &t.Input, "output": &t.Output,
		"input_cache_read": &t.CacheRead, "input_cache_write": &t.CacheWrite,
	}
	for key := range p {
		if specialField(key) && fields[strings.TrimSuffix(key, "_tiers")] == nil {
			return domain.ModelTariff{}
		}
	}
	for key, rates := range fields {
		var ok bool
		*rates, ok = p.rates(key)
		if !ok {
			return domain.ModelTariff{}
		}
	}
	return t
}

// A tier list replaces the corresponding scalar. Never fill gaps with
// the display price, which may describe only the first tier.
func (p price) rates(key string) ([]domain.TokenTier, bool) {
	if raw, tiered := p[key+"_tiers"]; tiered {
		return tierRates(raw)
	}
	if _, present := p[key]; !present {
		return nil, true
	}
	cost, err := domain.ParseDollars(p.amount(key))
	return []domain.TokenTier{{Pico: cost}}, err == nil
}

func tierRates(raw jsontext.Value) ([]domain.TokenTier, bool) {
	var tiers []struct {
		Min  *int   `json:"min"`
		Max  *int   `json:"max"`
		Cost string `json:"cost"`
	}
	if json.Unmarshal(raw, &tiers) != nil || len(tiers) == 0 {
		return nil, false
	}
	rates := make([]domain.TokenTier, 0, len(tiers))
	next := 0
	for i, tier := range tiers {
		if tier.Min == nil || *tier.Min != next {
			return nil, false
		}
		cost, err := domain.ParseDollars(tier.Cost)
		if err != nil {
			return nil, false
		}
		var upper int
		if tier.Max != nil {
			upper = *tier.Max
			if upper <= next || i == len(tiers)-1 {
				return nil, false
			}
		} else if i != len(tiers)-1 {
			return nil, false
		}
		rates = append(rates, domain.TokenTier{Min: next, Max: upper, Pico: cost})
		next = upper
	}
	return rates, true
}
