package marketledger

import (
	"encoding/json/v2"
	"errors"
	"os"
	"path/filepath"

	"github.com/daniil/kb-engine/internal/adapter/filelock"
	usecase "github.com/daniil/kb-engine/internal/usecase/marketledger"
)

type fileRepository string

func (f fileRepository) Read() ([]usecase.Record, error) {
	b, err := os.ReadFile(string(f))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var rows []usecase.Record
	if err := json.Unmarshal(b, &rows); err != nil {
		return nil, err
	}
	return rows, nil
}

func (f fileRepository) Update(change func([]usecase.Record) ([]usecase.Record, bool, error)) error {
	if err := os.MkdirAll(filepath.Dir(string(f)), 0700); err != nil {
		return err
	}
	return filelock.With(string(f), func() error {
		rows, err := f.Read()
		if err != nil {
			return err
		}
		updated, changed, err := change(rows)
		if err != nil || !changed {
			return err
		}
		return f.write(updated)
	})
}

func (f fileRepository) write(rows []usecase.Record) error {
	data, err := json.Marshal(rows)
	if err != nil {
		return err
	}
	dir := filepath.Dir(string(f))
	tmp, err := os.CreateTemp(dir, ".market-ledger-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, writeErr := tmp.Write(data)
	if err := errors.Join(writeErr, tmp.Sync(), tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), string(f))
}
