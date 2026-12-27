package benchmark

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

const (
	// MaxDatasetBytes bounds a dataset read from disk.
	MaxDatasetBytes = 4 << 20
	maxDatasetTasks = 1000
	maxPromptBytes  = 32 << 10
	maxAnswerBytes  = 64 << 10
	maxAnswerDepth  = 64
	sourceSHA256    = "f304eeac9e3e38d64c9d9c91670be7df405153a11cf217e99a190ded9a6d3d91"
)

//go:embed tasks.json
var originalTasks []byte

var datasetIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,79}$`)

// BuiltinDataset checks the original bytes before adding grading metadata.
func BuiltinDataset() (Dataset, error) {
	if fmt.Sprintf("%x", sha256.Sum256(originalTasks)) != sourceSHA256 {
		return Dataset{}, errors.New("контрольная сумма исходных заданий не совпадает")
	}
	d := Dataset{ID: "bench25", Name: "100 синтетических заданий", Version: 1}
	if err := json.Unmarshal(originalTasks, &d.Tasks, json.RejectUnknownMembers(true)); err != nil {
		return Dataset{}, err
	}
	for i, task := range d.Tasks {
		switch task.ID {
		case 13:
			d.Tasks[i].Disputed = "Результат зависит от режима JavaScript: в строгом режиме присваивание необъявленной переменной вызовет ошибку."
		case 37:
			d.Tasks[i].Disputed = "Неясно, от какого момента отсчитывать Retry-After."
		case 47:
			d.Tasks[i].Disputed = "Не уточнено, означает ли «за 30 дней» ровно 30 дней или минимум 30."
		case 85:
			d.Tasks[i].Disputed = "Инструкция о слитном написании не охватывает изменение окончания."
		}
	}
	return ValidateDataset(d)
}

// JSON null is an explicit reference answer, but never a string or integer.
func rejectDatasetNull[T string | int](dec *jsontext.Decoder, _ *T) error {
	if dec.PeekKind() == 'n' {
		return errors.New("значение null допустимо только в эталоне")
	}
	return errors.ErrUnsupported
}

// Stop before allocating a large slice from a file full of tiny objects.
func decodeTasks(dec *jsontext.Decoder, tasks *[]Task) error {
	if dec.PeekKind() != '[' {
		return errors.New("tasks должен быть массивом")
	}
	if _, err := dec.ReadToken(); err != nil {
		return err
	}
	for dec.PeekKind() != ']' {
		row := len(*tasks) + 1
		if row > maxDatasetTasks {
			return fmt.Errorf("строка %d: максимум %d заданий", row, maxDatasetTasks)
		}
		var task Task
		if err := json.UnmarshalDecode(dec, &task); err != nil {
			return fmt.Errorf("строка %d: %w", row, err)
		}
		*tasks = append(*tasks, task)
	}
	_, err := dec.ReadToken()
	return err
}

// DecodeDataset accepts both editor drafts and complete versioned datasets.
func DecodeDataset(data []byte) (Dataset, error) {
	if len(data) > MaxDatasetBytes {
		return Dataset{}, fmt.Errorf("размер набора превышает %d байт", MaxDatasetBytes)
	}
	var d Dataset
	strict := json.JoinUnmarshalers(
		json.UnmarshalFromFunc(decodeTasks),
		json.UnmarshalFromFunc(rejectDatasetNull[string]),
		json.UnmarshalFromFunc(rejectDatasetNull[int]),
	)
	if err := json.Unmarshal(data, &d, json.RejectUnknownMembers(true), json.WithUnmarshalers(strict)); err != nil {
		return Dataset{}, fmt.Errorf("набор JSON: %w", err)
	}
	return ValidateDataset(d)
}

// ValidateDataset returns an independent snapshot. Local storage assigns
// the ID and version to new drafts before saving them.
func ValidateDataset(d Dataset) (Dataset, error) {
	if !validDatasetText(d.Name, 256) {
		return Dataset{}, errors.New("укажите название набора до 256 байт в UTF-8")
	}
	if d.ID != "" && !datasetIDPattern.MatchString(d.ID) || d.Version < 0 || d.Version > 99999999 {
		return Dataset{}, errors.New("недопустимый идентификатор или версия набора")
	}
	if len(d.Tasks) == 0 || len(d.Tasks) > maxDatasetTasks {
		return Dataset{}, fmt.Errorf("требуется от 1 до %d заданий", maxDatasetTasks)
	}
	d.Tasks = slices.Clone(d.Tasks)
	if err := validateTasks(d.Tasks); err != nil {
		return Dataset{}, err
	}

	// Hash the normalized snapshot without trusting the supplied digest.
	// Reorder object keys but keep exact number literals, including large integers.
	d.Hash = ""
	raw, err := json.Marshal(d, jsontext.ReorderRawObjects(true))
	if err != nil {
		return Dataset{}, err
	}
	d.Hash = fmt.Sprintf("%x", sha256.Sum256(raw))
	if len(raw)+len(`,"hash":""`)+len(d.Hash) > MaxDatasetBytes {
		return Dataset{}, fmt.Errorf("строка %d: размер набора превышает %d байт", len(d.Tasks), MaxDatasetBytes)
	}
	return d, nil
}

func validDatasetText(s string, limit int) bool {
	return len(s) <= limit && utf8.ValidString(s) && strings.TrimSpace(s) != ""
}

func validateTasks(tasks []Task) error {
	seen := make(map[int]int, len(tasks))
	size := 0
	for i := range tasks {
		task := &tasks[i]
		if previous, ok := seen[task.ID]; ok {
			return fmt.Errorf("строка %d: id %d повторяет строку %d", i+1, task.ID, previous)
		}
		seen[task.ID] = i + 1
		if err := validateTask(task); err != nil {
			return fmt.Errorf("строка %d: %w", i+1, err)
		}
		size += len(task.Group) + len(task.Prompt) + len(task.Answer) + len(task.Disputed)
		if size > MaxDatasetBytes {
			return fmt.Errorf("строка %d: размер набора превышает %d байт", i+1, MaxDatasetBytes)
		}
	}
	return nil
}

func validateTask(task *Task) error {
	switch {
	case task.ID <= 0 || task.ID > 1<<53-1:
		return errors.New("id должен быть положительным целым числом в безопасном диапазоне JavaScript")
	case !validDatasetText(task.Group, 256):
		return errors.New("укажите категорию group до 256 байт в UTF-8")
	case !validDatasetText(task.Prompt, maxPromptBytes):
		return fmt.Errorf("укажите задание prompt до %d байт в UTF-8", maxPromptBytes)
	case task.Disputed != "" && !validDatasetText(task.Disputed, 2048):
		return errors.New("недопустимое пояснение disputed, максимум 2048 байт")
	case task.Method != "" && task.Method != "json-answer":
		return errors.New("поддерживается только метод json-answer")
	case len(task.Answer) == 0 || len(task.Answer) > maxAnswerBytes:
		return fmt.Errorf("требуется эталон answer до %d байт", maxAnswerBytes)
	}
	if err := validateAnswer(task.Answer); err != nil {
		return err
	}
	task.Method = "json-answer"
	task.Answer = task.Answer.Clone()
	return nil
}

func validateAnswer(answer jsontext.Value) error {
	// Bound nesting before sorting keys for the digest. A directly edited
	// answer must contain exactly one value, just like an imported answer.
	dec := jsontext.NewDecoder(bytes.NewReader(answer))
	for {
		token, err := dec.ReadToken()
		if err != nil {
			return fmt.Errorf("эталон answer: %w", err)
		}
		if token.Kind() == '0' {
			if _, supported := comparisonNumber(token.String()); !supported {
				return errors.New("эталон answer: число выходит за поддерживаемый диапазон")
			}
		}
		if dec.StackDepth() > maxAnswerDepth {
			return fmt.Errorf("глубина answer превышает %d", maxAnswerDepth)
		}
		if dec.StackDepth() == 0 {
			break
		}
	}
	if _, err := dec.ReadToken(); !errors.Is(err, io.EOF) {
		return errors.New("эталон answer должен содержать одно значение JSON")
	}
	return nil
}
