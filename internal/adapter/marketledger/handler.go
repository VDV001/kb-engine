package marketledger

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"io/fs"
	"maps"
	"mime"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/daniil/kb-engine/internal/domain"
	usecase "github.com/daniil/kb-engine/internal/usecase/marketledger"
)

//go:embed web/*
var assets embed.FS

// Desk serves the market ledger and its reports.
type Desk struct {
	ledger *usecase.Ledger
	demo   *usecase.Ledger
}

// NewDesk opens a desk backed by a single journal at path.
func NewDesk(path string) *Desk { return &Desk{ledger: usecase.New(fileRepository(path))} }

// NewDesktopDesk opens a desk with separate manual and demo journals.
func NewDesktopDesk(manualPath, demoPath string) *Desk {
	d := NewDesk(manualPath)
	d.demo = usecase.New(fileRepository(demoPath))
	return d
}

// NewHandler serves the market ledger backed by the journal at path.
func NewHandler(path string) http.Handler { return NewDesk(path).Handler() }

func (d *Desk) ledgerFor(mode string) *usecase.Ledger {
	if mode == "demo" && d.demo != nil {
		return d.demo
	}
	return d.ledger
}
func (d *Desk) requestLedger(r *http.Request) *usecase.Ledger {
	return d.ledgerFor(r.URL.Query().Get("mode"))
}

// Query describes the filters and optional revision for a market report.
type Query struct {
	Mode     string `json:"mode"`
	Product  string `json:"product"`
	Account  string `json:"account"`
	From     string `json:"from"`
	To       string `json:"to"`
	Channel  string `json:"channel"`
	Revision string `json:"revision"`
}

var errChannel = errors.New("неизвестная площадка")

type reportData struct {
	SourceGaps  []string                     `json:"sourceGaps,omitempty"`
	Accounts    []string                     `json:"accounts"`
	Editable    map[int64]bool               `json:"editable"`
	Corrections []usecase.Correction         `json:"corrections"`
	SaleOrigins map[int64]usecase.SaleOrigin `json:"saleOrigins"`
	Sources     usecase.Sources              `json:"sources"`
	Products    []usecase.Product            `json:"products"`
	Unmapped    []usecase.ExternalSKU        `json:"unmapped"`
	domain.MarketLedger
	Groups   []reportGroup `json:"groups"`
	Demo     bool          `json:"demo"`
	Revision string        `json:"revision"`
}

func (d *Desk) report(ctx context.Context, q Query) (reportData, error) {
	if q.Channel != "" && q.Channel != "Ozon" && q.Channel != "Wildberries" {
		return reportData{}, errChannel
	}
	display, err := d.ledgerFor(q.Mode).Report(q.From, q.To)
	if err != nil {
		return reportData{}, err
	}
	if len(q.Account) > 160 || len(q.Product) > 80 || strings.ContainsRune(q.Account, 0) || strings.ContainsRune(q.Product, 0) {
		return reportData{}, usecase.ErrCatalog
	}
	view := filterReportLedger(display.Ledger, display.SaleOrigins, q)
	groups, err := aggregateReport(ctx, view)
	if err != nil {
		return reportData{}, err
	}
	accountSet := map[string]bool{"manual": true}
	for _, b := range display.Catalog.Bindings {
		accountSet[b.Platform+"/"+b.Account] = true
	}
	accounts := slices.Sorted(maps.Keys(accountSet))
	data := reportData{MarketLedger: view, Groups: groups, Demo: display.Demo, Products: display.Catalog.Products, Unmapped: display.Catalog.Unmapped, Sources: display.Sources, SaleOrigins: display.SaleOrigins, Editable: display.Editable, Corrections: display.Corrections, Accounts: accounts}
	data.SourceGaps = reportSourceGaps(display.Sources.Status, q)
	q.Revision = ""
	encoded, err := json.Marshal(struct {
		Query Query
		Data  reportData
	}{q, data}, json.Deterministic(true))
	if err != nil {
		return reportData{}, err
	}

	revision := sha256.Sum256(encoded)
	data.Revision = hex.EncodeToString(revision[:])
	return data, nil
}

func reportSourceGaps(statuses []usecase.SourceStatus, q Query) []string {
	var gaps []string
	for _, s := range statuses {
		account := s.Platform + "/" + s.Account
		if s.Complete || (q.Channel != "" && q.Channel != s.Platform) || (q.Account != "" && q.Account != account) {
			continue
		}
		if (q.To != "" && q.To < s.From) || (s.To != "" && s.To < q.From) {
			continue
		}
		gaps = append(gaps, account)
	}
	slices.Sort(gaps)
	return slices.Compact(gaps)
}

func filterReportLedger(view domain.MarketLedger, saleOrigins map[int64]usecase.SaleOrigin, q Query) domain.MarketLedger {
	accountOf := func(id int64) string {
		if source, ok := saleOrigins[id]; ok {
			return source.SKU.Platform + "/" + source.SKU.Account
		}
		return "manual"
	}
	keepMoney := func(id int64, channel, product string) bool {
		return (q.Channel == "" || q.Channel == channel) && (q.Product == "" || q.Product == product) && (q.Account == "" || q.Account == accountOf(id))
	}
	view.Sales = slices.DeleteFunc(view.Sales, func(s domain.MarketSale) bool { return !keepMoney(s.ID, s.Channel, s.Product) })
	view.Returns = slices.DeleteFunc(view.Returns, func(r domain.MarketReturn) bool { return !keepMoney(r.OriginalSaleID, r.Channel, r.Product) })
	view.Charges = slices.DeleteFunc(view.Charges, func(c domain.MarketCharge) bool { return !keepMoney(c.ID, c.Channel, "") })
	// Physical stock is independent of the sales channel and account.
	if q.Product != "" {
		view.Receipts = slices.DeleteFunc(view.Receipts, func(r domain.MarketReceipt) bool { return r.Product != q.Product })
		view.Stock = slices.DeleteFunc(view.Stock, func(r domain.MarketStock) bool { return r.Product != q.Product })
	}
	return view
}

func readQuery(r *http.Request) Query {
	q := r.URL.Query()
	return Query{Mode: q.Get("mode"), From: q.Get("from"), To: q.Get("to"), Channel: q.Get("channel"), Product: q.Get("product"), Account: q.Get("account"), Revision: q.Get("revision")}
}

// Handler serves the market ledger UI and API.
func (d *Desk) Handler() http.Handler {
	mux := http.NewServeMux()
	files, err := fs.Sub(assets, "web")
	if err != nil {
		panic(err)
	}
	mux.Handle("GET /", http.FileServerFS(files))
	d.registerDemoRoutes(mux)
	d.registerMovementRoutes(mux)
	d.registerCatalogRoutes(mux)
	d.registerSourceRoutes(mux)
	d.registerReportRoutes(mux)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self'; script-src 'self'; object-src 'none'; form-action 'self'; base-uri 'none'")
		mux.ServeHTTP(w, r)
	})
}

func (d *Desk) registerDemoRoutes(mux *http.ServeMux) {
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
		ledger := d.ledgerFor("demo")
		if err := ledger.ImportWithBindings(fakeRecords(), fakeBindings()); err != nil {
			respond(w, err)
			return
		}
		sources, err := ledger.Sources()
		if err == nil && len(sources.Status) == 0 {
			err = ledger.ApplySources(fakeBatches("initial"))
		}
		if err != nil {
			respond(w, err)
			return
		}
		mode := "manual"
		if d.demo != nil {
			mode = "demo"
		}
		writeJSON(w, 200, struct {
			OK   bool   `json:"ok"`
			Mode string `json:"mode"`
		}{OK: true, Mode: mode})
	})
}

func (d *Desk) registerMovementRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/movements", func(w http.ResponseWriter, r *http.Request) {
		if !acceptJSON(w, r) {
			return
		}
		var in domain.MarketMovementInput
		if err := json.UnmarshalRead(http.MaxBytesReader(w, r.Body, 8192), &in, json.RejectUnknownMembers(true)); err != nil {
			writeJSON(w, 400, map[string]string{"error": "Не удалось прочитать операцию"})
			return
		}
		respond(w, d.requestLedger(r).Add(in))
	})
	mux.HandleFunc("GET /api/corrections", func(w http.ResponseWriter, r *http.Request) {
		data, err := d.requestLedger(r).Corrections()
		if err != nil {
			respond(w, err)
			return
		}
		writeJSON(w, 200, data)
	})
	mux.HandleFunc("GET /api/movements/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			respond(w, domain.ErrMarketMovement)
			return
		}
		movement, err := d.requestLedger(r).Movement(id)
		if err != nil {
			respond(w, err)
			return
		}
		writeJSON(w, 200, movement)
	})
	mux.HandleFunc("POST /api/movements/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			respond(w, domain.ErrMarketMovement)
			return
		}
		var in usecase.MovementEditRequest
		if !readCatalogJSON(w, r, &in) {
			return
		}
		respond(w, d.requestLedger(r).Correct(id, in))
	})
}

func (d *Desk) registerCatalogRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/catalog", func(w http.ResponseWriter, r *http.Request) {
		catalog, err := d.requestLedger(r).Catalog()
		if err != nil {
			respond(w, err)
			return
		}
		writeJSON(w, 200, catalog)
	})
	mux.HandleFunc("POST /api/catalog/products", func(w http.ResponseWriter, r *http.Request) {
		var in usecase.Product
		if !readCatalogJSON(w, r, &in) {
			return
		}
		product, err := d.requestLedger(r).SaveProduct(in)
		if err != nil {
			respond(w, err)
			return
		}
		writeJSON(w, 200, product)
	})
	mux.HandleFunc("POST /api/catalog/preview", func(w http.ResponseWriter, r *http.Request) {
		var in usecase.BindRequest
		if !readCatalogJSON(w, r, &in) {
			return
		}
		preview, err := d.requestLedger(r).PreviewBinding(in)
		if err != nil {
			respond(w, err)
			return
		}
		writeJSON(w, 200, preview)
	})
	mux.HandleFunc("POST /api/catalog/bindings", func(w http.ResponseWriter, r *http.Request) {
		var in usecase.BindRequest
		if !readCatalogJSON(w, r, &in) {
			return
		}
		binding, err := d.requestLedger(r).Bind(in)
		if err != nil {
			respond(w, err)
			return
		}
		writeJSON(w, 200, binding)
	})
}

func (d *Desk) registerSourceRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/sources", func(w http.ResponseWriter, r *http.Request) {
		data, err := d.requestLedger(r).Sources()
		if err != nil {
			respond(w, err)
			return
		}
		writeJSON(w, 200, data)
	})
	mux.HandleFunc("POST /api/reconcile", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Mode string `json:"mode"`
		}
		if !readCatalogJSON(w, r, &in) {
			return
		}
		if in.Mode != "revision" && in.Mode != "gap" {
			respond(w, usecase.ErrSourceBatch)
			return
		}
		for _, batch := range fakeBatches(in.Mode) {
			if err := d.requestLedger(r).Sync(r.Context(), fakeFeed{mode: in.Mode}, batch.SourceStatus); err != nil {
				respond(w, err)
				return
			}
		}
		respond(w, nil)
	})
}

func (d *Desk) registerReportRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/return-options", func(w http.ResponseWriter, r *http.Request) {
		report, err := d.requestLedger(r).Report("", "")
		if err != nil {
			respond(w, err)
			return
		}
		returned := map[int64]int64{}
		for _, row := range report.Ledger.Returns {
			returned[row.OriginalSaleID] += row.Units
		}
		type candidate struct {
			ID        int64  `json:"id"`
			Date      string `json:"date"`
			Product   string `json:"product"`
			Channel   string `json:"channel"`
			Warehouse string `json:"warehouse"`
			Remaining int64  `json:"remaining"`
		}
		values := []candidate{}
		for _, s := range report.Ledger.Sales {
			remaining := s.Units - returned[s.ID]
			if remaining > 0 {
				values = append(values, candidate{s.ID, s.Date, s.Product, s.Channel, s.Warehouse, remaining})
			}
		}
		writeJSON(w, 200, values)
	})
	mux.HandleFunc("GET /api/report", func(w http.ResponseWriter, r *http.Request) {
		data, err := d.report(r.Context(), readQuery(r))
		if err != nil {
			respond(w, err)
			return
		}
		writeJSON(w, 200, data)
	})
	mux.HandleFunc("GET /api/export/{format}", func(w http.ResponseWriter, r *http.Request) {
		file, err := d.Export(r.Context(), readQuery(r), r.PathValue("format"))
		if err != nil {
			respond(w, err)
			return
		}
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": file.Name}))
		w.Header().Set("Content-Type", file.Type)
		_, _ = w.Write(file.Data)
	})
}

func readCatalogJSON(w http.ResponseWriter, r *http.Request, target any) bool {
	if !acceptJSON(w, r) {
		return false
	}
	if err := json.UnmarshalRead(http.MaxBytesReader(w, r.Body, 8192), target, json.RejectUnknownMembers(true)); err != nil {
		writeJSON(w, 400, map[string]string{"error": "Не удалось прочитать данные каталога"})
		return false
	}
	return true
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
	if errors.Is(err, errFormat) || errors.Is(err, errChannel) {
		writeJSON(w, 400, map[string]string{"error": err.Error()})
		return
	}
	if errors.Is(err, errConverter) {
		writeJSON(w, 503, map[string]string{"error": err.Error()})
		return
	}
	if errors.Is(err, errSQL) {
		writeJSON(w, 503, map[string]string{"error": "SQL-отчет недоступен. Проверьте sqlite3."})
		return
	}
	if errors.Is(err, usecase.ErrSourceBatch) {
		writeJSON(w, 422, map[string]string{"error": usecase.ErrSourceBatch.Error()})
		return
	}
	for _, target := range [...]error{
		domain.ErrMarketMovement,
		domain.ErrMarketStock,
		domain.ErrMarketPeriod,
		domain.ErrMarketReportLimit,
		errReportChanged,
		usecase.ErrLimit,
		usecase.ErrDemoMix,
		usecase.ErrCatalog,
		usecase.ErrBindingChanged,
		usecase.ErrSyncInProgress,
		usecase.ErrMovementLocked,
		usecase.ErrMovementChanged,
		usecase.ErrCorrectionReason,
	} {
		if errors.Is(err, target) {
			writeJSON(w, 422, map[string]string{"error": err.Error()})
			return
		}
	}
	writeJSON(w, 500, map[string]string{"error": "Не удалось прочитать или сохранить журнал"})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.MarshalWrite(w, value)
}
