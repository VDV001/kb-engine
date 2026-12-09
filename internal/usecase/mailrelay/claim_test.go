package mailrelay_test

import (
	"context"
	"errors"
	"testing"

	"github.com/daniil/kb-engine/internal/usecase/mailrelay"
)

func TestOnlyClaimingDesktopExecutesPhoneRequest(t *testing.T) {
	b := &claimBox{claimed: map[int64]bool{}}
	b.phone("c-1", "0123456789abcdef", 7, mailrelay.Payload{Kind: "question-v2", Text: "вопрос"})
	first, second := &asker{}, &asker{}
	run := func(a *asker, name string) error {
		r := mailrelay.Relay{Box: b, Crypto: crypto{}, Asker: a, Store: &store{}, Executor: name}
		return r.Tick(t.Context())
	}
	if err := run(first, "Ноутбук"); err != nil {
		t.Fatal(err)
	}
	if err := run(second, "Рабочий компьютер"); err != nil {
		t.Fatal(err)
	}
	if len(first.asked) != 1 || len(second.asked) != 0 {
		t.Fatalf("model calls are %d + %d, want 1 + 0", len(first.asked), len(second.asked))
	}
	got := payloads(t, &b.box)
	if len(got) != 2 || got[0].Kind != mailrelay.KindAccepted || got[1].Kind != mailrelay.KindAnswer {
		t.Fatalf("responses: %+v", got)
	}
	for _, p := range got {
		if p.Executor != "Ноутбук" || p.Request != "7" || p.RequestSender != "0123456789abcdef" {
			t.Errorf("response missing original identity: %+v", p)
		}
	}
}

func TestRelayDoesNotExecuteAfterLostClaimResponse(t *testing.T) {
	lost := errors.New("claim response lost")
	b := &claimBox{claimed: map[int64]bool{}, fail: lost}
	b.phone("c-1", "A", 1, q("вопрос со старого телефона"))
	a, s := &asker{}, &store{}
	r := mailrelay.Relay{Box: b, Crypto: crypto{}, Asker: a, Store: s, Executor: "Ноутбук"}
	if err := r.Tick(t.Context()); !errors.Is(err, lost) || len(a.asked) != 0 {
		t.Fatalf("ambiguous response started work: %v, %v", a.asked, err)
	}
	b.fail = nil
	if err := r.Tick(t.Context()); err != nil || len(a.asked) != 0 {
		t.Fatalf("paid work started after retry: %v, %v", a.asked, err)
	}
	if s.st.After != int64(len(b.msgs)) {
		t.Fatalf("the mailbox cursor stopped at %d, total messages=%d", s.st.After, len(b.msgs))
	}
	if got := payloads(t, &b.box); len(got) != 1 || got[0].Kind != mailrelay.KindUnconfirmed {
		t.Fatalf("responses after ambiguous legacy claim: %+v", got)
	}
}

type claimBox struct {
	box
	claimed map[int64]bool
	fail    error
}

func (b *claimBox) Claim(_ context.Context, seq int64) (bool, error) {
	if b.claimed[seq] {
		return false, nil
	}
	b.claimed[seq] = true
	return b.fail == nil, b.fail
}
