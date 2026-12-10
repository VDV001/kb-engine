package mailrelay

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"maps"
	"time"
	"uuid"

	"github.com/daniil/kb-engine/internal/domain"
)

const (
	ozonCommandChat = domain.OzonSummaryCommandChat
	ozonResultChat  = "ozon-summary-result-v1"
	// The PWA issues commands for ten minutes. Allow two minutes of clock skew.
	ozonCommandMaxAge = 12 * time.Minute
	ozonPendingLimit  = 16
	ozonClaimTimeout  = 5 * time.Second
)

type ozonCommand struct {
	Kind      string    `json:"kind"`
	Reference string    `json:"text"`
	RequestID string    `json:"requestId"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// Deliver one command after regular mail. A slow registry has a separate
// deadline so mailbox polling and the next server can proceed.
func (r Relay) deliverOzonCommand(ctx context.Context, st *State) error {
	if len(st.OzonPending) == 0 {
		return nil
	}
	m := st.OzonPending[0]
	st.OzonPending = st.OzonPending[1:]
	if err := r.handleOzonSummary(ctx, st, m); err != nil {
		return err
	}
	if err := r.Store.Save(*st); err != nil {
		return fmt.Errorf("mailrelay: save pending Ozon commands: %w", err)
	}
	return nil
}

func (r Relay) handleOzonSummary(ctx context.Context, st *State, m Message) error {
	if m.From != domain.MailPhone || r.OzonSummary == nil {
		return nil
	}
	cmd, sender, ok := r.readOzonCommand(m)
	if !ok {
		return nil
	}
	now := r.now()
	if !cmd.ExpiresAt.After(now) || cmd.ExpiresAt.After(now.Add(ozonCommandMaxAge)) {
		return nil
	}
	maps.DeleteFunc(st.OzonRequests, func(_ string, expiry time.Time) bool { return !expiry.After(now) })
	if _, duplicate := st.OzonRequests[cmd.RequestID]; duplicate {
		return nil
	}
	open := r.OzonSummary(cmd.Reference)
	if open == nil || !cmd.ExpiresAt.After(r.now()) {
		return nil
	}
	if !r.claimOzonCommand(ctx, st, m) || !cmd.ExpiresAt.After(r.now()) {
		return nil
	}
	return r.openOzonSummary(ctx, st, cmd.RequestID, sender, now, open)
}

func (r Relay) readOzonCommand(m Message) (ozonCommand, string, bool) {
	o, err := r.Crypto.Open(m.Chat, m.From, m.Sealed)
	if err != nil {
		return ozonCommand{}, "", false
	}
	var cmd ozonCommand
	if err := json.Unmarshal(o.Plain, &cmd); err != nil || cmd.Kind != "open-ozon-summary-v1" {
		return ozonCommand{}, "", false
	}
	id, err := uuid.Parse(cmd.RequestID)
	return cmd, o.Sender, err == nil && id.String() == cmd.RequestID
}

func (r Relay) claimOzonCommand(ctx context.Context, st *State, m Message) bool {
	claimer, ok := r.Box.(interface {
		ClaimOzonSummary(context.Context, int64) (bool, error)
	})
	if !ok {
		return false
	}
	claimCtx, cancel := context.WithTimeout(ctx, ozonClaimTimeout)
	granted, err := claimer.ClaimOzonSummary(claimCtx, m.Seq)
	cancel()
	if err != nil {
		// ponytail: defer a bounded number of navigation commands without
		// blocking the mailbox. On overflow the phone can resubmit; a separate
		// durable command inbox would allow independent backpressure.
		if len(st.OzonPending) < ozonPendingLimit {
			st.OzonPending = append(st.OzonPending, m)
		}
		r.logf("mailrelay: claim Ozon summary: %v", err)
		return false
	}
	return granted
}

func (r Relay) openOzonSummary(ctx context.Context, st *State, requestID, sender string, now time.Time, open func() bool) error {
	if st.OzonRequests == nil {
		st.OzonRequests = map[string]time.Time{}
	}
	st.OzonRequests[requestID] = now.Add(ozonCommandMaxAge)
	// ponytail: persist before opening for at-most-once delivery. A crash between
	// these steps requires resending from Telegram. Durable UI delivery would
	// require an inbox with acknowledgement from the desktop page.
	if err := r.Store.Save(*st); err != nil {
		return fmt.Errorf("mailrelay: remember Ozon request: %w", err)
	}
	if !open() {
		return nil
	}
	if err := r.queueReply(st, ozonResultChat, Payload{
		Kind: "ozon-summary-accepted-v1", Request: requestID, RequestSender: sender,
	}, false); err != nil {
		return err
	}
	if err := r.Store.Save(*st); err != nil {
		return fmt.Errorf("mailrelay: save Ozon receipt: %w", err)
	}
	return r.flush(ctx, st)
}
