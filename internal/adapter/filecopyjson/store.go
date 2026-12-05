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

type planEntry struct {
	name string
	at   int64
}

func (s Store) plans() ([]planEntry, error) {
	files, err := os.ReadDir(filepath.Clean(s.Directory))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var plans []planEntry
	for _, file := range files {
		id, found := strings.CutSuffix(file.Name(), ".plan")
		if !found || !file.Type().IsRegular() {
			continue
		}
		if info, err := file.Info(); err == nil {
			plans = append(plans, planEntry{id, info.ModTime().UnixNano()})
		}
	}
	slices.SortFunc(plans, func(a, b planEntry) int {
		if a.at == b.at {
			return cmp.Compare(a.name, b.name)
		}
		return cmp.Compare(b.at, a.at)
	})
	return plans, nil
}

// RecentIDs returns at most 30 plans after an optional cursor.
func (s Store) RecentIDs(after string) ([]string, string, error) {
	plans, err := s.plans()
	if err != nil {
		return nil, "", err
	}
	if after != "" {
		i := slices.IndexFunc(plans, func(p planEntry) bool { return p.name == after })
		if i == -1 {
			return nil, "", fs.ErrNotExist
		}
		plans = plans[i+1:]
	}
	const pageSize = 30
	ids := make([]string, 0, min(pageSize, len(plans)))
	for _, plan := range plans[:cap(ids)] {
		ids = append(ids, plan.name)
	}
	next := ""
	if len(plans) > pageSize {
		next = ids[len(ids)-1]
	}
	return ids, next, nil
}
