// Package pdfread reads one page of the selected local PDF revision.
package pdfread

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/daniil/kb-engine/internal/adapter/extractcache"
	"github.com/daniil/kb-engine/internal/domain"
)

const chunkRunes = 12_000

// Reader opens only the revision named by ref in the current file scope.
type Reader interface {
	ReadFileRef(ref domain.FileRef) ([]byte, error)
}

// Extractor understands the installed helper's PDF page protocol.
type Extractor interface {
	PDFPage(context.Context, io.Reader, int) (extractcache.PDFPage, error)
}

// Reference identifies an original page in one revision.
type Reference struct {
	domain.FileRef
	Page int `json:"page"`
}

// Page is one chunk of one original page, linked to its source revision.
type Page struct {
	Reference  Reference `json:"reference"`
	Page       int       `json:"page"`
	Pages      int       `json:"pages"`
	Status     string    `json:"status"`
	Text       string    `json:"text"`
	NextOffset int       `json:"next_offset,omitzero"`
}

// IsPDF recognizes the user-visible file format.
func IsPDF(path string) bool { return strings.EqualFold(filepath.Ext(path), ".pdf") }

// Read verifies the source bytes and sends only those bytes to the OS helper.
func Read(ctx context.Context, src Reader, helper Extractor, ref domain.FileRef, page, offset int) (Page, error) {
	if !IsPDF(ref.Path) || page < 1 || offset < 0 {
		return Page{}, errors.New("Укажите выбранный PDF, номер страницы от 1 и смещение от 0.")
	}
	raw, err := src.ReadFileRef(ref)
	if err != nil {
		return Page{}, err
	}
	if helper == nil {
		return Page{}, errors.New("Постраничное чтение доступно с комплектным помощником DVK.")
	}
	extracted, err := helper.PDFPage(ctx, bytes.NewReader(raw), page)
	if err != nil {
		return Page{}, extractionError(err)
	}
	runes := []rune(extracted.Text)
	if offset > len(runes) {
		return Page{}, errors.New("Смещение выходит за страницу. Используйте next_offset предыдущего ответа.")
	}
	end := min(offset+chunkRunes, len(runes))
	result := Page{Reference: Reference{FileRef: ref, Page: page}, Page: page, Pages: extracted.Total, Status: extracted.Status, Text: string(runes[offset:end])}
	if end < len(runes) {
		result.NextOffset = end
	}
	return result, nil
}

func extractionError(err error) error {
	switch {
	case errors.Is(err, extractcache.ErrUnreadable):
		return fmt.Errorf("PDF поврежден, зашифрован или не открывается: %w", err)
	case errors.Is(err, extractcache.ErrPDFPageRange):
		return fmt.Errorf("В PDF нет этой страницы: %w", err)
	case errors.Is(err, extractcache.ErrTimeout):
		return fmt.Errorf("Чтение страницы заняло слишком много времени. Повторите попытку: %w", err)
	case errors.Is(err, extractcache.ErrPDFPageProtocol):
		return fmt.Errorf("Обновите DVK, чтобы открыть постраничный текст: %w", err)
	default:
		return errors.New("Не удалось извлечь текст страницы. Откройте PDF в системной программе.")
	}
}
