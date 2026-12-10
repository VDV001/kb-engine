package mailrelay_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/daniil/kb-engine/internal/domain"
	"github.com/daniil/kb-engine/internal/usecase/mailrelay"
)

const (
	ozonChat = "ozon-summary-command-v1"
	ozonRef  = "0123456789abcdef0123456789abcdef"
)

type ozonBox struct {
	box
	claims   []int64
	claimErr error
	onClaim  func()
}

func (b *ozonBox) ClaimOzonSummary(_ context.Context, seq int64) (bool, error) {
	b.claims = append(b.claims, seq)
	if b.onClaim != nil {
		b.onClaim()
	}
	return seq != 4, b.claimErr // устройство четвёртой команды отозвано
}

func TestOzonClaimOutageDoesNotDelayOrdinaryChatAndRetries(t *testing.T) {
	now := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	b, s, a := &ozonBox{claimErr: errors.New("registry unavailable")}, &store{}, &asker{}
	b.command(ozonChat, ozonRef, "31d5bd53-1a49-47f3-92c4-217ee8c752aa", now.Add(time.Minute))
	b.phone("normal-chat", "phone", 2, q("question"))
	b.onClaim = func() {
		if len(a.asked) != 1 {
			t.Fatal("regular message still waiting when Ozon claim started")
		}
	}
	opened := 0
	r := newRelay(&b.box, a, s)
	r.Box = b
	r.Now = func() time.Time { return now }
	r.OzonSummary = func(string) func() bool {
		return func() bool { opened++; return true }
	}
	if err := r.Tick(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(a.asked) != 1 || opened != 0 || len(b.claims) != 1 {
		t.Fatalf("during outage: questions=%v, opened=%d, claims=%v", a.asked, opened, b.claims)
	}
	b.claimErr = nil
	if err := r.Tick(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(a.asked) != 1 || opened != 1 || !slices.Equal(b.claims, []int64{1, 1}) {
		t.Fatalf("after recovery: questions=%v, opened=%d, claims=%v", a.asked, opened, b.claims)
	}
}

func (b *ozonBox) command(chat, ref, id string, expires time.Time) {
	seq := int64(len(b.msgs) + 1)
	plain, _ := json.Marshal(map[string]any{
		"kind": "open-ozon-summary-v1", "text": ref, "requestId": id, "expiresAt": expires,
	})
	sealed, _ := json.Marshal(fakeSealed{Sender: "phone", Counter: uint64(seq), Plain: plain})
	b.msgs = append(b.msgs, mailrelay.Message{Seq: seq, Chat: chat, From: domain.MailPhone, Sealed: sealed})
}

type ozonExpiryCrypto struct {
	crypto
	afterOpen func()
}

func (c ozonExpiryCrypto) Open(chat string, from domain.MailSide, sealed []byte) (mailrelay.Opened, error) {
	opened, err := c.crypto.Open(chat, from, sealed)
	c.afterOpen()
	return opened, err
}

func TestOzonCommandThatExpiresDuringDecryptDoesNotClaim(t *testing.T) {
	now := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	b := &ozonBox{}
	b.command(ozonChat, ozonRef, "31d5bd53-1a49-47f3-92c4-217ee8c752aa", now.Add(time.Second))
	r := newRelay(&b.box, &asker{}, &store{})
	r.Box = b
	r.Now = func() time.Time { return now }
	r.Crypto = ozonExpiryCrypto{afterOpen: func() { now = now.Add(2 * time.Second) }}
	r.OzonSummary = func(string) func() bool {
		return func() bool {
			t.Fatal("expired summary opened")
			return false
		}
	}
	if err := r.Tick(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(b.claims) != 0 {
		t.Fatalf("expired summary reserved a claim: %v", b.claims)
	}
}

func TestOzonPhoneCommandClaimsOnlyAnOwnedCurrentSummaryOnce(t *testing.T) {
	const id = "31d5bd53-1a49-47f3-92c4-217ee8c752aa"
	const revoked = "31d5bd53-1a49-47f3-92c4-217ee8c752ab"
	now := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	b, s, a := &ozonBox{}, &store{}, &asker{}
	b.command(ozonChat, "ffffffffffffffffffffffffffffffff", id, now.Add(time.Minute))
	b.command(ozonChat, ozonRef, id, now.Add(-time.Minute))
	b.command("ordinary-chat", ozonRef, id, now.Add(time.Minute))
	b.command(ozonChat, ozonRef, revoked, now.Add(time.Minute))
	b.command(ozonChat, ozonRef, id, now.Add(time.Minute))
	opened := 0
	r := newRelay(&b.box, a, s)
	r.Box = b
	r.Now = func() time.Time { return now }
	r.OzonSummary = func(ref string) func() bool {
		if ref != ozonRef {
			return nil
		}
		return func() bool { opened++; return true }
	}
	if err := r.Tick(t.Context()); err != nil {
		t.Fatal(err)
	}
	b.command(ozonChat, ozonRef, id, now.Add(time.Minute))
	for range 5 {
		if err := r.Tick(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if opened != 1 || !slices.Equal(b.claims, []int64{4, 5}) || len(a.asked) != 0 {
		t.Fatalf("opened=%d claims=%v model=%v", opened, b.claims, a.asked)
	}
	replies := payloads(t, &b.box)
	if len(replies) != 1 || replies[0].Kind != "ozon-summary-accepted-v1" || replies[0].Request != id {
		t.Fatalf("replies=%+v", replies)
	}
}
