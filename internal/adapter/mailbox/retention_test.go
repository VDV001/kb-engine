package mailbox_test

import (
	"bytes"
	"fmt"
	"testing"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/mailbox"
	"github.com/daniil/kb-engine/internal/domain"
)

const mailboxLog = "users/owner/mail/log.jsonl"

func legacyLine(seq int, side domain.MailSide, at time.Time, sealed []byte) string {
	return fmt.Sprintf("{\"seq\":%d,\"chat\":\"a\",\"from\":%q,\"at\":%q,\"sealed\":\"%s\"}\n",
		seq, side, at.UTC().Format(time.RFC3339Nano), sealed)
}

func TestSincePrunesExpiredLegacyRowsAndPreservesSequence(t *testing.T) {
	ctx := t.Context()
	st, raw, id := setup(t)
	now := time.Now()
	const oldCipher = "b2xk"
	const currentCipher = "bmV3"
	legacy := legacyLine(41, domain.MailDesk, now, []byte(currentCipher)) +
		legacyLine(42, domain.MailPhone, now.Add(-31*24*time.Hour), []byte(oldCipher))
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
	legacy := legacyLine(7, domain.MailPhone, time.Now().Add(-31*24*time.Hour), []byte("b2xk"))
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
