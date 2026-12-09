// Package filebackup keeps a rotating copy of a file next to it, so a write
// that turns out to be wrong is recoverable.
//
// It exists because two adapters need the same guarantee and the guarantee is
// easy to get subtly wrong: the copy has to be taken before the first mutation,
// rotation has to keep the newest copies, and pruning one kind of file must not
// delete another kind sitting in the same directory.
//
// The mechanism is deliberately dumb — a copy, not a diff and not a history.
// The files it protects are hand-kept records whose only other version is
// whatever the owner remembers.
package filebackup

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/filelock"
)

// DirName lives next to the protected file, hidden, so backups travel with the
// file they protect.
const DirName = ".backup"

const stampLayout = "2006-01-02T15-04-05Z"

type snapshot struct {
	name  string
	stamp string
	seq   int
}

// Snapshot copies path into DirName next to it, then trims the directory to the
// newest keep backups of path.
//
// A missing source is not an error. Nothing has been written yet, so there is
// nothing to protect, and refusing the first write of a new file would be an
// odd way to keep it safe.
func Snapshot(path string, now func() time.Time, keep int) error {
	if _, err := os.Stat(path); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("stat %s: %w", filepath.Base(path), err)
	}

	dir := filepath.Join(filepath.Dir(path), DirName)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create backup directory: %w", err)
	}

	stamp := now().UTC().Format(stampLayout)
	// A separate per-source lock avoids taking a writer's existing lock again.
	lockPath := filepath.Join(dir, ".snapshot-"+filepath.Base(path))
	return filelock.With(lockPath, func() error {
		return snapshotAndPrune(path, dir, stamp, keep)
	})
}

func snapshotAndPrune(path, dir, stamp string, keep int) error {
	ext := filepath.Ext(path)
	base := strings.TrimSuffix(filepath.Base(path), ext)
	found, err := listSnapshots(dir, base, ext)
	if err != nil {
		return err
	}

	last := -1
	for _, existing := range found {
		if existing.stamp == stamp {
			last = max(last, existing.seq)
		}
	}
	tmp, err := stageCopy(path, dir)
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp) }()

	for last < math.MaxInt {
		last++
		name := base + "." + stamp
		if last != 0 {
			name += "~" + strconv.Itoa(last)
		}
		name += ext
		err := publishCopy(tmp, filepath.Join(dir, name))
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return fmt.Errorf("publish backup: %w", err)
		}
		return prune(dir, append(found, snapshot{name: name, stamp: stamp, seq: last}), keep)
	}
	return errors.New("backup sequence exhausted")
}

func listSnapshots(dir, base, ext string) ([]snapshot, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("list backups: %w", err)
	}
	var found []snapshot
	for _, entry := range entries {
		if entry.Type().IsRegular() {
			if s, ok := parseSnapshot(entry.Name(), base, ext); ok {
				found = append(found, s)
			}
		}
	}
	return found, nil
}

func parseSnapshot(name, base, ext string) (snapshot, bool) {
	body, matchesBase := strings.CutPrefix(name, base+".")
	body, matchesExt := strings.CutSuffix(body, ext)
	if !matchesBase || !matchesExt {
		return snapshot{}, false
	}
	stamp, suffix, hasSeq := strings.Cut(body, "~")
	if len(stamp) != len(stampLayout) {
		return snapshot{}, false
	}
	if _, err := time.Parse(stampLayout, stamp); err != nil {
		return snapshot{}, false
	}
	seq := 0
	if hasSeq {
		n, err := strconv.Atoi(suffix)
		if err != nil || n < 1 || strconv.Itoa(n) != suffix {
			return snapshot{}, false
		}
		seq = n
	}
	return snapshot{name: name, stamp: stamp, seq: seq}, true
}

func stageCopy(src, dir string) (string, error) {
	in, err := os.Open(src)
	if err != nil {
		return "", fmt.Errorf("open %s for backup: %w", filepath.Base(src), err)
	}
	defer func() { _ = in.Close() }()
	tmp, err := os.CreateTemp(dir, ".snapshot-*.tmp")
	if err != nil {
		return "", fmt.Errorf("stage backup: %w", err)
	}
	if err := copyAndClose(tmp, in); err != nil {
		_ = os.Remove(tmp.Name())
		return "", fmt.Errorf("stage backup: %w", err)
	}
	return tmp.Name(), nil
}

func publishCopy(src, dst string) error {
	err := os.Link(src, dst)
	if err == nil || errors.Is(err, fs.ErrExist) {
		return err
	}
	// ponytail: on filesystems without hard links, an exclusive copy keeps
	// compatibility and cleans up write errors. A process crash can still
	// leave that destination incomplete. Use no-replace rename on platforms
	// and filesystems that can guarantee it if crash safety is required there.
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if err := copyAndClose(out, in); err != nil {
		_ = os.Remove(dst)
		return err
	}
	return nil
}

func copyAndClose(out *os.File, in io.Reader) (err error) {
	defer func() {
		if closeErr := out.Close(); err == nil {
			err = closeErr
		}
	}()
	if _, err := io.Copy(out, in); err != nil {
		return err
	}
	return out.Sync()
}

// prune orders timestamps lexically and same-second sequences numerically.
func prune(dir string, found []snapshot, keep int) error {
	if len(found) <= keep {
		return nil
	}
	slices.SortFunc(found, func(a, b snapshot) int {
		if order := cmp.Compare(a.stamp, b.stamp); order != 0 {
			return order
		}
		return cmp.Compare(a.seq, b.seq)
	})
	for _, old := range found[:len(found)-keep] {
		if err := os.Remove(filepath.Join(dir, old.name)); err != nil {
			return fmt.Errorf("prune backup: %w", err)
		}
	}
	return nil
}
