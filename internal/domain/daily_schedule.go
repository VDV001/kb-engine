package domain

import (
	"errors"
	"time"
)

// ErrDailySchedule reports an invalid local time or time zone.
var ErrDailySchedule = errors.New("укажите время в формате ЧЧ:ММ и часовой пояс IANA")

// DailySchedule specifies a local wall-clock time in a fixed time zone.
type DailySchedule struct {
	minuteOfDay int
	zone        *time.Location
}

// NewDailySchedule validates a wall-clock time in HH:MM format and a fixed location.
func NewDailySchedule(wallTime string, zone *time.Location) (*DailySchedule, error) {
	const hourMinute = "15:04"
	parsed, err := time.Parse(hourMinute, wallTime)
	if err != nil || parsed.Format(hourMinute) != wallTime || zone == nil || zone == time.Local {
		return nil, ErrDailySchedule
	}
	return &DailySchedule{minuteOfDay: parsed.Hour()*60 + parsed.Minute(), zone: zone}, nil
}

// DueDay returns the local date once the selected wall-clock time is reached.
// A time skipped by a clock change is due at the next available local minute.
func (s *DailySchedule) DueDay(now time.Time) string {
	local := now.In(s.zone)
	if local.Hour()*60+local.Minute() < s.minuteOfDay {
		return ""
	}
	return local.Format(time.DateOnly)
}
