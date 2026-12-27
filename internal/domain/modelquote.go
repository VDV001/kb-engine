package domain

import "math"

// CostQuote gives independent costs in picodollars. Nil means unknown.
type CostQuote struct {
	Input, Output, Total *int64
}

func (q CostQuote) withTotal() CostQuote {
	if q.Input != nil && q.Output != nil && *q.Input <= math.MaxInt64-*q.Output {
		q.Total = new(*q.Input + *q.Output)
	}
	return q
}

// Quote prices a prompt and an optional completion at flat rates.
func (p ModelPrice) Quote(in int, out *int) CostQuote {
	var q CostQuote
	if cost, ok := p.CheckedCost(in, 0); ok {
		q.Input = new(cost)
	}
	if out != nil {
		if cost, ok := p.CheckedCost(0, *out); ok {
			q.Output = new(cost)
		}
	}
	return q.withTotal()
}

// Quote selects all tiers by the full prompt size. Pass explicit zeroes
// for a no-cache estimate when the tariff advertises cache rates.
func (t ModelTariff) Quote(in int, out, cacheRead, cacheWrite *int) CostQuote {
	if in < 0 {
		return CostQuote{}
	}
	var q CostQuote
	if out != nil {
		q.Output = quoteCharge(0, *out, in, t.Output)
	}
	if !validCacheCount(cacheRead, t.CacheRead) || !validCacheCount(cacheWrite, t.CacheWrite) {
		return q
	}
	prompt := ModelCall{in: in, details: CallDetails{CacheRead: cacheRead, CacheWrite: cacheWrite}}
	if cached, remaining, ok := t.cacheCost(prompt); ok {
		q.Input = quoteCharge(cached, remaining, in, t.Input)
	}
	return q.withTotal()
}

func validCacheCount(count *int, rates []TokenTier) bool {
	if count == nil {
		// Even an empty prompt requires explicit counts for advertised rates.
		return len(rates) == 0
	}
	return *count >= 0
}

func quoteCharge(total int64, count, context int, rates []TokenTier) *int64 {
	// charge skips zero tokens. A quote still needs an applicable rate.
	if count == 0 {
		if _, ok := charge(0, 1, context, rates); !ok {
			return nil
		}
		return new(total)
	}
	cost, ok := charge(total, count, context, rates)
	if !ok {
		return nil
	}
	return new(cost)
}
