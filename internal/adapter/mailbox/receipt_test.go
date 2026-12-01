package mailbox_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/daniil/kb-engine/internal/adapter/blob"
	"github.com/daniil/kb-engine/internal/domain"
)

func TestClaimRemembersCiphertextAfterMailboxEviction(t *testing.T) {
	ctx := t.Context()
	st, _, id := setup(t)
	st.Keep = 1
	original := msg(t, "a", domain.MailPhone, "sealed question")
	first, err := st.Append(ctx, id, original)
	if err != nil {
		t.Fatal(err)
	}
	if granted, err := st.Claim(ctx, id, first.Seq()); !granted || err != nil {
		t.Fatalf("first claim = %v, %v", granted, err)
	}
	if _, err := st.Append(ctx, id, msg(t, "a", domain.MailDesk, "sealed reply")); err != nil {
		t.Fatal(err)
	}
	replayed, err := st.Append(ctx, id, original)
	if err != nil || replayed.Seq() <= first.Seq() {
		t.Fatalf("evicted request must have a new sequence on append: %d, %v", replayed.Seq(), err)
	}
	if granted, err := st.Claim(ctx, id, replayed.Seq()); granted || err != nil {
		t.Errorf("replayed ciphertext allowed another execution: %v, %v", granted, err)
	}

	other, err := domain.NewUserID("another")
	if err != nil {
		t.Fatal(err)
	}
	theirs, err := st.Append(ctx, other, original)
	if err != nil {
		t.Fatal(err)
	}
	if granted, err := st.Claim(ctx, other, theirs.Seq()); !granted || err != nil {
		t.Errorf("another tenant's receipt was blocked: %v, %v", granted, err)
	}
}

func TestClaimNeverGrantsAfterAmbiguousReceiptWrite(t *testing.T) {
	ctx := t.Context()
	st, raw, id := setup(t)
	st.Keep = 1
	original := msg(t, "a", domain.MailPhone, "sealed question")
	first, err := st.Append(ctx, id, original)
	if err != nil {
		t.Fatal(err)
	}
	st.Blob = committedReceipt{raw}
	if granted, err := st.Claim(ctx, id, first.Seq()); granted || !errors.Is(err, blob.ErrTransient) {
		t.Fatalf("uncertain receipt result granted execution: %v, %v", granted, err)
	}
	st.Blob = raw
	if _, err := st.Append(ctx, id, msg(t, "a", domain.MailDesk, "another sealed line")); err != nil {
		t.Fatal(err)
	}
	replayed, err := st.Append(ctx, id, original)
	if err != nil || replayed.Seq() <= first.Seq() {
		t.Fatalf("replayed request: %d, %v", replayed.Seq(), err)
	}
	if granted, err := st.Claim(ctx, id, replayed.Seq()); granted || err != nil {
		t.Fatalf("retry after ambiguous receipt granted execution: %v, %v", granted, err)
	}
}

type committedReceipt struct{ blob.Store }

func (s committedReceipt) Put(ctx context.Context, key string, data []byte, match string) (string, error) {
	etag, err := s.Store.Put(ctx, key, data, match)
	if err == nil && strings.HasPrefix(key, "users/owner/mail/claims/") {
		return "", blob.ErrTransient
	}
	return etag, err
}
