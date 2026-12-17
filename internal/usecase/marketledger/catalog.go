package marketledger

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"
)

var (
	ErrCatalog        = errors.New("проверьте товар, кабинет и SKU")
	ErrBindingChanged = errors.New("привязку уже кто-то изменил. Обновите каталог и повторите")
)

type Product struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Article string `json:"article"`
}

type ExternalSKU struct {
	Platform string `json:"platform"`
	Account  string `json:"account"`
	SKU      string `json:"sku"`
}

type Binding struct {
	ExternalSKU
	Product string `json:"product"`
}

type BindRequest struct {
	Binding
	Previous string `json:"previous"`
}

type BindingPreview struct {
	Binding
	Previous string `json:"previous"`
	Affected int    `json:"affected"`
}

type Catalog struct {
	Products []Product        `json:"products"`
	Bindings []Binding        `json:"bindings"`
	History  []BindingPreview `json:"history"`
	Unmapped []ExternalSKU    `json:"unmapped"`
}

type State struct {
	Corrections []Correction       `json:"corrections,omitempty"`
	Checkpoints []SourceCheckpoint `json:"checkpoints,omitempty"`
	Sources     Sources            `json:"sources"`
	Version     int                `json:"version"`
	Records     []Record           `json:"records"`
	Catalog     Catalog            `json:"catalog"`
}

func validCatalogText(s string, max int) bool {
	return s != "" && len(s) <= max && strings.IndexFunc(s, unicode.IsControl) < 0
}

func (s ExternalSKU) valid() bool {
	return (s.Platform == "Ozon" || s.Platform == "Wildberries") && validCatalogText(s.Account, 80) && validCatalogText(s.SKU, 80)
}

func (l *Ledger) Catalog() (Catalog, error) {
	state, err := l.repository.Read()
	if err != nil {
		return Catalog{}, err
	}
	state.prepare()
	return state.Catalog, nil
}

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

func (l *Ledger) PreviewBinding(req BindRequest) (BindingPreview, error) {
	if !req.ExternalSKU.valid() {
		return BindingPreview{}, ErrCatalog
	}
	state, err := l.repository.Read()
	if err != nil {
		return BindingPreview{}, err
	}
	state.prepare()
	return state.preview(req.Binding)
}

func (l *Ledger) Bind(req BindRequest) (BindingPreview, error) {
	if !req.ExternalSKU.valid() {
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
	if s.Catalog.Products == nil {
		s.Catalog.Products = []Product{}
	}
	if s.Catalog.Bindings == nil {
		s.Catalog.Bindings = []Binding{}
	}
	if s.Catalog.History == nil {
		s.Catalog.History = []BindingPreview{}
	}
	s.Catalog.Unmapped = []ExternalSKU{}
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
