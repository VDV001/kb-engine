package catalogjson

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/daniil/kb-engine/internal/domain"
)

// URLChange is one address the migration would rewrite.
type URLChange struct {
	EntryID int
	Title   string
	From    string
	To      string
}

// MigrateURLs strips campaign tracking from every address in the catalog.
//
// With apply=false nothing is written and the returned list is the plan. The
// address is what an entry is, so the caller shows the result before it runs.
// If stripping tracking would create duplicate addresses, either mode reports
// every collision and leaves the catalog unchanged.
func MigrateURLs(path string, apply bool) ([]URLChange, error) {
	result, err := planLocal(path, apply, func(raw []byte) ([]URLChange, []byte, error) {
		members, entries, err := parseEntries(raw)
		if err != nil {
			return nil, nil, err
		}

		changes, idsByTarget, err := normalizeURLRows(entries)
		if err != nil {
			return nil, nil, err
		}
		if err := checkURLNormalizationConflicts(changes, idsByTarget); err != nil {
			return nil, nil, err
		}
		if !apply || len(changes) == 0 {
			return changes, nil, nil
		}
		doc, err := assemble(members, entries)
		return changes, doc, err
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// normalizeURLRows prepares rewritten rows in memory and records every target
// address, including addresses that would stay unchanged.
func normalizeURLRows(entries []json.RawMessage) ([]URLChange, map[string][]int, error) {
	var changes []URLChange
	idsByTarget := make(map[string][]int)
	for i, raw := range entries {
		var head struct {
			ID    int    `json:"id"`
			Title string `json:"title"`
			URL   string `json:"url"`
		}
		if err := json.Unmarshal(raw, &head); err != nil {
			return nil, nil, fmt.Errorf("parse entry: %w", err)
		}
		cleaned := domain.StripTrackingParams(head.URL)
		// Match the same address identity as ordinary catalog ingestion.
		if target := strings.TrimSpace(cleaned); target != "" {
			idsByTarget[target] = append(idsByTarget[target], head.ID)
		}
		if cleaned == head.URL {
			continue
		}
		changes = append(changes, URLChange{EntryID: head.ID, Title: head.Title, From: head.URL, To: cleaned})

		encoded, err := marshalNoEscape(cleaned)
		if err != nil {
			return nil, nil, err
		}
		edited, err := readTopLevel(raw)
		if err != nil {
			return nil, nil, err
		}
		obj, err := assembleObject(setMember(edited, "url", encoded))
		if err != nil {
			return nil, nil, err
		}
		entries[i] = obj
	}
	return changes, idsByTarget, nil
}

func checkURLNormalizationConflicts(changes []URLChange, idsByTarget map[string][]int) error {
	var conflicts []error
	for _, change := range changes {
		target := strings.TrimSpace(change.To)
		if target == strings.TrimSpace(change.From) {
			continue
		}
		if ids := idsByTarget[target]; len(ids) > 1 {
			conflicts = append(conflicts, fmt.Errorf("%q: ID %v", target, ids))
			delete(idsByTarget, target)
		}
	}
	if len(conflicts) > 0 {
		return fmt.Errorf("коллизии после нормализации (каталог не изменён):\n%w", errors.Join(conflicts...))
	}
	return nil
}
