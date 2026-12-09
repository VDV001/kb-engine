package mailbox

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/blob"
	"github.com/daniil/kb-engine/internal/domain"
)

// Retention is the age limit for rows in the current mailbox object.
const Retention = 30 * 24 * time.Hour

var errRetentionUnchanged = errors.New("mailbox: retention already applied")

func (s Store) retentionCutoff() time.Time {
	now := s.Now
	if now == nil {
		now = time.Now
	}
	return now().Add(-Retention)
}

// ponytail: expiry is enforced on access to a mailbox. An idle current object
// is compacted at its next access. A scheduled tenant sweep is needed for an
// at-rest deadline on inactive mailboxes. Previous object versions follow the
// bucket lifecycle, and claim receipts intentionally outlive message rows.
func (s Store) compactExpired(ctx context.Context, id domain.UserID, etag string, lines []lineDTO, cutoff time.Time) []lineDTO {
	doc, err := encode(lines)
	if err != nil {
		return lines
	}
	_, err = s.Blob.Put(ctx, key(id), doc, etag)
	if !errors.Is(err, blob.ErrConflict) {
		// Serve the filtered snapshot even when persistence is temporarily unavailable.
		return lines
	}
	err = blob.Update(ctx, s.Blob, key(id), func(raw []byte) ([]byte, error) {
		current, err := decode(raw)
		if err != nil {
			return nil, err
		}
		var pruned bool
		lines, pruned = retainedLines(current, cutoff)
		if !pruned {
			return nil, errRetentionUnchanged
		}
		return encode(lines)
	})
	if errors.Is(err, blob.ErrNotFound) {
		return nil
	}
	return lines
}

// A watermark has the usual sequence field and carries no message data.
// Older servers ignore it as an invalid message and still allocate higher IDs.
func isWatermark(line lineDTO) bool {
	return line.Chat == "" && line.From == "" && line.At.IsZero() && len(line.Sealed) == 0
}

func retainedLines(lines []lineDTO, cutoff time.Time) ([]lineDTO, bool) {
	if len(lines) == 0 {
		return lines, false
	}
	last := lines[len(lines)-1].Seq
	kept := slices.DeleteFunc(lines, func(line lineDTO) bool {
		return !isWatermark(line) && !line.At.After(cutoff)
	})
	if len(kept) == len(lines) {
		return kept, false
	}
	if len(kept) == 0 || kept[len(kept)-1].Seq < last {
		kept = append(kept, lineDTO{Seq: last})
	}
	return kept, true
}

func visibleLines(lines []lineDTO) ([]lineDTO, seenLog) {
	if len(lines) == 0 {
		return lines, seenLog{}
	}
	first := lines[len(lines)-1].Seq + 1
	lines = slices.DeleteFunc(lines, isWatermark)
	seen := seenLog{first: first}
	if len(lines) == 0 {
		return lines, seen
	}
	seen.first, seen.last = lines[0].Seq, lines[len(lines)-1].Seq
	seen.oldest = lines[0].At
	for _, line := range lines[1:] {
		if line.At.Before(seen.oldest) {
			seen.oldest = line.At
		}
	}
	return lines, seen
}
