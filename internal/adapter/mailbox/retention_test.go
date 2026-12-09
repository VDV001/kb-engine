package mailbox_test

import (
	"bytes"
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/blob"
	"github.com/daniil/kb-engine/internal/adapter/mailbox"
	"github.com/daniil/kb-engine/internal/domain"
)

const mailboxLog = "users/owner/mail/log.jsonl"

func legacyLine(seq int, side domain.MailSide, at time.Time, encodedCiphertext string) string {
	return fmt.Sprintf("{\"seq\":%d,\"chat\":\"a\",\"from\":%q,\"at\":%q,\"sealed\":\"%s\"}\n",
		seq, side, at.UTC().Format(time.RFC3339Nano), encodedCiphertext)
}

func TestSincePrunesExpiredLegacyRowsAndPreservesSequence(t *testing.T) {
	ctx := t.Context()
	st, raw, id := setup(t)
	now := time.Now()
	const oldCipher = "b2xk"
	const currentCipher = "bmV3"
	legacy := legacyLine(41, domain.MailDesk, now, currentCipher) +
		legacyLine(42, domain.MailPhone, now.Add(-31*24*time.Hour), oldCipher)
	if _, err := raw.Put(ctx, mailboxLog, []byte(legacy), ""); err != nil {
		t.Fatal(err)
	}
	page, err := st.Since(ctx, id, 0, 1)
	if err != nil || page.More || page.First != 41 || len(page.Messages) != 1 || page.Messages[0].Seq() != 41 {
		t.Fatalf("retained page = %+v, %v; want only sequence 41", page, err)
	}
	stored, err := raw.Get(ctx, mailboxLog)
	if err != nil || bytes.Contains(stored.Data, []byte(oldCipher)) || !bytes.Contains(stored.Data, []byte(currentCipher)) {
		t.Fatalf("compacted legacy object = %s, %v", stored.Data, err)
	}
	granted, err := st.Claim(ctx, id, 42)
	if err != nil || granted {
		t.Fatalf("claim expired sequence = %v, %v; want false, nil", granted, err)
	}
	m := msg(t, "a", domain.MailDesk, "after compaction")
	got, err := st.Append(ctx, id, m)
	if err != nil || got.Seq() != 43 {
		t.Fatalf("append after expiry = %d, %v; want sequence 43", got.Seq(), err)
	}
}

func TestClaimCannotExecuteExpiredRowsBeforeAnyPoll(t *testing.T) {
	ctx := t.Context()
	st, raw, id := setup(t)
	legacy := legacyLine(7, domain.MailPhone, time.Now().Add(-31*24*time.Hour), "b2xk")
	if _, err := raw.Put(ctx, mailboxLog, []byte(legacy), ""); err != nil {
		t.Fatal(err)
	}
	granted, err := st.Claim(ctx, id, 7)
	if err != nil || granted {
		t.Fatalf("claim expired sequence = %v, %v; want false, nil", granted, err)
	}
	page, err := st.Since(ctx, id, 0, 0)
	if err != nil || len(page.Messages) != 0 || page.More || page.First != 8 {
		t.Fatalf("pruned page = %+v, %v; want empty page at sequence 8", page, err)
	}
	after := mailbox.Store{Blob: raw}
	got, err := after.Append(ctx, id, msg(t, "a", domain.MailDesk, "after restart"))
	if err != nil || got.Seq() != 8 {
		t.Fatalf("append after restart = %d, %v; want sequence 8", got.Seq(), err)
	}
}

func TestUnchangedMailboxPrunesAtRetentionBoundary(t *testing.T) {
	ctx := t.Context()
	st, raw, id := setup(t)
	at := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	now := at.Add(mailbox.Retention - time.Second)
	st.Now = func() time.Time { return now }
	st.Seen = &mailbox.Seen{}
	if _, err := raw.Put(ctx, mailboxLog, []byte(legacyLine(5, domain.MailPhone, at, "b2xk")), ""); err != nil {
		t.Fatal(err)
	}
	page, err := st.Since(ctx, id, 0, 0)
	if err != nil || len(page.Messages) != 1 || page.First != 5 {
		t.Fatalf("before retention boundary: %+v, %v", page, err)
	}
	now = at.Add(mailbox.Retention)
	page, err = st.Since(ctx, id, 5, 0)
	if err != nil || len(page.Messages) != 0 || page.First != 6 {
		t.Fatalf("at retention boundary with cached ETag: %+v, %v", page, err)
	}
	stored, err := raw.Get(ctx, mailboxLog)
	if err != nil || bytes.Contains(stored.Data, []byte("b2xk")) {
		t.Fatalf("expired cached ciphertext still present: %s, %v", stored.Data, err)
	}
}

type concurrentCompactionStore struct {
	blob.Store
	once   sync.Once
	append func()
}

func (s *concurrentCompactionStore) Put(ctx context.Context, key string, data []byte, etag string) (string, error) {
	s.once.Do(s.append)
	return s.Store.Put(ctx, key, data, etag)
}

func TestCompactionPreservesConcurrentAppend(t *testing.T) {
	ctx := t.Context()
	writer, raw, id := setup(t)
	now := time.Now()
	stale := legacyLine(7, domain.MailPhone, now.Add(-mailbox.Retention-time.Hour), "b2xk")
	if _, err := raw.Put(ctx, mailboxLog, []byte(stale), ""); err != nil {
		t.Fatal(err)
	}
	interleaved := false
	store := &concurrentCompactionStore{Store: raw, append: func() {
		got, err := writer.Append(ctx, id, msg(t, "a", domain.MailDesk, "concurrent"))
		if err != nil || got.Seq() != 8 {
			t.Fatalf("concurrent append = %d, %v; want sequence 8", got.Seq(), err)
		}
		interleaved = true
	}}
	reader := mailbox.Store{Blob: store}
	page, err := reader.Since(ctx, id, 0, 0)
	if err != nil || !interleaved || len(page.Messages) != 1 || page.First != 8 || string(page.Messages[0].Sealed()) != "concurrent" {
		t.Fatalf("compaction lost concurrent row = %+v, %v", page, err)
	}
}

type unavailableCompactionStore struct {
	blob.Store
	putAttempts int
}

func (s *unavailableCompactionStore) Put(context.Context, string, []byte, string) (string, error) {
	s.putAttempts++
	return "", blob.ErrTransient
}

func TestSinceReturnsFreshRowsWhenCompactionWriteFails(t *testing.T) {
	ctx := t.Context()
	_, raw, id := setup(t)
	now := time.Now()
	legacy := legacyLine(1, domain.MailPhone, now.Add(-mailbox.Retention-time.Hour), "b2xk") +
		legacyLine(2, domain.MailDesk, now, "bmV3")
	if _, err := raw.Put(ctx, mailboxLog, []byte(legacy), ""); err != nil {
		t.Fatal(err)
	}
	storage := &unavailableCompactionStore{Store: raw}
	st := mailbox.Store{Blob: storage, Seen: &mailbox.Seen{}}
	page, err := st.Since(ctx, id, 0, 0)
	if err != nil || len(page.Messages) != 1 || page.First != 2 || page.Messages[0].Seq() != 2 {
		t.Fatalf("fresh page with failed compaction = %+v, %v", page, err)
	}
	if storage.putAttempts != 1 {
		t.Fatalf("compaction attempted %d writes, want one", storage.putAttempts)
	}
	page, err = st.Since(ctx, id, 2, 0)
	if err != nil || len(page.Messages) != 0 || page.First != 2 || storage.putAttempts != 2 {
		t.Fatalf("compaction was not retried on the next poll: page=%+v, writes=%d, err=%v", page, storage.putAttempts, err)
	}
}

type expireDuringClaimStore struct {
	blob.Store
	expire func()
}

func (s expireDuringClaimStore) Get(ctx context.Context, key string) (blob.Object, error) {
	if key == "users/owner/mail/claims.json" {
		s.expire()
	}
	return s.Store.Get(ctx, key)
}

func TestClaimRejectsTargetThatExpiresDuringReservation(t *testing.T) {
	ctx := t.Context()
	st, raw, id := setup(t)
	at := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	now := at.Add(mailbox.Retention - time.Second)
	st.Now = func() time.Time { return now }
	legacy := legacyLine(41, domain.MailDesk, now, "bmV3") +
		legacyLine(42, domain.MailPhone, at, "b2xk")
	if _, err := raw.Put(ctx, mailboxLog, []byte(legacy), ""); err != nil {
		t.Fatal(err)
	}
	claimant := st
	claimant.Blob = expireDuringClaimStore{Store: raw, expire: func() {
		now = at.Add(mailbox.Retention)
		page, err := st.Since(ctx, id, 0, 0)
		if err != nil || len(page.Messages) != 1 || page.First != 41 {
			t.Fatalf("compaction while claiming = %+v, %v", page, err)
		}
	}}
	granted, err := claimant.Claim(ctx, id, 42)
	if err != nil || granted {
		t.Fatalf("claim expired during reservation = %v, %v; want false, nil", granted, err)
	}
}
