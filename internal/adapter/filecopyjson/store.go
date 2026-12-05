// Package filecopyjson stores immutable plans, decisions and outcomes locally.
package filecopyjson

import (
	"cmp"
	"encoding/json/v2"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/daniil/kb-engine/internal/adapter/localfiles"
	"github.com/daniil/kb-engine/internal/usecase/filecopy"
)

// Store persists plans, decisions and outcomes in one local directory.
type Store struct {
	Directory string
}

func storeName(id, suffix string) (string, error) {
	if len(id) != 26 || strings.ContainsFunc(id, func(r rune) bool {
		return (r < 'A' || r > 'Z') && (r < '2' || r > '7')
	}) {
		return "", fs.ErrInvalid
	}
	return id + suffix, nil
}

func (s Store) publish(id, suffix string, data []byte) error {
	name, err := storeName(id, suffix)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.Directory, 0o700); err != nil {
		return err
	}
	root, err := os.OpenRoot(s.Directory)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	return localfiles.PublishNew(root, name, 0o600, func(w io.Writer) error {
		_, err := w.Write(data)
		return err
	})
}

func (s Store) save(op filecopy.Operation, suffix string) error {
	data, err := json.Marshal(op)
	if err != nil {
		return err
	}
	return s.publish(op.ID, suffix, data)
}

// Create writes an immutable plan.
func (s Store) Create(op filecopy.Operation) error { return s.save(op, ".plan") }

// Finish records the final outcome of a claimed plan.
func (s Store) Finish(op filecopy.Operation) error { return s.save(op, ".result") }

// Get returns the stored plan or result and any recorded decision.
func (s Store) Get(id string) (filecopy.Operation, string, error) {
	var op filecopy.Operation
	name, err := storeName(id, "")
	if err != nil {
		return op, "", err
	}
	root, err := os.OpenRoot(s.Directory)
	if err != nil {
		return op, "", err
	}
	defer func() { _ = root.Close() }()
	return readRecords(root.ReadFile, name)
}

func readRecords(read func(string) ([]byte, error), name string) (filecopy.Operation, string, error) {
	result := name + ".result"
	if data, err := read(result); !errors.Is(err, fs.ErrNotExist) {
		return readOperation(data, err)
	}
	op, _, err := readOperation(read(name + ".plan"))
	if err != nil {
		return op, "", err
	}
	claim, err := read(name + ".claim")
	if errors.Is(err, fs.ErrNotExist) {
		return op, "", nil
	}
	if err != nil {
		return op, "", err
	}
	// The result may have appeared between the first lookup and reading the
	// decision. Take one fresh observation before reporting an unknown outcome.
	if data, err := read(result); !errors.Is(err, fs.ErrNotExist) {
		return readOperation(data, err)
	}
	return op, string(claim), nil
}

func readOperation(data []byte, err error) (filecopy.Operation, string, error) {
	var op filecopy.Operation
	if err == nil {
		err = json.Unmarshal(data, &op)
	}
	return op, "", err
}

// Claim records a decision exactly once across processes.
func (s Store) Claim(id, action string) (bool, error) {
	err := s.publish(id, ".claim", []byte(action))
	if errors.Is(err, fs.ErrExist) {
		return false, nil
	}
	return err == nil, err
}

const historyPageSize = 30

type planEntry struct {
	name string
	at   int64
}

func comparePlans(a, b planEntry) int {
	if a.at != b.at {
		return cmp.Compare(b.at, a.at)
	}
	return cmp.Compare(a.name, b.name)
}

func lookupCursor(root *os.Root, after string) (planEntry, error) {
	if after == "" {
		return planEntry{}, nil
	}
	name, err := storeName(after, ".plan")
	if err != nil {
		return planEntry{}, fs.ErrNotExist
	}
	info, err := root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return planEntry{}, fs.ErrNotExist
	}
	if err != nil {
		return planEntry{}, err
	}
	if !info.Mode().IsRegular() {
		return planEntry{}, fs.ErrNotExist
	}
	return planEntry{after, info.ModTime().UnixNano()}, nil
}

// RecentIDs returns at most 30 plans after an optional cursor.
func (s Store) RecentIDs(after string) ([]string, string, error) {
	root, err := os.OpenRoot(filepath.Clean(s.Directory))
	if errors.Is(err, fs.ErrNotExist) {
		if after != "" {
			return nil, "", fs.ErrNotExist
		}
		return []string{}, "", nil
	}
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = root.Close() }()
	cursor, err := lookupCursor(root, after)
	if err != nil {
		return nil, "", err
	}
	plans, err := readPlanPage(root, cursor)
	if err != nil {
		return nil, "", err
	}
	ids := make([]string, 0, min(historyPageSize, len(plans)))
	for _, plan := range plans[:cap(ids)] {
		ids = append(ids, plan.name)
	}
	next := ""
	if len(plans) > historyPageSize {
		next = ids[len(ids)-1]
	}
	return ids, next, nil
}

// readPlanPage keeps one directory batch and a page plus one lookahead entry.
// ponytail: each page still scans the directory to sort by file modification
// time. Latency grows linearly with history size. If that becomes noticeable,
// index the immutable plan IDs and their order while retaining old cursors.
func readPlanPage(root *os.Root, cursor planEntry) ([]planEntry, error) {
	dir, err := root.Open(".")
	if err != nil {
		return nil, err
	}
	defer func() { _ = dir.Close() }()
	const batchSize = 64
	plans := make([]planEntry, 0, historyPageSize+1)
	for {
		files, err := dir.ReadDir(batchSize)
		if errors.Is(err, io.EOF) {
			return plans, nil
		}
		if err != nil {
			return nil, err
		}
		for _, file := range files {
			plans = keepRecentPlan(plans, root, file, cursor)
		}
	}
}

func keepRecentPlan(plans []planEntry, root *os.Root, file fs.DirEntry, cursor planEntry) []planEntry {
	name := file.Name()
	id, found := strings.CutSuffix(name, ".plan")
	if !found || !file.Type().IsRegular() {
		return plans
	}
	if _, err := storeName(id, ""); err != nil {
		return plans
	}
	info, err := root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() {
		return plans
	}
	plan := planEntry{id, info.ModTime().UnixNano()}
	if cursor.name != "" && comparePlans(plan, cursor) <= 0 {
		return plans
	}
	at, _ := slices.BinarySearchFunc(plans, plan, comparePlans)
	if at == cap(plans) {
		return plans
	}
	if len(plans) == cap(plans) {
		plans = plans[:len(plans)-1]
	}
	return slices.Insert(plans, at, plan)
}
