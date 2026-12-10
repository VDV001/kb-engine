package mailbox

import (
	"cmp"
	"context"
	"crypto/sha256"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"slices"

	"github.com/daniil/kb-engine/internal/adapter/blob"
	"github.com/daniil/kb-engine/internal/domain"
)

var errClaimDenied = errors.New("mailbox: request unavailable")

// claimLog survives both normal appends and rewrites by an older server. The
// floor only advances, so a reader with an older log cannot reclaim a pruned
// request. Neither names nor content of requests are stored here.
type claimLog struct {
	Floor   int64   `json:"floor"`
	Granted []int64 `json:"granted"`
}

// Claim grants one desk permission to execute a retained phone message.
//
// ponytail: one small receipt per distinct ciphertext until tenant purge.
// Compact the receipts if object count becomes expensive. A lost grant or
// a crash after claiming requires a fresh request. Automatic takeover needs
// execution fencing and model-provider idempotency.
func (s Store) Claim(ctx context.Context, id domain.UserID, seq int64) (bool, error) {
	return s.claim(ctx, id, seq, false)
}

// ClaimOzonSummary uses its own reservations so a legacy generic claim can
// neither authorize execution nor consume the Ozon reservation.
func (s Store) ClaimOzonSummary(ctx context.Context, id domain.UserID, seq int64) (bool, error) {
	return s.claim(ctx, id, seq, true)
}

func (s Store) claim(ctx context.Context, id domain.UserID, seq int64, command bool) (bool, error) {
	first, line, err := s.claimTarget(ctx, id, seq)
	if err != nil || first == 0 {
		return false, err
	}
	if command != (line.Chat == domain.OzonSummaryCommandChat) {
		return false, nil
	}
	namespace := "claims"
	if command {
		active, err := s.commandPhoneActive(ctx, id, line.Phone.source())
		if err != nil || !active {
			return false, err
		}
		namespace = "ozon-summary-claims"
	}
	prefix := "users/" + id.String() + "/mail/"
	granted, err := s.reserveSequence(ctx, prefix+namespace+".json", first, seq)
	if err != nil || !granted {
		return false, err
	}
	// CAS guards active rows. The create-only receipt also covers an identical
	// ciphertext posted after the original row was evicted and renumbered.
	digest := sha256.Sum256(line.Sealed)
	_, err = s.Blob.Put(ctx, fmt.Sprintf("%s%s/%x", prefix, namespace, digest), []byte{1}, "")
	switch {
	case errors.Is(err, blob.ErrConflict):
		return false, nil
	case err != nil:
		return false, fmt.Errorf("mailbox: write claim receipt: %w", err)
	}
	if command {
		// ponytail: the registry and claim receipt are separate objects. The
		// final read decides whether to release the grant. A revoked pairing
		// or registry outage during reservation can consume the claim.
		// Atomic revocation and grant would need a shared transaction.
		return s.commandPhoneActive(ctx, id, line.Phone.source())
	}
	return true, nil
}

// claimWrites records an ambiguous write while blob.Update resolves conflicts.
type claimWrites struct {
	blob.Store
	uncertain error
}

func (s *claimWrites) Put(ctx context.Context, key string, data []byte, match string) (string, error) {
	etag, err := s.Store.Put(ctx, key, data, match)
	if errors.Is(err, blob.ErrTransient) {
		s.uncertain = err
	}
	return etag, err
}

func (s Store) reserveSequence(ctx context.Context, claims string, first, seq int64) (bool, error) {
	change := func(raw []byte) ([]byte, error) {
		var log claimLog
		if err := json.Unmarshal(raw, &log); err != nil {
			return nil, fmt.Errorf("mailbox: broken claim log: %w", err)
		}
		log.Floor = max(log.Floor, first)
		if seq < log.Floor || slices.Contains(log.Granted, seq) {
			return nil, errClaimDenied
		}
		log.Granted = slices.DeleteFunc(log.Granted, func(n int64) bool { return n < log.Floor })
		log.Granted = append(log.Granted, seq)
		return json.Marshal(log)
	}
	writer := &claimWrites{Store: s.Blob}
	err := blob.Update(ctx, writer, claims, change)
	if errors.Is(err, blob.ErrNotFound) {
		initial, marshalErr := json.Marshal(claimLog{Floor: first, Granted: []int64{seq}})
		if marshalErr != nil {
			return false, marshalErr
		}
		_, err = writer.Put(ctx, claims, initial, "")
		if errors.Is(err, blob.ErrConflict) || errors.Is(err, blob.ErrTransient) {
			err = blob.Update(ctx, writer, claims, change)
		}
	}
	if errors.Is(err, errClaimDenied) {
		if writer.uncertain != nil {
			return false, fmt.Errorf("mailbox: claim result unconfirmed: %w", writer.uncertain)
		}
		return false, nil // a different attempt already claimed it, or the request expired
	}
	return err == nil, err
}

func (s Store) claimTarget(ctx context.Context, id domain.UserID, seq int64) (int64, lineDTO, error) {
	o, err := s.Blob.Get(ctx, key(id))
	switch {
	case errors.Is(err, blob.ErrNotFound):
		return 0, lineDTO{}, nil
	case err != nil:
		return 0, lineDTO{}, err
	}
	lines, err := decode(o.Data)
	if err != nil {
		return 0, lineDTO{}, err
	}
	i, found := slices.BinarySearchFunc(lines, seq, func(line lineDTO, seq int64) int {
		return cmp.Compare(line.Seq, seq)
	})
	if !found || lines[i].From != string(domain.MailPhone) {
		return 0, lineDTO{}, nil
	}
	return lines[0].Seq, lines[i], nil
}
