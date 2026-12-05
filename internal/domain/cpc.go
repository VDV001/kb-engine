package domain

import (
	"errors"
	"math"
	"math/big"
)

// CPCShare expresses a part of a positive total as a percentage.
func CPCShare(part, total float64) *float64 {
	if total <= 0 {
		return nil
	}
	return new(100 * (part / total))
}

// FixedVolumeCPC prices the observed clicks at a hypothetical per-click ceiling.
// It assumes the observed attributed sales amount remains fixed.
func FixedVolumeCPC(bid string, clicks uint64, sales Money) (Money, *float64, error) {
	price, err := ParseMoney(bid)
	if err != nil || price.Kopecks() < 0 {
		return Money{}, nil, errors.New("введите ставку от 0 ₽, до двух знаков после запятой")
	}
	kopecks := uint64(price.Kopecks())
	if kopecks != 0 && clicks > math.MaxInt64/kopecks {
		return Money{}, nil, errors.New("расход выходит за допустимый диапазон")
	}
	cap := NewMoney(int64(kopecks * clicks))
	return cap, CPCShare(float64(cap.Kopecks()), float64(sales.Kopecks())), nil
}

// TargetCPC returns a per-click ceiling that keeps the fixed-volume scenario
// within target DRR. It rounds down to a whole kopeck.
func TargetCPC(target string, clicks uint64, sales Money) (*Money, error) {
	ratio, err := ParseMoney(target)
	if err != nil || ratio.Kopecks() < 0 || ratio.Kopecks() > 10_000 {
		return nil, errors.New("введите целевой ДРР от 0 до 100%, до двух знаков после запятой")
	}
	if clicks == 0 || sales.Kopecks() <= 0 {
		return nil, nil
	}
	spend := big.NewInt(sales.Kopecks())
	spend.Mul(spend, big.NewInt(ratio.Kopecks()))
	spend.Quo(spend, big.NewInt(10_000))
	var count big.Int
	spend.Quo(spend, count.SetUint64(clicks))
	return new(NewMoney(spend.Int64())), nil
}
