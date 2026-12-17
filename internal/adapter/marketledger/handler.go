package marketledger

import (
	"embed"
	"encoding/json/v2"
	"errors"
	"io/fs"
	"mime"
	"net/http"
	"slices"

	"github.com/daniil/kb-engine/internal/domain"
	usecase "github.com/daniil/kb-engine/internal/usecase/marketledger"
)

//go:embed web/*
var assets embed.FS

func NewHandler(path string) http.Handler {
	ledger := usecase.New(fileRepository(path))
	mux := http.NewServeMux()
	files, err := fs.Sub(assets, "web")
	if err != nil {
		panic(err)
	}
	mux.Handle("GET /", http.FileServerFS(files))
	mux.HandleFunc("GET /api/fake/{platform}", func(w http.ResponseWriter, r *http.Request) {
		p := r.PathValue("platform")
		if p != "ozon" && p != "wb" {
			http.NotFound(w, r)
			return
		}
		writeJSON(w, 200, map[string]any{"source": "fake", "sales": fakeSales(p)})
	})
	mux.HandleFunc("POST /api/import", func(w http.ResponseWriter, r *http.Request) {
		if !acceptJSON(w, r) {
			return
		}
		respond(w, ledger.Import(fakeRecords()))
	})
	mux.HandleFunc("POST /api/movements", func(w http.ResponseWriter, r *http.Request) {
		if !acceptJSON(w, r) {
			return
		}
		var in domain.MarketMovementInput
		if err := json.UnmarshalRead(http.MaxBytesReader(w, r.Body, 8192), &in, json.RejectUnknownMembers(true)); err != nil {
			writeJSON(w, 400, map[string]string{"error": "Не удалось прочитать операцию"})
			return
		}
		respond(w, ledger.Add(in))
	})
	mux.HandleFunc("GET /api/report", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		channel := q.Get("channel")
		if channel != "" && channel != "Ozon" && channel != "Wildberries" {
			writeJSON(w, 400, map[string]string{"error": "Неизвестная площадка"})
			return
		}
		view, demo, err := ledger.Report(q.Get("from"), q.Get("to"))
		if err != nil {
			respond(w, err)
			return
		}
		groups, err := sqlReport(r.Context(), view.Sales, channel)
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": "SQL-отчёт недоступен. Проверьте, что sqlite3 установлен и доступен в PATH."})
			return
		}
		if channel != "" {
			view.Sales = slices.DeleteFunc(view.Sales, func(s domain.MarketSale) bool { return s.Channel != channel })
		}
		writeJSON(w, 200, struct {
			domain.MarketLedger
			Groups []reportGroup `json:"groups"`
			Demo   bool          `json:"demo"`
		}{MarketLedger: view, Groups: groups, Demo: demo})
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self'; script-src 'self'; object-src 'none'; form-action 'self'; base-uri 'none'")
		mux.ServeHTTP(w, r)
	})
}

func acceptJSON(w http.ResponseWriter, r *http.Request) bool {
	m, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || m != "application/json" {
		writeJSON(w, 415, map[string]string{"error": "Ожидаются данные в формате JSON"})
		return false
	}
	return true
}

func respond(w http.ResponseWriter, err error) {
	if err == nil {
		writeJSON(w, 200, map[string]bool{"ok": true})
		return
	}
	if errors.Is(err, domain.ErrMarketMovement) || errors.Is(err, domain.ErrMarketStock) || errors.Is(err, domain.ErrMarketPeriod) || errors.Is(err, usecase.ErrLimit) || errors.Is(err, usecase.ErrDemoMix) {
		writeJSON(w, 422, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, 500, map[string]string{"error": "Не удалось прочитать или сохранить журнал"})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.MarshalWrite(w, value)
}
