package filecopyjson_test

import (
	"os"
	"path/filepath"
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
