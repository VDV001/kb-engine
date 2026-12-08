// Package tablefile reads a spreadsheet a person brings to the window — xlsx
// или csv — into rows of text (#580).
package tablefile

import (
	"bufio"
	"bytes"
	"cmp"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"iter"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/xuri/excelize/v2"
	"golang.org/x/text/encoding/charmap"
)

// MaxBytes — предел файла: выгрузка ниш весит единицы мегабайт.
const MaxBytes = 50 << 20

// Ошибки чтения.
var (
	ErrUnsupported = errors.New("читаю только .xlsx и .csv")
	ErrTooBig      = errors.New("файл больше 50 МБ")
)

// Read returns the rows of the first sheet (xlsx) or of the file (csv).
func Read(path string) ([][]string, error) {
	rows, _, err := read(path, false)
	return rows, err
}

// ReadWithLines supplies physical starting lines for CSV records. For xlsx,
// lines is nil: its rows already track the original worksheet positions.
func ReadWithLines(path string) (rows [][]string, lines []int, err error) {
	return read(path, true)
}

func read(path string, withLines bool) ([][]string, []int, error) {
	ext := strings.ToLower(filepath.Ext(path))
	if ext != ".xlsx" && ext != ".csv" {
		return nil, nil, fmt.Errorf("%w: %s", ErrUnsupported, filepath.Base(path))
	}
	st, err := os.Stat(path)
	if err != nil {
		return nil, nil, err
	}
	if st.Size() > MaxBytes {
		return nil, nil, ErrTooBig
	}
	if ext == ".csv" {
		return readCSV(path, withLines)
	}
	rows, err := readXLSX(path)
	return rows, nil, err
}

// readXLSX reads the first sheet; числа — как записаны в ячейке, без формата
// отображения: «0.12», а не «12%».
func readXLSX(path string) ([][]string, error) {
	f, err := excelize.OpenFile(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	sheets := f.GetSheetList()
	if len(sheets) == 0 {
		return nil, nil
	}
	return f.GetRows(sheets[0], excelize.Options{RawCellValue: true})
}

// readCSV reads a csv in UTF-8 (BOM is dropped) or Windows-1251, as Russian
// services and Excel save it.
func readCSV(path string, withLines bool) ([][]string, []int, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	sep := delimiter(b)
	b = bytes.TrimPrefix(b, []byte("\xef\xbb\xbf"))
	if !utf8.Valid(b) {
		if b, err = charmap.Windows1251.NewDecoder().Bytes(b); err != nil {
			return nil, nil, err
		}
	}
	r := csvReader(bytes.NewReader(b), sep)
	if !withLines {
		rows, err := r.ReadAll()
		return rows, nil, err
	}
	var rows [][]string
	var lines []int
	for {
		row, err := r.Read()
		if errors.Is(err, io.EOF) {
			return rows, lines, nil
		}
		if err != nil {
			return nil, nil, err
		}
		line, _ := r.FieldPos(0)
		rows = append(rows, row)
		lines = append(lines, line)
	}
}

const (
	sniffRecords = 10
	sniffBytes   = 64 << 10
)

// delimiter compares multi-column records in a bounded sample.
// Строгий разбор пробного диалекта не считывает разделители внутри кавычек;
// пролог без колонок не учитывается, строки разной ширины разрешены.
// ponytail: одна таблица в первых 64 КиБ и 10 записях. Для неоднозначной
// выгрузки с несколькими таблицами понадобится явный выбор диалекта.
func delimiter(b []byte) rune {
	// Sample the original bytes in both readers, before Windows-1251 decoding.
	sample := bytes.TrimPrefix(b[:min(len(b), sniffBytes)], []byte("\xef\xbb\xbf"))
	strictSep, strictRows := detectDelimiter(sample, false)
	if strictRows > 1 {
		return strictSep
	}
	// Один многоколоночный пролог не перевешивает старую выгрузку
	// с кавычками в незаключенных полях.
	if lazySep, lazyRows := detectDelimiter(sample, true); lazyRows > strictRows {
		return lazySep
	}
	return strictSep
}

func detectDelimiter(sample []byte, lazyQuotes bool) (rune, int) {
	best, bestRows, bestRepeat, bestWidth := ',', 0, 0, 1
	for _, sep := range []rune{'\t', ';', ','} {
		r := csv.NewReader(bytes.NewReader(sample))
		r.Comma, r.FieldsPerRecord, r.LazyQuotes = sep, -1, lazyQuotes
		rows, repeat, width := 0, 0, 1
		widths := make(map[int]int, sniffRecords)
		for range sniffRecords {
			record, err := r.Read()
			// After a parse error the next physical line can still belong to
			// the broken record, and must not count as another record.
			if err != nil {
				break
			}
			columns := len(record)
			if columns < 2 {
				continue
			}
			rows++
			widths[columns]++
			if count := widths[columns]; count > repeat || count == repeat && columns > width {
				repeat, width = count, columns
			}
		}
		// At equal row counts, prefer the width backed by more records.
		if cmp.Or(cmp.Compare(rows, bestRows), cmp.Compare(repeat, bestRepeat), cmp.Compare(width, bestWidth)) > 0 {
			best, bestRows, bestRepeat, bestWidth = sep, rows, repeat, width
		}
	}
	return best, bestRows
}

func csvReader(source io.Reader, sep rune) *csv.Reader {
	r := csv.NewReader(source)
	r.Comma = sep
	r.FieldsPerRecord = -1 // у строк итога и заголовка отчета колонок меньше
	r.LazyQuotes = true
	return r
}

// Rows streams a csv row by row without the MaxBytes limit: выгрузка MPStats
// «Товары категории» весит 650-800 МБ (живая проверка #580). Кодировку и
// разделитель решает по началу файла, как Read; xlsx не потоковый — ошибка.
func Rows(path string) iter.Seq2[[]string, error] {
	return func(yield func([]string, error) bool) {
		if ext := strings.ToLower(filepath.Ext(path)); ext != ".csv" {
			yield(nil, fmt.Errorf("%w потоком: %s", ErrUnsupported, filepath.Base(path)))
			return
		}
		f, err := os.Open(path)
		if err != nil {
			yield(nil, err)
			return
		}
		defer func() { _ = f.Close() }()
		br := bufio.NewReaderSize(f, sniffBytes)
		head, err := br.Peek(sniffBytes)
		if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, bufio.ErrBufferFull) {
			yield(nil, err)
			return
		}
		sep := delimiter(head)
		if bom := []byte("\xef\xbb\xbf"); bytes.HasPrefix(head, bom) {
			_, _ = br.Discard(len(bom)) // в буфере: Discard не читает файл и не падает
			head = head[len(bom):]
		}
		var src io.Reader = br
		if !utf8Head(head) {
			src = charmap.Windows1251.NewDecoder().Reader(br)
		}
		r := csvReader(src, sep)
		for {
			row, err := r.Read()
			if errors.Is(err, io.EOF) {
				return
			}
			if !yield(row, err) || err != nil {
				return
			}
		}
	}
}

// utf8Head reports whether the start of a file is UTF-8: последняя буква
// пробы может быть разрезана границей, она не делает файл Windows-1251.
func utf8Head(b []byte) bool {
	for cut := 0; cut < utf8.UTFMax && len(b) > cut; cut++ {
		if utf8.Valid(b[:len(b)-cut]) {
			return true
		}
	}
	return utf8.Valid(b)
}
