package mailrelay_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/daniil/kb-engine/internal/usecase/mailrelay"
)

func TestUpgradeReplaysPendingV2WithoutRepeatingLegacyAcrossRestart(t *testing.T) {
	b, initial, now := legacyPhoneState()
	s := &jsonRelayStore{}
	if err := s.Save(initial); err != nil {
		t.Fatal(err)
	}
	a := &asker{}
	run := func() error {
		return (mailrelay.Relay{Box: b, Crypto: crypto{}, Asker: a, Store: s, KeyID: "existing", Now: func() time.Time { return now }}).Tick(t.Context())
	}
	if err := run(); !errors.Is(err, errReplayInterrupted) {
		t.Fatalf("first run did not stop after the first page: %v", err)
	}
	if want := []string{"w-existing|доставить после обновления"}; !slices.Equal(a.asked, want) {
		t.Fatalf("first page called the model with %q, want %q; polling cursors %v", a.asked, want, b.cursors)
	}
	st, err := s.Load()
	if err != nil {
		t.Fatal(err)
	}
	if st.After < initial.After {
		t.Fatalf("rollback-visible cursor moved backwards from %d to %d", initial.After, st.After)
	}
	if err := run(); err != nil {
		t.Fatal(err)
	}
	want := []string{"w-existing|доставить после обновления", "|второй ожидающий", "w-existing|новый старый формат"}
	if !slices.Equal(a.asked, want) || !slices.Equal(b.cursors[:3], []int64{0, 2, 2}) {
		t.Fatalf("after restart asked %q; want %q; polling cursors %v", a.asked, want, b.cursors)
	}
}

func TestUpgradeAfterRollbackNeverRepeatsGrantedV2(t *testing.T) {
	b, initial, now := legacyPhoneState()
	s := &jsonRelayStore{}
	if err := s.Save(initial); err != nil {
		t.Fatal(err)
	}
	a := &asker{}
	r := mailrelay.Relay{Box: b, Crypto: crypto{}, Asker: a, Store: s, KeyID: "existing", Now: func() time.Time { return now }}
	if err := r.Tick(t.Context()); !errors.Is(err, errReplayInterrupted) || len(a.asked) != 1 {
		t.Fatalf("first replay before rollback = %q, %v", a.asked, err)
	}
	st, err := s.Load()
	if err != nil {
		t.Fatal(err)
	}
	// Старое окно перезаписывает JSON, отбрасывая неизвестные поля.
	old := mailrelay.State{After: st.After, DeskCounter: st.DeskCounter, Seen: st.Seen, Chats: st.Chats,
		Outbox: st.Outbox, KeyID: st.KeyID, Start: st.Start}
	if err := s.Save(old); err != nil {
		t.Fatal(err)
	}
	if err := r.Tick(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(a.asked) != 3 || a.asked[1] != "|второй ожидающий" {
		t.Fatalf("re-upgrade after the old state was saved: %q", a.asked)
	}
}

var errReplayInterrupted = errors.New("page request interrupted")

func legacyPhoneState() (*migrationBox, mailrelay.State, time.Time) {
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	b := &migrationBox{claimBox: claimBox{claimed: map[int64]bool{}}}
	b.phone("c-1", "A", 1, q("старый уже был"))
	b.phone("c-1", "A", 2, mailrelay.Payload{Kind: mailrelay.KindQuestionV2, Text: "доставить после обновления"})
	b.phone("legacy", "unknown", 1, q("старый без счетчика тоже пропустить"))
	b.phone("c-2", "A", 4, mailrelay.Payload{Kind: mailrelay.KindQuestionV2, Text: "второй ожидающий"})
	b.phone("c-1", "A", 5, q("новый старый формат"))
	for i := range b.msgs {
		b.msgs[i].At = now
	}
	return b, mailrelay.State{
		After: 4, KeyID: "existing", Start: now,
		Seen:  map[string]uint64{"c-1|phone|A": 4, "c-2|phone|A": 4},
		Chats: map[string]string{"c-1": "w-existing"},
	}, now
}

type migrationBox struct {
	claimBox
	cursors []int64
}

func (b *migrationBox) Since(ctx context.Context, after int64) (mailrelay.Page, error) {
	b.cursors = append(b.cursors, after)
	if len(b.cursors) == 2 {
		return mailrelay.Page{}, errReplayInterrupted
	}
	p, err := b.box.Since(ctx, after)
	if len(p.Messages) > 2 {
		p.Messages = p.Messages[:2]
		p.More = true
	}
	return p, err
}

type jsonRelayStore struct{ state []byte }

func (s *jsonRelayStore) Load() (mailrelay.State, error) {
	var st mailrelay.State
	err := json.Unmarshal(s.state, &st)
	return st, err
}

func (s *jsonRelayStore) Save(st mailrelay.State) error {
	raw, err := json.Marshal(st)
	if err == nil {
		s.state = raw
	}
	return err
}
