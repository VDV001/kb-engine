package extractcache

import (
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"strconv"
)

// ErrPDFPageRange is returned for pages outside the original document.
var ErrPDFPageRange = errors.New("PDF page outside document")

// ErrPDFPageProtocol is returned for a helper lacking the page protocol.
var ErrPDFPageProtocol = errors.New("invalid PDF page response")

// PDFPage carries the original page numbering, including pages without text.
type PDFPage struct {
	Number int    `json:"page"`
	Total  int    `json:"pages"`
	Status string `json:"status"`
	Text   string `json:"text"`
}

// PDFPage extracts one original page through the same bounded process as Extract.
func (h Helper) PDFPage(ctx context.Context, r io.Reader, page int) (PDFPage, error) {
	if page < 1 {
		return PDFPage{}, ErrPDFPageRange
	}
	raw, err := h.extract(ctx, r, "pdf-page", strconv.Itoa(page))
	if err != nil {
		return PDFPage{}, err
	}
	var out PDFPage
	if err := json.Unmarshal([]byte(raw), &out); err != nil || out.Number != page || out.Total < page {
		return PDFPage{}, ErrPDFPageProtocol
	}
	switch out.Status {
	case "text", "ocr", "empty", "partial":
		return out, nil
	default:
		return PDFPage{}, ErrPDFPageProtocol
	}
}
