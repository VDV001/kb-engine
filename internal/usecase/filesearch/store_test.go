package filesearch_test

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/daniil/kb-engine/internal/domain"
	"github.com/daniil/kb-engine/internal/usecase/filesearch"
)

type file struct {
	text string
	mod  time.Time
}

// countingSource считает чтения: инкрементальная сборка обязана не читать
// файлы, которые не менялись.
type countingSource struct {
	files map[string]file
	reads *int
}

func (s countingSource) Walk(ctx context.Context, fn func(domain.FileDoc) error) error {
	keys := make([]string, 0, len(s.files))
	for k := range s.files {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		d, err := domain.NewFileDoc(k, int64(len(s.files[k].text)), s.files[k].mod)
		if err != nil {
			return err
		}
		if err := fn(d); err != nil {
			return err
		}
	}
	return nil
}

func (s countingSource) ReadText(path string) (string, error) {
	*s.reads++
	return s.files[path].text, nil
}

func (s countingSource) Check(string) error { return nil }

type memStore struct {
	snap     *filesearch.Snapshot
	saves    int
	failSave bool
}

func (m *memStore) Load() (filesearch.Snapshot, bool, error) {
	if m.snap == nil {
		return filesearch.Snapshot{}, false, nil
	}
	return *m.snap, true, nil
}

func (m *memStore) Save(s filesearch.Snapshot) error {
	if m.failSave {
		return errors.New("synthetic snapshot write failure")
	}
	m.snap = &s
	m.saves++
	return nil
}

// t0 заведомо в прошлом: файлы моложе прошлой сборки перечитываются (racy-clean).
var t0 = time.Date(2026, 10, 1, 10, 0, 0, 0, time.UTC)

func TestService_RebuildReadsOnlyChangedFiles(t *testing.T) {
	store := &memStore{}
	reads := 0
	files := map[string]file{
		"/w/a.md": {"договор поставки", t0},
		"/w/b.md": {"заявка на оплату", t0},
		"/w/c.md": {"будет удален", t0},
	}
	src := countingSource{files: files, reads: &reads}

	// Первый запуск: снимка нет, читаются все файлы, снимок сохраняется.
	svc := filesearch.NewService(src, filesearch.WithStore(store))
	if _, err := svc.Build(context.Background()); err != nil {
		t.Fatal(err)
	}
	if reads != 3 || store.saves != 1 {
		t.Fatalf("первая сборка: reads=%d saves=%d", reads, store.saves)
	}

	// Второй запуск — новый процесс, индекс берется со «диска»: изменился b,
	// удален c, добавлен d. Читаются только b и d.
	files["/w/b.md"] = file{"заявка на оплату договора", t0.Add(time.Minute)}
	delete(files, "/w/c.md")
	files["/w/d.md"] = file{"новый договор", t0}
	reads = 0
	svc2 := filesearch.NewService(src, filesearch.WithStore(store))
	st, err := svc2.Build(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if reads != 2 || st.Reused != 1 || st.Indexed != 3 {
		t.Fatalf("инкремент: reads=%d stats=%+v", reads, st)
	}

	// Снимок отвечает ровно как свежая сборка: а (из снимка), b и d (свежие).
	hits, err := svc2.Search("договор", 10)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, h := range hits {
		got = append(got, h.Doc.Path())
	}
	slices.Sort(got)
	if !slices.Equal(got, []string{"/w/a.md", "/w/b.md", "/w/d.md"}) {
		t.Fatalf("hits = %q", got)
	}
	if h, _ := svc2.Search("удален", 5); len(h) != 0 {
		t.Fatalf("удаленный файл остался в индексе: %+v", h)
	}
}

func TestService_InMemoryReplaceIsIncrementalToo(t *testing.T) {
	// Смена папок в окне: прежний индекс в памяти служит снимком, и общие
	// файлы не перечитываются.
	reads := 0
	files := map[string]file{"/w/a.md": {"договор", t0}}
	svc := filesearch.NewService(countingSource{files: files, reads: &reads})
	if _, err := svc.Build(context.Background()); err != nil {
		t.Fatal(err)
	}
	files["/w/b.md"] = file{"еще договор", t0}
	reads = 0
	st, err := svc.Replace(context.Background(), countingSource{files: files, reads: &reads})
	if err != nil {
		t.Fatal(err)
	}
	if reads != 1 || st.Reused != 1 {
		t.Fatalf("reads=%d stats=%+v", reads, st)
	}
}

func TestSnapshot_RoundTrip(t *testing.T) {
	ix := filesearch.NewIndex()
	d, err := domain.NewFileDoc("/w/a.md", 10, t0)
	if err != nil {
		t.Fatal(err)
	}
	created := t0.AddDate(-3, 0, -17)
	ix.Add(d.WithCreationTime(created), "договор поставки")
	back, err := filesearch.IndexFromSnapshot(ix.Snapshot())
	if err != nil {
		t.Fatal(err)
	}
	hits := back.Search("договора", 5)
	if len(hits) != 1 || hits[0].Doc.Path() != "/w/a.md" || !hits[0].Doc.ModTime().Equal(t0) || !hits[0].Doc.CreationTime().Equal(created) || hits[0].Doc.Size() != 10 {
		t.Fatalf("hits = %+v", hits)
	}
}

func TestIndexFromSnapshot_RejectsBrokenSnapshot(t *testing.T) {
	// Снимок с диска — внешние данные: битая ссылка на файл не должна уронить
	// поиск паникой, а относительный путь — пройти мимо NewFileDoc.
	for _, s := range []filesearch.Snapshot{
		{Version: filesearch.SnapshotVersion, Docs: []filesearch.DocRecord{{Path: "relative.md"}}},
		{Version: filesearch.SnapshotVersion, Docs: []filesearch.DocRecord{{Path: "/w/a.md"}}, Terms: []string{"x"}, Postings: [][]filesearch.Posting{{{Doc: 5, TF: 1}}}},
		{Version: filesearch.SnapshotVersion, Terms: []string{"x", "y"}, Postings: [][]filesearch.Posting{{}}},
		{Version: filesearch.SnapshotVersion + 1},
	} {
		if _, err := filesearch.IndexFromSnapshot(s); err == nil {
			t.Errorf("снимок %+v принят", s)
		}
	}
}

func TestIndex_IdentifiersStaySearchableInNamesAndQueries(t *testing.T) {
	// Отсев идентификаторов — только для содержимого: имя файла и запрос
	// человек пишет сам, и «invoice20261103» в имени обязан находиться.
	ix := filesearch.NewIndex()
	d, err := domain.NewFileDoc("/w/invoice20261103.md", 1, t0)
	if err != nil {
		t.Fatal(err)
	}
	ix.Add(d, "счет на оплату")
	if hits := ix.Search("invoice20261103", 5); len(hits) != 1 {
		t.Fatalf("имя с идентификатором не ищется: %d", len(hits))
	}
	if hits := ix.Search("оплату invoice20261103", 5); len(hits) != 1 {
		t.Fatalf("запрос с идентификатором потерял слово: %d", len(hits))
	}
}

func TestService_RacyCleanFileIsReread(t *testing.T) {
	// Файл, измененный в ту же секунду, что и прошлая сборка, мог быть
	// сохранен еще раз с тем же размером: доверять ему нельзя (как в git).
	store := &memStore{}
	reads := 0
	now := time.Now()
	files := map[string]file{"/w/a.md": {"старое", now}, "/w/b.md": {"давнее", now.Add(-time.Hour)}}
	src := countingSource{files: files, reads: &reads}
	if _, err := filesearch.NewService(src, filesearch.WithStore(store)).Build(context.Background()); err != nil {
		t.Fatal(err)
	}
	reads = 0
	st, err := filesearch.NewService(src, filesearch.WithStore(store)).Build(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if reads != 1 || st.Reused != 1 {
		t.Fatalf("свежий файл не перечитан: reads=%d stats=%+v", reads, st)
	}
}

func TestService_SnapshotFromOtherRulesIsIgnored(t *testing.T) {
	// Снимок, собранный другими правилами разбора слов, нельзя переиспользовать:
	// основы в нем не совпадут с основами запроса.
	store := &memStore{}
	reads := 0
	src := countingSource{files: map[string]file{"/w/a.md": {"договор", t0}}, reads: &reads}
	if _, err := filesearch.NewService(src, filesearch.WithStore(store)).Build(context.Background()); err != nil {
		t.Fatal(err)
	}
	store.snap.Rules = "other"
	reads = 0
	st, err := filesearch.NewService(src, filesearch.WithStore(store)).Build(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if st.Reused != 0 || reads != 1 || st.Warning == "" {
		t.Fatalf("чужие правила: reads=%d stats=%+v", reads, st)
	}
}

func TestService_NoChangesNoSave(t *testing.T) {
	store := &memStore{}
	reads := 0
	src := countingSource{files: map[string]file{"/w/a.md": {"договор", t0}}, reads: &reads}
	for range 2 {
		if _, err := filesearch.NewService(src, filesearch.WithStore(store)).Build(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if store.saves != 1 {
		t.Fatalf("снимок без изменений переписан: saves=%d", store.saves)
	}
}

func TestService_SamePathTwiceIsIndexedOnce(t *testing.T) {
	// Пересекающиеся корни (~/git и ~/git/kb-engine) дают тот же путь дважды.
	reads := 0
	src := dupSource{countingSource{files: map[string]file{"/w/a.md": {"договор", t0}}, reads: &reads}}
	svc := filesearch.NewService(src)
	for range 2 {
		st, err := svc.Build(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if st.Indexed != 1 {
			t.Fatalf("stats = %+v", st)
		}
	}
}

type dupSource struct{ countingSource }

func (s dupSource) Walk(ctx context.Context, fn func(domain.FileDoc) error) error {
	for range 2 {
		if err := s.countingSource.Walk(ctx, fn); err != nil {
			return err
		}
	}
	return nil
}

func TestSnapshot_KeepsOldAndFarDates(t *testing.T) {
	for _, mod := range []time.Time{time.Date(1601, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2400, 1, 1, 0, 0, 0, 5, time.UTC)} {
		ix := filesearch.NewIndex()
		d, err := domain.NewFileDoc("/w/a.md", 1, mod)
		if err != nil {
			t.Fatal(err)
		}
		ix.Add(d, "x слово")
		back, err := filesearch.IndexFromSnapshot(ix.Snapshot())
		if err != nil {
			t.Fatal(err)
		}
		if got := back.Search("слово", 1)[0].Doc.ModTime(); !got.Equal(mod) {
			t.Errorf("дата %v вернулась как %v", mod, got)
		}
	}
}

// Сброс освобождает память, но не доступ: чтение идет через источник, а
// следующая сборка берет индекс из снимка, не перечитывая файлы. Так MCP
// отпускает индекс сессии, которая давно не искала.
func TestService_ResetKeepsSourceAndReloadsFromStore(t *testing.T) {
	store := &memStore{}
	reads := 0
	src := countingSource{files: map[string]file{"/w/a.md": {"договор", t0}}, reads: &reads}
	svc := filesearch.NewService(src, filesearch.WithStore(store))
	built, err := svc.Build(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	svc.Reset(src)
	if _, err := svc.Search("договор", 5); !errors.Is(err, filesearch.ErrNotBuilt) {
		t.Fatalf("после сброса: err = %v, ждали ErrNotBuilt", err)
	}
	// Размер последнего индекса остается: search_files отдает его рядом с
	// выдачей, и сброс между поиском и Stats не должен давать «indexed: 0»
	// при найденных файлах (ревью #377).
	if st := svc.Stats(); !reflect.DeepEqual(st, built) {
		t.Fatalf("после сброса stats = %+v, ждали прежние %+v", st, built)
	}
	if text, err := svc.Read("/w/a.md"); err != nil || text != "договор" {
		t.Fatalf("чтение после сброса: %q, %v", text, err)
	}

	reads = 0
	st, err := svc.Build(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if reads != 0 || st.Reused != 1 || store.saves != 1 {
		t.Fatalf("сборка после сброса: reads=%d stats=%+v saves=%d, ждали снимок без чтения", reads, st, store.saves)
	}
	if hits, _ := svc.Search("договор", 5); len(hits) != 1 {
		t.Fatalf("hits = %v", hits)
	}
}

// Сброс на другой источник меняет границу чтения сразу и без сборки: сессия,
// которая не ищет, не должна обходить диск ради смены папок в окне (ревью #377).
func TestService_ResetToOtherSourceSwapsWithoutBuilding(t *testing.T) {
	store := &memStore{}
	reads := 0
	a := countingSource{files: map[string]file{"/a/x.md": {"договор", t0}}, reads: &reads}
	svc := filesearch.NewService(a, filesearch.WithStore(store))
	if _, err := svc.Build(context.Background()); err != nil {
		t.Fatal(err)
	}
	reads = 0
	b := walkCounting{countingSource{files: map[string]file{"/b/y.md": {"заявка", t0}}, reads: &reads}, new(int)}

	svc.Reset(b)
	if *b.walks != 0 || reads != 0 || store.saves != 1 {
		t.Fatalf("сброс собирал индекс: walks=%d reads=%d saves=%d", *b.walks, reads, store.saves)
	}
	if text, err := svc.Read("/b/y.md"); err != nil || text != "заявка" {
		t.Fatalf("чтение через новый источник: %q, %v", text, err)
	}
	if _, err := svc.Build(context.Background()); err != nil {
		t.Fatal(err)
	}
	if hits, _ := svc.Search("договор", 5); len(hits) != 0 {
		t.Fatalf("файл старого источника в выдаче: %v", hits)
	}
	if hits, _ := svc.Search("заявка", 5); len(hits) != 1 {
		t.Fatalf("hits = %v, ждали файл нового источника", hits)
	}
}

// walkCounting считает обходы: сброс источника обходить диск не должен.
type walkCounting struct {
	countingSource
	walks *int
}

func (s walkCounting) Walk(ctx context.Context, fn func(domain.FileDoc) error) error {
	*s.walks++
	return s.countingSource.Walk(ctx, fn)
}

func TestService_RebuildsLegacyUnicodeSnapshot(t *testing.T) {
	const decomposed = "е\u0308лка"
	const legacyRules = "634d5b077f5ff9f9"
	text := "Первая строка\nИскомая " + decomposed + " в тексте"
	files := map[string]file{
		"/w/a.md":               {text, t0},
		"/w/b.md":               {"ёлка", t0},
		"/w/invoice20261103.md": {"елка", t0},
		"/w/z.md":               {"элка", t0},
	}
	for _, legacy := range []bool{false, true} {
		name := "fresh"
		if legacy {
			name = "legacy"
		}
		t.Run(name, func(t *testing.T) {
			store := &memStore{}
			if legacy {
				store.snap = &filesearch.Snapshot{
					Version: filesearch.SnapshotVersion, Rules: legacyRules,
					BuiltSec: t0.Add(time.Hour).Unix(),
					Docs:     []filesearch.DocRecord{{Path: "/w/a.md", Size: int64(len(text)), ModSec: t0.Unix()}},
					Terms:    []string{"лка"}, Postings: [][]filesearch.Posting{{{Doc: 0, TF: 1}}},
				}
			}
			reads := 0
			svc := filesearch.NewService(countingSource{files: files, reads: &reads}, filesearch.WithStore(store))
			stats, err := svc.Build(t.Context())
			if err != nil || stats.Reused != 0 || reads != len(files) || store.saves != 1 {
				t.Fatalf("build = %+v, err=%v, reads=%d saves=%d", stats, err, reads, store.saves)
			}
			for _, query := range []string{"ёлка", decomposed} {
				hits, err := svc.Search(query, 10)
				got := make(map[string]string, len(hits))
				for _, hit := range hits {
					got[hit.Doc.Path()] = hit.Snippet
				}
				want := map[string]string{
					"/w/a.md":               "Искомая " + decomposed + " в тексте",
					"/w/b.md":               "ёлка",
					"/w/invoice20261103.md": "елка",
				}
				if err != nil || !reflect.DeepEqual(got, want) {
					t.Fatalf("search %q = %q, %v", query, got, err)
				}
			}
			hits, err := svc.Search("invoice20261103", 10)
			if err != nil || len(hits) != 1 || hits[0].Doc.Path() != "/w/invoice20261103.md" {
				t.Fatalf("ASCII identifier = %+v, %v", hits, err)
			}
		})
	}
}

func TestService_RetriesSavingRebuiltSnapshot(t *testing.T) {
	const path = "/w/a.md"
	const legacyRules = "634d5b077f5ff9f9"
	store := &memStore{
		snap:     &filesearch.Snapshot{Version: filesearch.SnapshotVersion, Rules: legacyRules},
		failSave: true,
	}
	reads := 0
	src := countingSource{files: map[string]file{path: {"е\u0308лка", t0}}, reads: &reads}
	svc := filesearch.NewService(src, filesearch.WithStore(store))
	if _, err := svc.Build(t.Context()); !errors.Is(err, filesearch.ErrSaveFailed) {
		t.Fatalf("first build = %v, want ErrSaveFailed", err)
	}
	if hits, err := svc.Search("ёлка", 1); err != nil || len(hits) != 1 {
		t.Fatalf("index in memory: hits=%v, err=%v", hits, err)
	}
	store.failSave = false
	stats, err := svc.Build(t.Context())
	if err != nil || stats.Reused != 1 || store.saves != 1 || store.snap.Rules == legacyRules {
		t.Fatalf("retry: stats=%+v, saves=%d, rules=%q, err=%v", stats, store.saves, store.snap.Rules, err)
	}
	if _, err := svc.Build(t.Context()); err != nil || store.saves != 1 {
		t.Fatalf("unchanged rebuild: saves=%d, err=%v", store.saves, err)
	}
}
