package marketledger

import (
	"encoding/json/v2"
	"errors"
	"os"
	"path/filepath"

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

func (f fileRepository) Write(rows []usecase.Record) error {
	data, err := json.Marshal(rows)
	if err != nil {
		return err
	}
	dir := filepath.Dir(string(f))
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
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
