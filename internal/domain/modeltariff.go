package domain

// ModelTariff prices one call. Its zero value marks an unusable catalog
// entry, so callers can distinguish it from a missing special tariff.
type ModelTariff struct {
	Input, Output         []TokenTier
	CacheRead, CacheWrite []TokenTier
}

// TokenTier charges Pico per token for a prompt in [Min, Max).
// Max == 0 denotes the open end of the last tier.
type TokenTier struct {
	Min, Max int
	Pico     int64
}

// Estimate selects every rate by the full prompt size. Cache tokens are
// part of input and reasoning is already included in completion.
func (t ModelTariff) Estimate(c ModelCall) (int64, bool) {
	if !c.Counted() || c.details.Reasoning != nil && *c.details.Reasoning > c.Out() || len(t.Input) == 0 || len(t.Output) == 0 {
		return 0, false
	}
	total, remaining, ok := t.cacheCost(c)
	if !ok {
		return 0, false
	}
	total, ok = charge(total, remaining, c.In(), t.Input)
	if !ok {
		return 0, false
	}
	return charge(total, c.Out(), c.In(), t.Output)
}

func (t ModelTariff) cacheCost(c ModelCall) (total int64, remaining int, ok bool) {
	d := c.details
	remaining = c.In()
	for _, cache := range []struct {
		count *int
		rates []TokenTier
	}{
		{d.CacheRead, t.CacheRead},
		{d.CacheWrite, t.CacheWrite},
	} {
		if cache.count == nil {
			if len(cache.rates) > 0 && c.In() > 0 {
				return 0, 0, false
			}
			continue
		}
		if *cache.count > remaining {
			return 0, 0, false
		}
		remaining -= *cache.count
		total, ok = charge(total, *cache.count, c.In(), cache.rates)
		if !ok {
			return 0, 0, false
		}
	}
	return total, remaining, true
}

func charge(total int64, count, context int, rates []TokenTier) (int64, bool) {
	if count == 0 {
		return total, true
	}
	for _, rate := range rates {
		if context >= rate.Min && (rate.Max == 0 || context < rate.Max) {
			return addTokens(total, count, rate.Pico)
		}
	}
	return 0, false
}
