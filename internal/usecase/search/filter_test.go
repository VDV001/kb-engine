package search_test

import (
	"slices"
	"testing"

	"github.com/daniil/kb-engine/internal/domain"
	"github.com/daniil/kb-engine/internal/usecase/search"
)

// Фильтрация записей жила в adapter/tui, и веб позвать ее не мог — не потому,
// что «написана дважды», а потому что заперта в чужом адаптере. Отсюда замер
// issue #252: «кубернетес» давал 10 записей в терминале и ноль в браузере.
// Эти случаи закрепляют поведение НА УРОВНЕ USECASE, откуда его видят обе
// поверхности.
func entry(t *testing.T, id int, title string, tags ...string) domain.Entry {
	t.Helper()
	cat, err := domain.NewCategory("articles")
	if err != nil {
		t.Fatalf("category: %v", err)
	}
	life, err := domain.NewLifecycle("active")
	if err != nil {
		t.Fatalf("lifecycle: %v", err)
	}
	read, err := domain.NewReadState("read")
	if err != nil {
		t.Fatalf("readstate: %v", err)
	}
	e, err := domain.NewEntry(domain.EntryParams{
		ID: id, Kind: domain.KindArticle, Title: title,
		Category: cat, Lifecycle: life, ReadState: &read, Tags: tags,
	})
	if err != nil {
		t.Fatalf("entry %d: %v", id, err)
	}
	return e
}

// withDescription пересобирает запись с описанием.
//
// Отдельно, потому что описание — единственное поле, где живет смысл записи:
// замер по живому каталогу дал 95 записей из 124 по запросу «контекст»,
// которые находятся ТОЛЬКО описанием. Витрина искала по нему всегда, терминал
// не искал никогда, и до #252 это расхождение было незаметно.
func withDescription(t *testing.T, e domain.Entry, desc string) domain.Entry {
	t.Helper()
	read := e.ReadState()
	out, err := domain.NewEntry(domain.EntryParams{
		ID: e.ID(), Kind: e.Kind(), Title: e.Title(), Description: desc,
		Category: e.Category(), Lifecycle: e.Lifecycle(), ReadState: read, Tags: e.Tags(),
	})
	if err != nil {
		t.Fatalf("entry with description: %v", err)
	}
	return out
}

func TestFilter_atUsecaseLevel(t *testing.T) {
	entries := []domain.Entry{
		entry(t, 3, "Оркестрация контейнеров", "kubernetes"),
		withDescription(t, entry(t, 13, "Как читать чужой код"),
			"разбор постмортема: что мешало понять систему"),
		entry(t, 300, "Дневник рефакторинга"),
	}

	cases := []struct {
		name  string
		query string
		want  []int
	}{
		{"пустой запрос ничего не отсеивает", "", []int{3, 13, 300}},
		{"кириллицей по латинскому тегу", "кубернетес", []int{3}},
		{"слова соединяются через И", "оркестрация контейнеров", []int{3}},
		{"решетка адресует ровно один id", "#3", []int{3}},
		{"ничего не найдено — пустой список", "телепортация", nil},
		{"описание тоже ищется", "постмортем", []int{13}},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := search.Filter(entries, c.query)
			if len(got) != len(c.want) {
				t.Fatalf("%q: получено %d записей, ожидалось %d", c.query, len(got), len(c.want))
			}
			for i, id := range c.want {
				if got[i].ID() != id {
					t.Errorf("%q: позиция %d — id %d, ожидался %d", c.query, i, got[i].ID(), id)
				}
			}
		})
	}
}

// Выдача — по силе совпадения, а не по номеру записи: слово в названии выше
// слова в метке, метка выше описания, целое слово выше начала слова («SLA» —
// не «Slack»). Равные — в порядке каталога. Протыкивание 06.11: статья с SLA
// в названии стояла восьмой из 19, потому что номер у нее больше.
func TestFilter_ranksByWhereTheWordIs(t *testing.T) {
	es := []domain.Entry{
		withDescription(t, entry(t, 1, "Платформа агентов"), "интеграция со Slack и почтой"),
		withDescription(t, entry(t, 2, "Поддержка клиентов"), "договоренность про SLA до инцидента"),
		entry(t, 3, "Метрики сервиса", "sla"),
		entry(t, 4, "Между нами SLA: бизнес и поддержка"),
		withDescription(t, entry(t, 5, "Еще одна поддержка"), "тоже про SLA"),
	}
	cases := []struct {
		query string
		want  []int
	}{
		{"SLA", []int{4, 3, 2, 5, 1}},
		{"#3", []int{3}},
	}
	for _, tc := range cases {
		var got []int
		for _, e := range search.Filter(es, tc.query) {
			got = append(got, e.ID())
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%q: %v, want %v", tc.query, got, tc.want)
		}
	}
}

func TestFilterCanonicalUnicode(t *testing.T) {
	matcher := search.New(nil)
	for _, tc := range []struct {
		name  string
		title string
		query string
		hit   string
	}{
		{"short composed query", "Е\u0308лка", "ёл", "Е\u0308лка"},
		{"short decomposed query", "Ёлка", "е\u0308л", "Ёлка"},
		{"preserve ё and е folding", "Ёлка", "ел", "Ёлка"},
		{"decomposed filename", "вложение cafe\u0301.pdf", "café.pdf", "cafe\u0301.pdf"},
		{"composed filename", "вложение café.pdf", "cafe\u0301.pdf", "café.pdf"},
		{"canonical before lowercase", "I\u0307T", "İT", "I\u0307T"},
		{"different letters", "Ёлка", "ял", ""},
		{"mark left after NFC keeps the boundary", "ego z\u20ddGO", "go", "GO"},
		{"short word boundary", "Оре\u0308л", "ёл", ""},
		{"preserve ASCII identifiers", "svc foo_bar-123", "foo_bar-123", "foo_bar-123"},
		{"keep compatibility characters distinct", "Version ①", "1", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := entry(t, 1, tc.title)
			found := search.FilterWith([]domain.Entry{e}, tc.query, matcher)
			why := search.Explain(e, tc.query, matcher)
			if tc.hit == "" {
				if len(found) != 0 || len(why) != 0 {
					t.Fatalf("unexpected match %q in %q, explanation = %+v", tc.query, tc.title, why)
				}
				return
			}
			if len(found) != 1 {
				t.Fatalf("no match for %q in %q, explanation = %+v", tc.query, tc.title, why)
			}
			if len(why) != 1 || why[0].Field != search.FieldTitle || why[0].How != search.HowExact || why[0].Hit != tc.hit {
				t.Errorf("Explain = %+v, want exact title hit %q", why, tc.hit)
			}
		})
	}
}

func TestFilterCanonicalUnicodeRanksSpellingsEqually(t *testing.T) {
	for _, tc := range []struct {
		first, second, query string
	}{
		{"cafe\u0301", "café", "café"},
		{"cafe\u0301", "café", "cafe\u0301"},
		{"a\u0315\u0301", "á\u0315", "á"},
	} {
		entries := []domain.Entry{entry(t, 1, tc.first), entry(t, 2, tc.second)}
		var ids []int
		for _, e := range search.Filter(entries, tc.query) {
			ids = append(ids, e.ID())
		}
		if !slices.Equal(ids, []int{1, 2}) {
			t.Errorf("search for %q in %q and %q: rank %v, want [1 2]", tc.query, tc.first, tc.second, ids)
		}
	}
}
