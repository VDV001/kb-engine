package domain

import (
	"testing"
	"time"
	_ "time/tzdata"
)

func TestDailyScheduleUsesLocalWallTimeAcrossClockChanges(t *testing.T) {
	zone, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	schedule, err := NewDailySchedule("02:30", zone)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		utc, wantDay string
	}{
		{"2026-03-29T00:59:00Z", ""},
		{"2026-03-29T01:00:00Z", "2026-03-29"},
		{"2026-10-25T00:30:00Z", "2026-10-25"},
		{"2026-10-25T01:30:00Z", "2026-10-25"},
		{"2026-10-25T23:15:00Z", ""},
		{"2026-10-26T01:30:00Z", "2026-10-26"},
	} {
		now, err := time.Parse(time.RFC3339, tc.utc)
		if err != nil {
			t.Fatal(err)
		}
		if day := schedule.DueDay(now); day != tc.wantDay {
			t.Errorf("DueDay(%s) = %q, want %q", tc.utc, day, tc.wantDay)
		}
	}
}
