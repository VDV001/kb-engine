package marketledger

import (
	"bytes"
	"encoding/json/v2"
	"errors"
	"os"
	"path/filepath"

	"github.com/daniil/kb-engine/internal/adapter/filelock"
	usecase "github.com/daniil/kb-engine/internal/usecase/marketledger"
)

type fileRepository string

func (f fileRepository) Read() (usecase.State, error) {
	b, err := os.ReadFile(string(f))
	if errors.Is(err, os.ErrNotExist) {
		return usecase.State{}, nil
	}
	if err != nil {
		return usecase.State{}, err
	}
	var state usecase.State
	if bytes.HasPrefix(bytes.TrimSpace(b), []byte("[")) {
		if err := json.Unmarshal(b, &state.Records); err != nil {
			return usecase.State{}, err
		}
		// Earlier preview journals stored synthetic rows without external SKU metadata.
		known := map[string]*usecase.ExternalSKU{}
		for _, sample := range fakeRecords() {
			known[sample.ExternalKey] = sample.Source
		}
		migrated := false
		for i, row := range state.Records {
			if source := known[row.ExternalKey]; source != nil {
				state.Records[i].Source = source
				migrated = true
			}
		}
		if migrated {
			state.Catalog.Bindings = fakeBindings()
		}
		return state, nil
	}
	if err := json.Unmarshal(b, &state); err != nil {
		return usecase.State{}, err
	}
	return state, nil
}

func (f fileRepository) Update(change func(*usecase.State) (bool, error)) error {
	if err := os.MkdirAll(filepath.Dir(string(f)), 0700); err != nil {
		return err
	}
	return filelock.With(string(f), func() error {
		state, err := f.Read()
		if err != nil {
			return err
		}
		changed, err := change(&state)
		if err != nil || !changed {
			return err
		}
		return f.write(state)
	})
}

func (f fileRepository) write(rows usecase.State) error {
	data, err := json.Marshal(rows)
	if err != nil {
		return err
	}
	dir := filepath.Dir(string(f))
	tmp, err := os.CreateTemp(dir, ".market-ledger-*")
	if err != nil {
		return err
	}
	defer func() {
		_ = os.Remove(tmp.Name()) // The temporary path is gone after a successful rename.
	}()
	_, writeErr := tmp.Write(data)
	if err := errors.Join(writeErr, tmp.Sync(), tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), string(f))
}
