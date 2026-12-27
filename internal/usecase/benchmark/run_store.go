package benchmark

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"
	"uuid"

	"github.com/daniil/kb-engine/internal/adapter/filelock"
)

// Store persists comparison runs in Dir. Only Drive invokes the transport.
type Store struct{ Dir string }

const maxRunBytes = 128 << 20

var runIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,79}$`)

func runPath(id string) (string, error) {
	if !runIDPattern.MatchString(id) {
		return "", errors.New("недопустимый идентификатор прогона")
	}
	return id + ".json", nil
}

// Create persists a ready run without starting requests.
func (s Store) Create(cfg Config) (Run, error) {
	dataset, err := ValidateDataset(cfg.Dataset)
	if err != nil {
		return Run{}, err
	}
	cfg.Dataset = dataset
	if err := validateRunConfig(cfg); err != nil {
		return Run{}, err
	}

	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return Run{}, err
	}
	root, err := os.OpenRoot(s.Dir)
	if err != nil {
		return Run{}, err
	}
	defer func() { _ = root.Close() }()

	now := time.Now().UTC()
	run := Run{
		ID: uuid.New().String(), State: Pending, Config: cfg,
		Created: now, Updated: now,
		Results: make([]Result, 0, len(cfg.Dataset.Tasks)*len(cfg.Models)),
	}
	for _, task := range cfg.Dataset.Tasks {
		for _, model := range cfg.Models {
			run.Results = append(run.Results, Result{TaskID: task.ID, ModelID: model.ID, State: Pending})
		}
	}
	path := run.ID + ".json"
	err = withRunLock(context.Background(), root, path, func() error {
		if _, err := root.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
			return cmp.Or(err, fs.ErrExist)
		}
		return writeRun(root, path, run)
	})
	if err != nil {
		return Run{}, err
	}
	return run, nil
}

// Load reads the latest complete local snapshot.
func (s Store) Load(id string) (Run, error) {
	path, err := runPath(id)
	if err != nil {
		return Run{}, err
	}
	root, err := os.OpenRoot(s.Dir)
	if err != nil {
		return Run{}, err
	}
	defer func() { _ = root.Close() }()

	return readRun(root, path, id)
}

// List returns locally stored runs in newest-first order.
func (s Store) List() ([]Run, error) {
	runs := []Run{}
	root, err := os.OpenRoot(s.Dir)
	if errors.Is(err, fs.ErrNotExist) {
		return runs, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()

	dir, err := root.Open(".")
	if err != nil {
		return nil, err
	}
	defer func() { _ = dir.Close() }()

	entries, err := dir.ReadDir(-1)
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		id, ok := strings.CutSuffix(entry.Name(), ".json")
		if !ok || !runIDPattern.MatchString(id) || !entry.Type().IsRegular() {
			continue
		}
		run, err := readRun(root, entry.Name(), id)
		if err != nil {
			return nil, err
		}
		runs = append(runs, run)
	}
	slices.SortFunc(runs, func(a, b Run) int {
		return cmp.Or(b.Created.Compare(a.Created), strings.Compare(a.ID, b.ID))
	})
	return runs, nil
}

func readRun(root *os.Root, path, id string) (Run, error) {
	if err := requireRegularRunFile(root, path, false); err != nil {
		return Run{}, err
	}
	var run Run
	f, err := root.Open(path)
	if err != nil {
		return Run{}, err
	}
	defer func() { _ = f.Close() }()
	raw, err := io.ReadAll(io.LimitReader(f, maxRunBytes+1))
	if len(raw) > maxRunBytes {
		return Run{}, errors.New("файл прогона слишком большой")
	}
	if err != nil {
		return Run{}, err
	}
	if err := json.Unmarshal(raw, &run); err != nil {
		return Run{}, fmt.Errorf("чтение прогона %s: %w", id, err)
	}
	if run.ID != id {
		return Run{}, errors.New("идентификатор прогона не совпадает с именем файла")
	}
	return run, nil
}

func requireRegularRunFile(root *os.Root, path string, allowAbsent bool) error {
	info, err := root.Lstat(path)
	if allowAbsent && errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s: требуется обычный файл", path)
	}
	return nil
}

func withRunLock(ctx context.Context, root *os.Root, path string, fn func() error) error {
	if err := requireRegularRunFile(root, path+filelock.Suffix, true); err != nil {
		return err
	}
	return filelock.WithRootContext(ctx, root, path, fn)
}

func saveRun(root *os.Root, path string, run *Run) error {
	run.Updated = time.Now().UTC()
	// Writes of received replies must outlive cancellation of the transport.
	return withRunLock(context.Background(), root, path, func() error {
		return writeRun(root, path, *run)
	})
}

// ponytail: rewrite one synced snapshot per transition. This is quadratic in
// the number and size of replies. If larger runs need it, use a durable journal
// with compaction or a transactional store.
func writeRun(root *os.Root, path string, run Run) error {
	if err := requireRegularRunFile(root, path, true); err != nil {
		return err
	}
	tmp := ".run-" + uuid.New().String() + ".tmp"
	f, err := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = root.Remove(tmp) }()
	writeErr := json.MarshalWrite(f, run)
	if writeErr == nil {
		// Never replace a recoverable snapshot with one Load cannot read.
		info, err := f.Stat()
		switch {
		case err != nil:
			writeErr = err
		case info.Size() > maxRunBytes:
			writeErr = errors.New("файл прогона слишком большой")
		default:
			writeErr = f.Sync()
		}
	}
	if err := errors.Join(writeErr, f.Close()); err != nil {
		return err
	}
	if err := root.Rename(tmp, path); err != nil {
		return err
	}
	// ponytail: Windows supports syncing the file, but FlushFileBuffers on
	// this directory handle is unsupported. Power-loss durability of the
	// rename there needs a Windows-specific replacement with write-through.
	if runtime.GOOS == "windows" {
		return nil
	}
	dir, err := root.Open(".")
	if err != nil {
		return err
	}
	defer func() { _ = dir.Close() }()
	return dir.Sync()
}
