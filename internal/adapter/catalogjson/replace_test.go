package catalogjson

import (
	"errors"
	"os"
	"testing"
	"testing/synctest"
	"time"
)

func TestCatalogRenameBudget(t *testing.T) {
	busy := errors.New("held by reader")
	for _, tc := range []struct {
		name          string
		failure       error
		blocked, want int
		delay         time.Duration
	}{
		{"first", nil, 0, 1, 0},
		{"released", &os.LinkError{Op: "rename", Err: busy}, 3, 4, 70 * time.Millisecond},
		{"persistent", busy, 100, 7, 630 * time.Millisecond},
		{"unrelated", os.ErrNotExist, 1, 1, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				calls := 0
				err := renameCatalog(func() error {
					calls++
					if calls <= tc.blocked {
						return tc.failure
					}
					return nil
				}, func(err error) bool { return errors.Is(err, busy) })
				if calls != tc.want || time.Since(start) != tc.delay {
					t.Fatalf("calls=%d delay=%v", calls, time.Since(start))
				}
				if tc.blocked >= tc.want {
					if !errors.Is(err, tc.failure) {
						t.Fatalf("lost failure: %v", err)
					}
				} else if err != nil {
					t.Fatal(err)
				}
			})
		})
	}
}
