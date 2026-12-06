package filecopyjson_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/filecopyjson"
	"github.com/daniil/kb-engine/internal/domain"
	"github.com/daniil/kb-engine/internal/usecase/filecopy"
)

func TestHistoryPagesDoNotRepeatIDs(t *testing.T) {
	store := filecopyjson.Store{Directory: t.TempDir()}
	now := time.Now().Add(-time.Hour)
	svc := filecopy.New(store, func() time.Time { return now })
	var firstID string
	for i := range 32 {
		op, err := svc.Plan(domain.FileRef{Path: "/root/name.md", Revision: "something"}, "folder", "/other/name.md", "human")
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			firstID = op.ID
		}
		stamp := now.Add(time.Duration(i) * time.Second)
		if err := os.Chtimes(filepath.Join(store.Directory, op.ID+".plan"), stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	first, next, err := store.RecentIDs("")
	if err != nil || len(first) != 30 || next != first[29] {
		t.Fatalf("first page: %d, next %q, %v", len(first), next, err)
	}
	second, next, err := store.RecentIDs(next)
	if err != nil || len(second) != 2 || next != "" || second[1] != firstID {
		t.Fatalf("second page: %v, next %q, %v", second, next, err)
	}
}

func TestHistoryPagesKeepOrderAcrossBatches(t *testing.T) {
	store := filecopyjson.Store{Directory: t.TempDir()}
	const total, groups, pageSize = 140, 5, 30
	at := time.Unix(1_700_000_000, 0)
	plans := make([]string, total)
	for i := total - 1; i >= 0; i-- {
		id := strings.Repeat("A", 24) + string([]byte{'A' + byte(i/26), 'A' + byte(i%26)})
		plans[i] = id
		path := filepath.Join(store.Directory, id+".plan")
		if err := os.WriteFile(path, []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
		stamp := at.Add(time.Duration(i%groups) * time.Second)
		if err := os.Chtimes(path, stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	// Only regular files named by a valid plan ID are history records.
	if err := os.WriteFile(filepath.Join(store.Directory, "stray.plan"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(store.Directory, strings.Repeat("Z", 26)+".plan"), 0o700); err != nil {
		t.Fatal(err)
	}
	want := make([]string, 0, total)
	for group := groups - 1; group >= 0; group-- {
		for i := group; i < total; i += groups {
			want = append(want, plans[i])
		}
	}

	var cursor string
	for start := 0; start < len(want); start += pageSize {
		page, next, err := store.RecentIDs(cursor)
		end := min(start+pageSize, len(want))
		if err != nil || !slices.Equal(page, want[start:end]) {
			t.Fatalf("offset %d: got %v, err %v; want %v", start, page, err, want[start:end])
		}
		wantNext := ""
		if end < len(want) {
			wantNext = want[end-1]
		}
		if next != wantNext {
			t.Fatalf("offset %d: next = %q, want %q", start, next, wantNext)
		}
		cursor = next
	}
	if err := os.Remove(filepath.Join(store.Directory, want[pageSize-1]+".plan")); err != nil {
		t.Fatal(err)
	}
	for _, cursor := range []string{want[pageSize-1], "stray", "../bad", strings.Repeat("Z", 26)} {
		if ids, next, err := store.RecentIDs(cursor); !errors.Is(err, fs.ErrNotExist) || len(ids) != 0 || next != "" {
			t.Errorf("cursor %q: got %v, %q, %v; want missing cursor", cursor, ids, next, err)
		}
	}
}

func TestHistoryWithNoDirectory(t *testing.T) {
	store := filecopyjson.Store{Directory: filepath.Join(t.TempDir(), "history")}
	ids, next, err := store.RecentIDs("")
	if ids == nil || len(ids) != 0 || next != "" || err != nil {
		t.Fatalf("empty history: got %v, %q, %v; want empty page", ids, next, err)
	}
	if _, _, err := store.RecentIDs(strings.Repeat("A", 26)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing history with cursor: got %v, want missing cursor", err)
	}
}

func TestConcurrentConfirmationHasOneWriter(t *testing.T) {
	store := filecopyjson.Store{Directory: t.TempDir()}
	first := filecopy.New(store, time.Now)
	second := filecopy.New(store, time.Now)
	plan, err := first.Plan(domain.FileRef{Path: "/source/report.md", Revision: "checked"}, "folder", "/target/report.md", "human")
	if err != nil {
		t.Fatal(err)
	}

	type outcome struct {
		op  filecopy.Operation
		err error
	}
	started, release := make(chan struct{}), make(chan struct{})
	finished := make(chan outcome, 1)
	go func() {
		op, err := first.Resolve(plan.ID, "confirm", func(filecopy.Operation) string {
			close(started)
			select {
			case <-release:
				return ""
			case <-t.Context().Done():
				return "test cancelled"
			}
		})
		finished <- outcome{op, err}
	}()

	select {
	case <-started:
	case got := <-finished:
		t.Fatalf("first request finished without starting the copy: %+v", got)
	}
	retry, err := second.Resolve(plan.ID, "confirm", func(filecopy.Operation) string {
		t.Error("second request repeated a write")
		return "unexpected repeat"
	})
	if err != nil || retry.ID != plan.ID || retry.State != "unknown" || !retry.Confirmed {
		t.Errorf("concurrent retry = %+v, %v", retry, err)
	}
	close(release)
	if got := <-finished; got.err != nil || got.op.ID != plan.ID || got.op.State != "completed" {
		t.Fatalf("first request = %+v, %v", got.op, got.err)
	}
	reopened, err := filecopy.New(store, time.Now).Get(plan.ID)
	if err != nil || reopened.ID != plan.ID || reopened.State != "completed" {
		t.Fatalf("reopened history = %+v, %v", reopened, err)
	}
}
