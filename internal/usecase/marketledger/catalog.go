package marketledger

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"
)

var (
	// ErrCatalog indicates an invalid product or marketplace SKU.
	ErrCatalog = errors.New("проверьте товар, кабинет и SKU")
	// ErrBindingChanged indicates that the current binding differs from the one the caller expects.
	ErrBindingChanged = errors.New("привязку уже кто-то изменил. Обновите каталог и повторите")
)

// Product identifies an internal catalog item by ID, name, and article.
type Product struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Article string `json:"article"`
}

// ExternalSKU identifies a marketplace listing within a seller account.
type ExternalSKU struct {
	Platform string `json:"platform"`
	Account  string `json:"account"`
	SKU      string `json:"sku"`
}

// Binding maps a marketplace listing to an internal product ID.
type Binding struct {
	ExternalSKU
	Product string `json:"product"`
}

// BindRequest supplies a binding and the product ID the caller expects it to replace.
type BindRequest struct {
	Binding
	Previous string `json:"previous"`
}

// BindingPreview reports the previous product and the number of records affected by a binding.
type BindingPreview struct {
	Binding
	Previous string `json:"previous"`
	Affected int    `json:"affected"`
}

// Catalog contains products, current SKU bindings, binding history, and unbound SKUs.
type Catalog struct {
	Products []Product        `json:"products"`
	Bindings []Binding        `json:"bindings"`
	History  []BindingPreview `json:"history"`
	Unmapped []ExternalSKU    `json:"unmapped"`
}

// State is the persisted ledger, including its catalog, source metadata, and corrections.
type State struct {
	OzonJournal  []OzonJournalDay   `json:"ozonJournal,omitempty"`
	WBStatements []WBStatement      `json:"wbStatements,omitempty"`
	Corrections  []Correction       `json:"corrections,omitempty"`
	Checkpoints  []SourceCheckpoint `json:"checkpoints,omitempty"`
	Sources      Sources            `json:"sources"`
	Version      int                `json:"version"`
	Records      []Record           `json:"records"`
	Catalog      Catalog            `json:"catalog"`
}

func validCatalogText(s string, max int) bool {
	return s != "" && len(s) <= max && strings.IndexFunc(s, unicode.IsControl) < 0
}

func (s ExternalSKU) valid() bool {
	return (s.Platform == "Ozon" || s.Platform == "Wildberries") && validCatalogText(s.Account, 80) && validCatalogText(s.SKU, 80)
}

// Catalog returns the prepared catalog with any unbound marketplace SKUs.
func (l *Ledger) Catalog() (Catalog, error) {
	state, err := l.repository.Read()
	if err != nil {
		return Catalog{}, err
	}
	state.prepare()
	return state.Catalog, nil
}

// SaveProduct creates a product or updates the product with the supplied ID.
func (l *Ledger) SaveProduct(product Product) (Product, error) {
	product.ID = strings.TrimSpace(product.ID)
	product.Name = strings.TrimSpace(product.Name)
	product.Article = strings.TrimSpace(product.Article)
	if !validCatalogText(product.Name, 120) || !validCatalogText(product.Article, 80) {
		return Product{}, ErrCatalog
	}
	err := l.repository.Update(func(state *State) (bool, error) {
		state.prepare()
		index := slices.IndexFunc(state.Catalog.Products, func(p Product) bool { return p.ID == product.ID })
		if product.ID != "" && index < 0 {
			return false, ErrCatalog
		}
		if slices.ContainsFunc(state.Catalog.Products, func(p Product) bool { return p.ID != product.ID && p.Article == product.Article }) {
			return false, fmt.Errorf("%w: артикул уже есть в каталоге", ErrCatalog)
		}
		if index >= 0 {
			state.Catalog.Products[index] = product
			return true, nil
		}
		product.ID = fmt.Sprintf("P%04d", len(state.Catalog.Products)+1)
		for n := len(state.Catalog.Products) + 2; slices.ContainsFunc(state.Catalog.Products, func(p Product) bool { return p.ID == product.ID }); n++ {
			product.ID = fmt.Sprintf("P%04d", n)
		}
		state.Catalog.Products = append(state.Catalog.Products, product)
		return true, nil
	})
	return product, err
}

// PreviewBinding shows which records a proposed SKU binding would affect.
func (l *Ledger) PreviewBinding(req BindRequest) (BindingPreview, error) {
	if !req.valid() {
		return BindingPreview{}, ErrCatalog
	}
	state, err := l.repository.Read()
	if err != nil {
		return BindingPreview{}, err
	}
	state.prepare()
	return state.preview(req.Binding)
}

// Bind updates an SKU mapping if its previous product matches the request and ledger replay succeeds.
func (l *Ledger) Bind(req BindRequest) (BindingPreview, error) {
	if !req.valid() {
		return BindingPreview{}, ErrCatalog
	}
	var applied BindingPreview
	err := l.repository.Update(func(state *State) (bool, error) {
		state.prepare()
		result, err := state.preview(req.Binding)
		if err != nil {
			return false, err
		}
		if result.Previous != req.Previous {
			return false, ErrBindingChanged
		}
		applied = result
		if result.Previous == req.Product {
			return false, nil
		}
		idx := slices.IndexFunc(state.Catalog.Bindings, func(b Binding) bool { return b.ExternalSKU == req.ExternalSKU })
		if idx < 0 {
			state.Catalog.Bindings = append(state.Catalog.Bindings, req.Binding)
		} else {
			state.Catalog.Bindings[idx] = req.Binding
		}
		state.Catalog.History = append(state.Catalog.History, result)
		if _, err := calculate(state, "", ""); err != nil {
			return false, err
		}
		return true, nil
	})
	return applied, err
}

func (s *State) preview(binding Binding) (BindingPreview, error) {
	if !slices.ContainsFunc(s.Catalog.Products, func(p Product) bool { return p.ID == binding.Product }) {
		return BindingPreview{}, ErrCatalog
	}
	result := BindingPreview{Binding: binding}
	for _, b := range s.Catalog.Bindings {
		if b.ExternalSKU == binding.ExternalSKU {
			result.Previous = b.Product
			break
		}
	}
	for _, record := range s.Records {
		if record.Source != nil && *record.Source == binding.ExternalSKU {
			result.Affected++
		}
	}
	return result, nil
}

func (s *State) prepare() {
	s.Version = 1
	s.Catalog.prepare()
	known := map[string]bool{}
	for _, p := range s.Catalog.Products {
		known[p.ID] = true
	}
	for _, row := range s.Records {
		if row.Source != nil && !slices.ContainsFunc(s.Catalog.Bindings, func(b Binding) bool { return b.ExternalSKU == *row.Source }) && !slices.Contains(s.Catalog.Unmapped, *row.Source) {
			s.Catalog.Unmapped = append(s.Catalog.Unmapped, *row.Source)
		}
		id := row.Input.Product
		if id != "" && !known[id] {
			name := id
			switch id {
			case "A":
				name = "Товар А"
			case "B":
				name = "Товар Б"
			}
			s.Catalog.Products = append(s.Catalog.Products, Product{ID: id, Name: name, Article: id})
			known[id] = true
		}
	}
}

func (c *Catalog) prepare() {
	if c.Products == nil {
		c.Products = []Product{}
	}
	if c.Bindings == nil {
		c.Bindings = []Binding{}
	}
	if c.History == nil {
		c.History = []BindingPreview{}
	}
	c.Unmapped = []ExternalSKU{}
}

func (c *Catalog) addInitialBindings(initial []Binding) bool {
	changed := false
	for _, newBinding := range initial {
		if slices.ContainsFunc(c.Bindings, func(b Binding) bool { return b.ExternalSKU == newBinding.ExternalSKU }) {
			continue
		}
		c.Bindings = append(c.Bindings, newBinding)
		changed = true
	}
	return changed
}
