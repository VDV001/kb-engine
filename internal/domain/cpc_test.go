package domain

import (
	"math"
	"testing"
)

func TestFixedVolumeCPC(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		bid string
		cap int64
		drr float64
	}{{"5", 5_000, 12.5}, {"11", 11_000, 27.5}, {"5,01", 5_010, 12.525}, {"0", 0, 0}} {
		cap, drr, err := FixedVolumeCPC(tc.bid, 10, NewMoney(40_000))
		if err != nil || cap.Kopecks() != tc.cap || drr == nil || math.Abs(*drr-tc.drr) > 1e-9 {
			t.Errorf("bid=%s cap=%v drr=%v err=%v", tc.bid, cap, drr, err)
		}
	}
	for _, bid := range []string{"", "NaN", "-1", "1e5", "5.002"} {
		if _, _, err := FixedVolumeCPC(bid, 10, NewMoney(40_000)); err == nil {
			t.Errorf("accepted %q", bid)
		}
	}
	if _, _, err := FixedVolumeCPC("11", math.MaxUint64, NewMoney(40_000)); err == nil {
		t.Error("accepted overflowing expense")
	}
	if cap, drr, err := FixedVolumeCPC("5", 10, NewMoney(0)); err != nil || cap.Kopecks() != 5_000 || drr != nil {
		t.Errorf("no sales: cap=%v drr=%v err=%v", cap, drr, err)
	}
}

func TestTargetCPC(t *testing.T) {
	t.Parallel()
	bid, err := TargetCPC("12,5", 3, NewMoney(14_000))
	if err != nil || bid == nil || bid.Kopecks() != 583 {
		t.Fatalf("bid = %v, err = %v", bid, err)
	}
	if bid, err := TargetCPC("100", 1, NewMoney(math.MaxInt64)); err != nil || bid.Kopecks() != math.MaxInt64 {
		t.Fatalf("full target overflowed: bid = %v, err = %v", bid, err)
	}
	if bid, err := TargetCPC("15", 0, NewMoney(1)); err != nil || bid != nil {
		t.Fatalf("no clicks: bid = %v, err = %v", bid, err)
	}
	if _, err := TargetCPC("101", 1, NewMoney(1)); err == nil {
		t.Fatal("target over 100% accepted")
	}
}
