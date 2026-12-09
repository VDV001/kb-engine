package mailrelay_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/daniil/kb-engine/internal/usecase/mailrelay"
)

const recoverySender = "0123456789abcdef"

func recoveryQuestion(b *recoveryBox, counter uint64) {
	b.phone("c-1", recoverySender, counter, mailrelay.Payload{Kind: mailrelay.KindQuestionV2, Text: "вопрос"})
}

func recoveryRelay(b *recoveryBox, a mailrelay.Asker, s *store) mailrelay.Relay {
	return mailrelay.Relay{Box: b, Crypto: crypto{}, Asker: a, Store: s, Executor: "Ноутбук"}
}

func TestRelayReportsUnconfirmedClaimWithoutRetry(t *testing.T) {
	for _, delivered := range []bool{false, true} {
		name := "lost before claim"
		if delivered {
			name = "lost after claim"
		}
		t.Run(name, func(t *testing.T) {
			lost := errors.New("claim response lost")
			b := newRecoveryBox()
			b.claimErr, b.claimDelivered = lost, delivered
			recoveryQuestion(b, 7)
			a, s := &asker{}, &store{}
			if err := recoveryRelay(b, a, s).Tick(t.Context()); !errors.Is(err, lost) {
				t.Fatalf("first tick = %v", err)
			}
			b.claimErr = nil
			if err := recoveryRelay(b, a, s).Tick(t.Context()); err != nil {
				t.Fatal(err)
			}
			if b.claims != 1 || len(a.asked) != 0 {
				t.Fatalf("ambiguous claim repeated: claims=%d model=%v", b.claims, a.asked)
			}
			got := payloads(t, &b.box)
			if len(got) != 1 || got[0].Kind != "unconfirmed" || got[0].Request != "7" || got[0].RequestSender != recoverySender {
				t.Fatalf("recovered responses = %+v", got)
			}

			recoveryQuestion(b, 8)
			if err := recoveryRelay(b, a, s).Tick(t.Context()); err != nil {
				t.Fatal(err)
			}
			if b.claims != 2 || len(a.asked) != 1 {
				t.Fatalf("explicit new request: claims=%d model=%v", b.claims, a.asked)
			}
		})
	}
}

type stoppedAsker struct{}

func (stoppedAsker) Ask(context.Context, string, string) (string, string, error) {
	panic("simulated process exit during paid turn")
}

func TestRelayReportsInterruptedAcceptedRequest(t *testing.T) {
	b := newRecoveryBox()
	recoveryQuestion(b, 7)
	s := &store{}
	func() {
		defer func() {
			if got := recover(); got != "simulated process exit during paid turn" {
				t.Fatalf("process exit = %v", got)
			}
		}()
		_ = recoveryRelay(b, stoppedAsker{}, s).Tick(t.Context())
	}()
	if got := payloads(t, &b.box); len(got) != 1 || got[0].Kind != mailrelay.KindAccepted {
		t.Fatalf("responses before restart = %+v", got)
	}

	a := &asker{}
	if err := recoveryRelay(b, a, s).Tick(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := recoveryRelay(b, a, s).Tick(t.Context()); err != nil {
		t.Fatal(err)
	}
	if b.claims != 1 || len(a.asked) != 0 {
		t.Fatalf("interrupted request repeated: claims=%d model=%v", b.claims, a.asked)
	}
	got := payloads(t, &b.box)
	if len(got) != 2 || got[1].Kind != "interrupted" || got[1].Request != "7" || got[1].RequestSender != recoverySender {
		t.Fatalf("recovered responses = %+v", got)
	}
}

type cancellingAsker struct{ cancel context.CancelFunc }

func (a cancellingAsker) Ask(ctx context.Context, _, _ string) (string, string, error) {
	a.cancel()
	return "", "", ctx.Err()
}

func TestRelayReportsInterruptionAfterCancelledTurn(t *testing.T) {
	b := newRecoveryBox()
	recoveryQuestion(b, 7)
	s := &store{}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if err := recoveryRelay(b, cancellingAsker{cancel}, s).Tick(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled tick = %v", err)
	}
	if got := payloads(t, &b.box); len(got) != 1 || got[0].Kind != mailrelay.KindAccepted {
		t.Fatalf("responses before recovery = %+v", got)
	}
	a := &asker{}
	if err := recoveryRelay(b, a, s).Tick(t.Context()); err != nil {
		t.Fatal(err)
	}
	got := payloads(t, &b.box)
	if len(got) != 2 || got[1].Kind != "interrupted" || len(a.asked) != 0 || b.claims != 1 {
		t.Fatalf("recovered responses=%+v, claims=%d model=%v", got, b.claims, a.asked)
	}
}

func TestRelayResendsDurableAnswerAfterLostPostResponse(t *testing.T) {
	b := newRecoveryBox()
	recoveryQuestion(b, 7)
	b.answerErr = errors.New("connection lost on final post")
	a, s := &asker{}, &store{}
	if err := recoveryRelay(b, a, s).Tick(t.Context()); !errors.Is(err, b.answerErr) || len(s.st.Outbox) != 1 {
		t.Fatalf("first tick = %v, outbox=%+v", err, s.st.Outbox)
	}
	b.answerErr = nil
	if err := recoveryRelay(b, a, s).Tick(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(b.answers) != 2 || !bytes.Equal(b.answers[0], b.answers[1]) || b.claims != 1 || len(a.asked) != 1 {
		t.Fatalf("restart sent %d answers, claims=%d model=%v", len(b.answers), b.claims, a.asked)
	}
	got := payloads(t, &b.box)
	if len(got) != 2 || got[1].Kind != mailrelay.KindAnswer || got[1].Request != "7" {
		t.Fatalf("responses = %+v", got)
	}
}

type recoveryBox struct {
	box
	claimed        map[int64]bool
	claims         int
	claimErr       error
	claimDelivered bool
	answerErr      error
	answers        [][]byte
}

func newRecoveryBox() *recoveryBox { return &recoveryBox{claimed: make(map[int64]bool)} }

func (b *recoveryBox) Claim(_ context.Context, seq int64) (bool, error) {
	b.claims++
	if b.claimed[seq] {
		return false, nil
	}
	if b.claimErr != nil {
		b.claimed[seq] = b.claimDelivered
		return false, b.claimErr
	}
	b.claimed[seq] = true
	return true, nil
}

func (b *recoveryBox) Post(ctx context.Context, chat string, sealed []byte) (int64, error) {
	var env fakeSealed
	if err := json.Unmarshal(sealed, &env); err != nil {
		return 0, err
	}
	var p mailrelay.Payload
	if err := json.Unmarshal(env.Plain, &p); err != nil {
		return 0, err
	}
	if p.Kind == mailrelay.KindAnswer {
		b.answers = append(b.answers, bytes.Clone(sealed))
		if b.answerErr != nil {
			return 0, b.answerErr
		}
	}
	return b.box.Post(ctx, chat, sealed)
}
