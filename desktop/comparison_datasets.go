package main

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"uuid"

	"github.com/daniil/kb-engine/internal/adapter/filelock"
	"github.com/daniil/kb-engine/internal/usecase/benchmark"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

var comparisonDatasetID = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,79}$`)

func comparisonPath(settings *folderSettings) string {
	return filepath.Join(filepath.Dir(settings.path), "comparison")
}

func comparisonDatasets(settings *folderSettings) ([]benchmark.Dataset, error) {
	builtin, err := benchmark.BuiltinDataset()
	if err != nil {
		return nil, err
	}
	datasets := []benchmark.Dataset{builtin}
	dir := filepath.Join(comparisonPath(settings), "datasets")
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return datasets, nil
	}
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if !e.Type().IsRegular() || filepath.Ext(e.Name()) != ".json" {
			continue
		}
		d, err := readComparisonDataset(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, fmt.Errorf("набор %s: %w", e.Name(), err)
		}
		datasets = append(datasets, d)
	}
	return datasets, nil
}

func readComparisonDataset(path string) (benchmark.Dataset, error) {
	f, err := os.Open(path)
	if err != nil {
		return benchmark.Dataset{}, err
	}
	defer func() { _ = f.Close() }()
	raw, err := io.ReadAll(io.LimitReader(f, benchmark.MaxDatasetBytes+1))
	if err != nil {
		return benchmark.Dataset{}, err
	}
	return benchmark.DecodeDataset(raw)
}

// BenchmarkOpenDataset opens an explicitly selected local JSON dataset.
func (a *App) BenchmarkOpenDataset() (string, error) {
	path, err := runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{
		Title: "Открыть набор заданий", Filters: []runtime.FileFilter{{DisplayName: "Набор JSON", Pattern: "*.json"}},
	})
	if err != nil || path == "" {
		return "", err
	}
	d, err := readComparisonDataset(path)
	if err != nil {
		return "", err
	}
	d.ID, d.Version, d.Hash = "", 0, ""
	return comparisonDatasetSource(d)
}

func comparisonDatasetSource(d benchmark.Dataset) (string, error) {
	d.Hash = ""
	raw, err := json.Marshal(d, jsontext.WithIndent("  "))
	return string(raw), err
}

// BenchmarkDatasetSource keeps the exact JSON numbers when opening the editor.
func (a *App) BenchmarkDatasetSource(id string, version int) (string, error) {
	d, err := comparisonDataset(a.settings, id, version)
	if err != nil {
		return "", err
	}
	return comparisonDatasetSource(d)
}

// BenchmarkCheckDataset validates raw editor input before JSON can lose details.
func (a *App) BenchmarkCheckDataset(source string) error {
	_, err := benchmark.DecodeDataset([]byte(source))
	return err
}

// BenchmarkSaveDataset writes a new version without replacing an existing one.
func (a *App) BenchmarkSaveDataset(source, id string) (benchmark.Dataset, error) {
	d, err := benchmark.DecodeDataset([]byte(source))
	if err != nil {
		return benchmark.Dataset{}, err
	}
	d.ID = id
	builtin, err := benchmark.BuiltinDataset()
	if err != nil {
		return benchmark.Dataset{}, err
	}
	if d.ID == "" || d.ID == builtin.ID {
		d.ID = uuid.NewV4().String()
	}
	if !comparisonDatasetID.MatchString(d.ID) {
		return benchmark.Dataset{}, errors.New("недопустимый идентификатор набора")
	}
	dir := filepath.Join(comparisonPath(a.settings), "datasets")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return benchmark.Dataset{}, err
	}
	var saved benchmark.Dataset
	err = filelock.With(filepath.Join(dir, "versions"), func() error {
		datasets, err := comparisonDatasets(a.settings)
		if err != nil {
			return err
		}
		d.Version, d.Hash = 1, ""
		for _, previous := range datasets {
			if previous.ID == d.ID {
				d.Version = max(d.Version, previous.Version+1)
			}
		}
		saved, err = benchmark.ValidateDataset(d)
		if err != nil {
			return err
		}
		raw, err := json.Marshal(saved)
		if err != nil {
			return err
		}
		return comparisonWrite(filepath.Join(dir, fmt.Sprintf("%s-%08d.json", saved.ID, saved.Version)), raw)
	})
	return saved, err
}

// comparisonWrite publishes only complete files, including exported reports.
func comparisonWrite(path string, raw []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".comparison-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	_, writeErr := f.Write(raw)
	syncErr := f.Sync()
	if err := errors.Join(writeErr, syncErr, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func comparisonDataset(settings *folderSettings, id string, version int) (benchmark.Dataset, error) {
	datasets, err := comparisonDatasets(settings)
	if err != nil {
		return benchmark.Dataset{}, err
	}
	i := slices.IndexFunc(datasets, func(d benchmark.Dataset) bool { return d.ID == id && d.Version == version })
	if i < 0 {
		return benchmark.Dataset{}, errors.New("версия набора не найдена")
	}
	return datasets[i], nil
}
