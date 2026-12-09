package mailbox_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/daniil/kb-engine/internal/adapter/blob"
	"github.com/daniil/kb-engine/internal/domain"
)

func TestClaimAllowsOneDesktop(t *testing.T) {
	ctx := t.Context()
	st, _, id := setup(t)
	m, err := st.Append(ctx, id, msg(t, "a", domain.MailPhone, "sealed question"))
	if err != nil {
		t.Fatal(err)
	}
	var winners atomic.Int32
	var wg sync.WaitGroup
	for range 6 {
		wg.Go(func() {
			got, err := st.Claim(ctx, id, m.Seq())
			if err != nil {
				t.Error(err)
			}
			if got {
				winners.Add(1)
			}
		})
	}
	wg.Wait()
	if got := winners.Load(); got != 1 {
		t.Fatalf("got %d permissions to execute the same request, want 1", got)
	}
	if _, err := st.Append(ctx, id, msg(t, "a", domain.MailDesk, "sealed answer")); err != nil {
		t.Fatal(err)
	}
	for _, seq := range []int64{m.Seq(), m.Seq() + 1, m.Seq() + 2} {
		if got, err := st.Claim(ctx, id, seq); err != nil || got {
			t.Errorf("claimed a used, desk, or absent message %d: %v, %v", seq, got, err)
		}
	}
}

func TestClaimDoesNotGrantAfterAmbiguousStorageWrite(t *testing.T) {
	ctx := t.Context()
	st, raw, id := setup(t)
	m, err := st.Append(ctx, id, msg(t, "a", domain.MailPhone, "sealed question"))
	if err != nil {
		t.Fatal(err)
	}
	st.Blob = committedClaim{raw}
	if got, err := st.Claim(ctx, id, m.Seq()); !errors.Is(err, blob.ErrTransient) || got {
		t.Fatalf("claim after ambiguous write = %v, %v, want uncertainty without permission", got, err)
	}
	st.Blob = raw
	if got, err := st.Claim(ctx, id, m.Seq()); err != nil || got {
		t.Fatalf("retry after ambiguous write = %v, %v, want refusal", got, err)
	}
	unknown, err := domain.NewUserID("another")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := st.Claim(ctx, unknown, m.Seq()); got || err != nil {
		t.Fatalf("claim in an absent mailbox = %v, %v", got, err)
	}
}

func TestClaimFloorRejectsAStaleMailboxRead(t *testing.T) {
	ctx := t.Context()
	st, raw, id := setup(t)
	st.Keep = 1
	first, err := st.Append(ctx, id, msg(t, "a", domain.MailPhone, "first"))
	if err != nil {
		t.Fatal(err)
	}
	const logKey = "users/owner/mail/log.jsonl"
	old, err := raw.Get(ctx, logKey)
	if err != nil {
		t.Fatal(err)
	}
	second, err := st.Append(ctx, id, msg(t, "a", domain.MailPhone, "second"))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := st.Claim(ctx, id, second.Seq()); !got || err != nil {
		t.Fatalf("claim from retained log = %v, %v", got, err)
	}
	st.Blob = staleMailLog{Store: raw, key: logKey, old: old}
	if got, err := st.Claim(ctx, id, first.Seq()); got || err != nil {
		t.Fatalf("claim before the advancing floor = %v, %v", got, err)
	}
}

type staleMailLog struct {
	blob.Store
	key string
	old blob.Object
}

func (s staleMailLog) Get(ctx context.Context, key string) (blob.Object, error) {
	if key == s.key {
		return s.old, nil
	}
	return s.Store.Get(ctx, key)
}

type committedClaim struct{ blob.Store }

func (s committedClaim) Put(ctx context.Context, key string, data []byte, match string) (string, error) {
	if _, err := s.Store.Put(ctx, key, data, match); err != nil {
		return "", err
	}
	return "", errors.Join(blob.ErrTransient, errors.New("lost write response"))
}
