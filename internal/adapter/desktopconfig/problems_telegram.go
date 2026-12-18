package desktopconfig

import "time"

// ProblemsTelegram is the local subscription and durable delivery journal.
// Only the aggregate snapshot is retained; the shared token stays in the keychain.
type ProblemsTelegram struct {
	Enabled             bool              `json:"enabled,omitzero"`
	DestinationRevision uint64            `json:"destinationRevision,omitzero"`
	DailyTime           string            `json:"dailyTime,omitempty"`
	TimeZone            string            `json:"timeZone,omitempty"`
	LastSnapshot        ProblemsAggregate `json:"lastSnapshot,omitzero"`
	LastDay             string            `json:"lastDay,omitempty"`
	LastSent            time.Time         `json:"lastSent,omitzero"`
	Status              string            `json:"status,omitempty"`
	Paused              bool              `json:"paused,omitzero"`
}

// ProblemsAggregate describes the complete count and highest severity of a snapshot,
// including the problems whose details were omitted by the index. Counts by
// level cover only the named entries; the remainder is Total minus those counts.
type ProblemsAggregate struct {
	Total       int    `json:"total"`
	Level       int    `json:"level"`
	Errors      int    `json:"errors"`
	Warnings    int    `json:"warnings"`
	Info        int    `json:"info"`
	Fingerprint string `json:"fingerprint,omitempty"`
}

// ResetDestination removes delivery state and consent while retaining the schedule.
func (p *ProblemsTelegram) ResetDestination(revision uint64) {
	*p = ProblemsTelegram{DestinationRevision: revision, DailyTime: p.DailyTime, TimeZone: p.TimeZone}
}
