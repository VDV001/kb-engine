//go:build unix || windows

package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	stdsync "sync"
	"testing"
)

func TestAdd_concurrentCommandsPreserveCatalog(t *testing.T) {
	const writers = 24
	for _, tc := range []struct {
		name    string
		sameURL bool
		alias   bool
		want    int
	}{
		{name: "distinct URLs", want: writers},
		{name: "distinct URLs through a symbolic link", alias: true, want: writers},
		{name: "duplicate URL", sameURL: true, want: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := catalogWithCategories(t)
			var alias string
			if tc.alias {
				alias = filepath.Join(filepath.Dir(path), "alias.json")
				if err := os.Symlink(path, alias); err != nil {
					if runtime.GOOS == "windows" {
						t.Skipf("creating a symbolic link is unavailable: %v", err)
					}
					t.Fatal(err)
				}
			}
			start := make(chan struct{})
			type result struct {
				code   int
				stdout string
				stderr string
			}
			var results [writers]result
			var wg stdsync.WaitGroup
			for i := range writers {
				wg.Go(func() {
					<-start
					url := "https://example.org/shared"
					if !tc.sameURL {
						url = fmt.Sprintf("https://example.org/source/%d", i)
					}
					catalog := path
					if tc.alias && i%2 != 0 {
						catalog = alias
					}
					var stdout, stderr bytes.Buffer
					code := run([]string{"add", "--catalog", catalog, "--title", "Source",
						"--category", "golang", "--url", url}, &stdout, &stderr)
					results[i] = result{code, stdout.String(), stderr.String()}
				})
			}
			close(start)
			wg.Wait()

			var added, skipped int
			for _, r := range results {
				if r.code != 0 {
					t.Errorf("exit = %d, stderr = %s", r.code, r.stderr)
				}
				switch {
				case strings.HasPrefix(r.stdout, "added id="):
					added++
				case strings.Contains(r.stdout, "already in the catalog"):
					skipped++
				default:
					t.Errorf("unknown result: %q", r.stdout)
				}
			}
			if tc.alias {
				target, err := os.Readlink(alias)
				if err != nil || target != path {
					t.Errorf("link = %q, error %v, want preserved link to %q", target, err, path)
				}
			}
			ids := make(map[any]struct{}, tc.want)
			for _, e := range entriesOf(t, path) {
				id := e["id"]
				if _, exists := ids[id]; exists {
					t.Errorf("duplicate id %v", id)
				}
				ids[id] = struct{}{}
			}
			if added != tc.want || skipped != writers-tc.want || len(ids) != tc.want {
				t.Errorf("reported added = %d, skipped = %d, saved distinct IDs = %d; want %d, %d, %d",
					added, skipped, len(ids), tc.want, writers-tc.want, tc.want)
			}
		})
	}
}
