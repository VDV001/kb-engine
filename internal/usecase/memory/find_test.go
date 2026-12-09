package memory_test

import (
	"errors"
	"regexp"
	"strings"
	"testing"

	"github.com/daniil/kb-engine/internal/domain"
	"github.com/daniil/kb-engine/internal/usecase/memory"
	"github.com/daniil/kb-engine/internal/usecase/search"
)

// fakeEmbedder кладет текст на две оси: деньги и здоровье. Третья координата
// не дает нулевого вектора, у которого нет косинуса.
type fakeEmbedder struct {
	calls  int
	failOn string // если текст содержит это, вернуть ошибку
	down   error  // эмбеддер недоступен целиком
}

var (
	moneyAxis  = regexp.MustCompile(`(?i)фин|ден|бюдж`)
	healthAxis = regexp.MustCompile(`(?i)здоров|врач`)
)

func (e *fakeEmbedder) Embed(text string) (search.Vector, error) {
	e.calls++
	if e.down != nil {
		return nil, e.down
	}
	if e.failOn != "" && strings.Contains(text, e.failOn) {
		return nil, errors.New("отказ на записи")
	}
	return search.Vector{
		float32(len(moneyAxis.FindAllString(text, -1))),
		float32(len(healthAxis.FindAllString(text, -1))),
		0.1,
	}, nil
}

func finNote() memory.NoteText {
	return memory.NoteText{
		Note: domain.ColdNote{File: "budget-rules.md", Name: "budget-rules", Topic: "финансы", Description: "бюджет и деньги по месяцам", Digest: "d-fin"},
		Body: "Расходы считаем без переводов себе.",
	}
}

func docNote() memory.NoteText {
	return memory.NoteText{
		Note: domain.ColdNote{File: "doctor.md", Name: "doctor", Topic: "здоровье", Description: "визит к врачу раз в год", Digest: "d-doc"},
		Body: "Записаться к врачу. Код PROD-0079.",
	}
}

func names(h []memory.Hit) []string {
	var out []string
	for _, x := range h {
		out = append(out, x.Note.Name)
	}
	return out
}

func newFind(t *testing.T, texts ...memory.NoteText) (*fakeStore, *memory.Service) {
	t.Helper()
	st := &fakeStore{texts: texts}
	return st, memory.New(st, memory.Limits{})
}

// Текстовый поиск работает из коробки: без эмбеддера и без индекса.
func TestFind_textWorksOutOfTheBox(t *testing.T) {
	_, svc := newFind(t, finNote(), docNote())
	res, err := svc.Find("финансовый бюджет", memory.FindOptions{})
	if err != nil || res.Via != "text" || len(res.Hits) != 1 || res.Hits[0].Note.Name != "budget-rules" {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if res.Notice != "" {
		t.Errorf("без эмбеддера это штатный режим, а не деградация: %q", res.Notice)
	}
}

func TestFind_noMatchIsEmptyNotError(t *testing.T) {
	_, svc := newFind(t, finNote(), docNote())
	res, err := svc.Find("квантовая гравитация", memory.FindOptions{})
	if err != nil || len(res.Hits) != 0 {
		t.Fatalf("res=%+v err=%v", res, err)
	}
}

// Вектор идет первым: перефраз без общих слов с записью находится только им.
func TestFind_vectorFirst(t *testing.T) {
	emb := &fakeEmbedder{}
	st, svc := newFind(t, finNote(), docNote())
	svc = svc.WithEmbedder(emb, "bge-m3")
	if _, err := svc.BuildIndex(); err != nil {
		t.Fatal(err)
	}
	const q = "сколько денег уходит"
	if txt, _ := svc.Find(q, memory.FindOptions{Mode: memory.ModeText}); len(txt.Hits) != 0 {
		t.Fatalf("запрос выбран неудачно: текст его уже находит %v", names(txt.Hits))
	}
	res, err := svc.Find(q, memory.FindOptions{})
	if err != nil || res.Via != "vector" || len(res.Hits) != 1 || res.Hits[0].Note.Name != "budget-rules" {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	_ = st
}

// Смесь двух слоев 1:1 хуже одного вектора (36/40 против 39/40, ADR-0008):
// когда вектор нашел, текст в выдачу не подмешивается.
func TestFind_vectorAnswerIsNotMixedWithText(t *testing.T) {
	emb := &fakeEmbedder{}
	_, svc := newFind(t, finNote(), docNote())
	svc = svc.WithEmbedder(emb, "bge-m3")
	_, _ = svc.BuildIndex()
	// «деньги» есть в тексте budget-rules, «врач» по смыслу тянет doctor; текст и
	// вектор дали бы разные списки, а в авто-режиме обязан остаться вектор.
	const q = "деньги врач"
	auto, err := svc.Find(q, memory.FindOptions{})
	if err != nil {
		t.Fatal(err)
	}
	vec, _ := svc.Find(q, memory.FindOptions{Mode: memory.ModeVector})
	if auto.Via != "vector" || strings.Join(names(auto.Hits), ",") != strings.Join(names(vec.Hits), ",") || len(auto.Hits) == 0 {
		t.Fatalf("auto=%+v vector=%+v", auto, vec)
	}
	txt, _ := svc.Find(q, memory.FindOptions{Mode: memory.ModeText})
	if strings.Join(names(txt.Hits), ",") == strings.Join(names(auto.Hits), ",") {
		t.Fatalf("запрос не различает слои: текст дал то же %v", names(txt.Hits))
	}
}

// Точный идентификатор вектор не видит, его находит текст — запасной слой.
func TestFind_textFallbackForExactIdentifier(t *testing.T) {
	emb := &fakeEmbedder{}
	_, svc := newFind(t, finNote(), docNote())
	svc = svc.WithEmbedder(emb, "bge-m3")
	_, _ = svc.BuildIndex()
	res, err := svc.Find("PROD-0079", memory.FindOptions{})
	if err != nil || res.Via != "text" || len(res.Hits) != 1 || res.Hits[0].Note.Name != "doctor" {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if !strings.Contains(res.Notice, "ниже порога") {
		t.Errorf("переход на текст должен называться: %q", res.Notice)
	}
}

// Эмбеддер упал: ответ по тексту и причина вслух, а не пустота.
func TestFind_embedderDownFallsBackToTextAndSaysWhy(t *testing.T) {
	emb := &fakeEmbedder{}
	_, svc := newFind(t, finNote(), docNote())
	svc = svc.WithEmbedder(emb, "bge-m3")
	_, _ = svc.BuildIndex()
	emb.down = errors.New("connection refused")
	res, err := svc.Find("бюджет", memory.FindOptions{})
	if err != nil || res.Via != "text" || len(res.Hits) != 1 || !strings.Contains(res.Notice, "connection refused") {
		t.Fatalf("res=%+v err=%v", res, err)
	}
}

func TestFind_vectorModeNeedsTheLayer(t *testing.T) {
	_, svc := newFind(t, finNote())
	if _, err := svc.Find("бюджет", memory.FindOptions{Mode: memory.ModeVector}); !errors.Is(err, search.ErrNoSemanticLayer) {
		t.Fatalf("без эмбеддера err = %v, want ErrNoSemanticLayer", err)
	}
	svc = svc.WithEmbedder(&fakeEmbedder{}, "bge-m3") // индекс не снят
	if _, err := svc.Find("бюджет", memory.FindOptions{Mode: memory.ModeVector}); !errors.Is(err, search.ErrNoSemanticLayer) {
		t.Fatalf("без индекса err = %v, want ErrNoSemanticLayer", err)
	}
}

func TestFind_limitAndOneEntryPerNote(t *testing.T) {
	var many []memory.NoteText
	for _, n := range []string{"a1", "a2", "a3", "a4", "a5", "a6", "a7"} {
		many = append(many, memory.NoteText{
			Note: domain.ColdNote{File: n + ".md", Name: n, Topic: "финансы", Description: "бюджет"},
			Body: "бюджет бюджет бюджет",
		})
	}
	_, svc := newFind(t, many...)
	res, _ := svc.Find("бюджет", memory.FindOptions{})
	if len(res.Hits) != 5 {
		t.Errorf("по умолчанию в пятерку, got %d", len(res.Hits))
	}
	res, _ = svc.Find("бюджет", memory.FindOptions{Limit: 2})
	seen := map[string]bool{}
	for _, h := range res.Hits {
		if seen[h.Note.Name] {
			t.Errorf("запись %s дважды", h.Note.Name)
		}
		seen[h.Note.Name] = true
	}
	if len(res.Hits) != 2 {
		t.Errorf("Limit 2, got %d", len(res.Hits))
	}
}

// Записи без вектора вектор не увидит: выдача говорит, сколько их.
func TestFind_noticeAboutNotesWithoutVectors(t *testing.T) {
	emb := &fakeEmbedder{}
	st, svc := newFind(t, finNote())
	svc = svc.WithEmbedder(emb, "bge-m3")
	_, _ = svc.BuildIndex()
	st.texts = append(st.texts, docNote()) // добавлена после снятия индекса
	res, _ := svc.Find("сколько денег уходит", memory.FindOptions{})
	if !strings.Contains(res.Notice, "1 запис") || !strings.Contains(res.Notice, "memory index") {
		t.Errorf("Notice = %q", res.Notice)
	}
}

func TestFindVectorState823(t *testing.T) {
	st, svc := newFind(t, finNote())
	svc = svc.WithEmbedder(&fakeEmbedder{}, "bge-m3")
	if _, err := svc.BuildIndex(); err != nil {
		t.Fatal(err)
	}
	st.texts[0].Note.Digest = "new-digest"
	st.texts = append(st.texts, docNote())

	res, err := svc.Find("сколько денег уходит", memory.FindOptions{Mode: memory.ModeVector})
	if err != nil || res.Via != "vector" || strings.Join(names(res.Hits), ",") != "budget-rules" {
		t.Fatalf("устаревший вектор должен остаться доступен: res=%+v err=%v", res, err)
	}
	if res.Status.MissingVectors != 1 || res.Status.StaleVectors != 1 || !res.Hits[0].StaleVector {
		t.Errorf("состояние векторов не передано в результат: %+v", res)
	}
	for _, want := range []string{"1 запись без вектора", "1 запись с устаревшим вектором"} {
		if !strings.Contains(res.Notice, want) {
			t.Errorf("Notice = %q, want %q", res.Notice, want)
		}
	}
}

func TestFindFallbackStatus823(t *testing.T) {
	for _, tt := range []struct {
		name, model, query, reason string
		mode                       memory.FindMode
		embedderDown, empty        bool
	}{
		{name: "no index", query: "бюджет", reason: "no_index"},
		{name: "model mismatch", model: "other", query: "бюджет", reason: "model_mismatch"},
		{name: "embedder failure", model: "bge-m3", query: "бюджет", reason: "embedder_failure", embedderDown: true},
		{name: "threshold", model: "bge-m3", query: "PROD-0079", reason: "threshold"},
		{name: "empty fallback", model: "bge-m3", query: "галактика", reason: "threshold", empty: true},
		{name: "explicit text", query: "бюджет", mode: memory.ModeText},
		{name: "explicit vector empty", model: "bge-m3", query: "галактика", mode: memory.ModeVector, empty: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, svc := newFind(t, finNote(), docNote())
			embed := &fakeEmbedder{}
			if tt.model != "" {
				if _, err := svc.WithEmbedder(embed, tt.model).BuildIndex(); err != nil {
					t.Fatal(err)
				}
			}
			if tt.embedderDown {
				embed.down = errors.New("synthetic provider failure")
			}
			res, err := svc.WithEmbedder(embed, "bge-m3").Find(tt.query, memory.FindOptions{Mode: tt.mode})
			if err != nil || (len(res.Hits) == 0) != tt.empty {
				t.Fatalf("res=%+v, err=%v", res, err)
			}
			if string(res.Status.FallbackReason) != tt.reason || res.Status.Empty != tt.empty {
				t.Errorf("status = %+v, want reason %q, empty %v", res.Status, tt.reason, tt.empty)
			}
		})
	}
}

func TestFindReportsVectorDimensionMismatch(t *testing.T) {
	_, svc := newFind(t, finNote())
	indexEmbed := scriptedEmbedder{byText: map[string]search.Vector{"budget-rules": {1, 0}}}
	if _, err := svc.WithEmbedder(indexEmbed, "same-model").BuildIndex(); err != nil {
		t.Fatal(err)
	}
	queryEmbed := scriptedEmbedder{byText: map[string]search.Vector{"бюджет": {1, 0, 0}}}
	got, err := svc.WithEmbedder(queryEmbed, "same-model").Find("бюджет", memory.FindOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if got.Via != "text" || len(got.Hits) != 1 || got.Status.FallbackReason != memory.FallbackModelMismatch {
		t.Fatalf("index dims=2, query dims=3: got via=%s, status=%+v, hits=%d", got.Via, got.Status, len(got.Hits))
	}
	if _, err := svc.WithEmbedder(queryEmbed, "same-model").Find("бюджет", memory.FindOptions{Mode: memory.ModeVector}); !errors.Is(err, search.ErrNoSemanticLayer) {
		t.Fatalf("forced vector mode returned %v, want ErrNoSemanticLayer", err)
	}
}

func TestBuildIndex_reusesUnchangedAndEmbedsChanged(t *testing.T) {
	emb := &fakeEmbedder{}
	st, svc := newFind(t, finNote(), docNote())
	svc = svc.WithEmbedder(emb, "bge-m3")
	rep, err := svc.BuildIndex()
	if err != nil || rep.Embedded != 2 || rep.Reused != 0 {
		t.Fatalf("первый раз: %+v %v", rep, err)
	}
	emb.calls = 0
	rep, err = svc.BuildIndex()
	if err != nil || rep.Embedded != 0 || rep.Reused != 2 || emb.calls != 0 {
		t.Fatalf("без изменений: %+v calls=%d %v", rep, emb.calls, err)
	}
	st.texts[0].Note.Digest = "d-fin-2" // текст записи изменился
	rep, _ = svc.BuildIndex()
	if rep.Embedded != 1 || rep.Reused != 1 {
		t.Errorf("изменилась одна запись: %+v", rep)
	}
}

// Другая модель дает несравнимые векторы: старые переиспользовать нельзя.
func TestBuildIndex_otherModelRebuildsEverything(t *testing.T) {
	emb := &fakeEmbedder{}
	_, svc := newFind(t, finNote(), docNote())
	_, _ = svc.WithEmbedder(emb, "bge-m3").BuildIndex()
	rep, _ := svc.WithEmbedder(emb, "nomic").BuildIndex()
	if rep.Embedded != 2 || rep.Reused != 0 {
		t.Errorf("rep = %+v", rep)
	}
}

func TestBuildIndex_partialFailureIsCountedAndAllFailureIsAnError(t *testing.T) {
	emb := &fakeEmbedder{failOn: "врач"}
	st, svc := newFind(t, finNote(), docNote())
	svc = svc.WithEmbedder(emb, "bge-m3")
	rep, err := svc.BuildIndex()
	if err != nil || rep.Embedded != 1 || rep.Failed != 1 || len(st.vectors.Entries) != 1 {
		t.Fatalf("rep=%+v err=%v entries=%d", rep, err, len(st.vectors.Entries))
	}
	emb.down = errors.New("down")
	st.vectors = memory.VectorIndex{}
	st.hasVectors = false
	if _, err := svc.BuildIndex(); err == nil {
		t.Error("ни одного вектора — это ошибка, а не пустой индекс")
	}
	if _, err := memory.New(st, memory.Limits{}).BuildIndex(); !errors.Is(err, search.ErrNoSemanticLayer) {
		t.Errorf("без эмбеддера err = %v, want ErrNoSemanticLayer", err)
	}
}

func TestCheck_reportsStaleVectors(t *testing.T) {
	emb := &fakeEmbedder{}
	st, svc := newFind(t, finNote())
	st.snap = memory.Snapshot{
		Hot:   domain.TopicsStart + "\n- финансы\n" + domain.TopicsEnd,
		Notes: []domain.ColdNote{finNote().Note},
		Index: []domain.IndexEntry{{File: "budget-rules.md", Hook: "бюджет"}},
	}
	svc = svc.WithEmbedder(emb, "bge-m3")
	_, _ = svc.BuildIndex()
	if ps, _ := svc.Check(); len(ps) != 0 {
		t.Fatalf("свежий индекс: %v", ps)
	}
	st.snap.Notes[0].Digest = "d-fin-changed"
	ps, _ := svc.Check()
	if len(ps) != 1 || ps[0].Kind != domain.ProblemStaleVectors {
		t.Errorf("ps = %v", ps)
	}
}

// scriptedEmbedder отдает заранее заданные векторы по подстроке текста.
type scriptedEmbedder struct{ byText map[string]search.Vector }

func (e scriptedEmbedder) Embed(text string) (search.Vector, error) {
	for k, v := range e.byText {
		if strings.Contains(text, k) {
			return v, nil
		}
	}
	return search.Vector{0, 0, 1}, nil
}

// Живой замер bge-m3 (09.11): верные ответы 0.46-0.63, чужие запросы до 0.32.
// Порог по умолчанию обязан пропускать первое и не пропускать второе.
func TestFind_defaultThresholdFitsBgeM3Scores(t *testing.T) {
	emb := scriptedEmbedder{byText: map[string]search.Vector{
		"budget-rules": {0.46, 0.8879, 0}, // косинус с запросом {1,0,0} = 0.46
		"doctor":       {0.30, 0.9539, 0}, // 0.30
		"запрос":       {1, 0, 0},
	}}
	_, svc := newFind(t, finNote(), docNote())
	svc = svc.WithEmbedder(emb, "bge-m3")
	if _, err := svc.BuildIndex(); err != nil {
		t.Fatal(err)
	}
	res, err := svc.Find("запрос", memory.FindOptions{})
	if err != nil || res.Via != "vector" || strings.Join(names(res.Hits), ",") != "budget-rules" {
		t.Fatalf("res=%+v err=%v", res, err)
	}
}

// Индекс, где все векторы переиспользованы, все равно знает свою размерность.
func TestBuildIndex_dimsSurviveFullReuse(t *testing.T) {
	emb := &fakeEmbedder{}
	st, svc := newFind(t, finNote(), docNote())
	svc = svc.WithEmbedder(emb, "bge-m3")
	_, _ = svc.BuildIndex()
	if _, err := svc.BuildIndex(); err != nil {
		t.Fatal(err)
	}
	if st.vectors.Dims != 3 {
		t.Errorf("Dims = %d, want 3", st.vectors.Dims)
	}
}

// Сбой эмбеддера на изменившейся записи не выбрасывает ее прежний вектор: он
// отстал (check назовет stale-vectors), но запись из векторного поиска не пропала.
func TestBuildIndex_failureKeepsThePreviousVector(t *testing.T) {
	emb := &fakeEmbedder{}
	st, svc := newFind(t, finNote(), docNote())
	svc = svc.WithEmbedder(emb, "bge-m3")
	_, _ = svc.BuildIndex()
	st.texts[1].Note.Digest = "d-doc-2"
	emb.failOn = "врач"
	rep, err := svc.BuildIndex()
	if err != nil || rep.Failed != 1 || len(st.vectors.Entries) != 2 || st.vectors.Entries["doctor"].Digest != "d-doc" {
		t.Fatalf("rep=%+v err=%v entries=%v", rep, err, st.vectors.Entries)
	}
}

// Пересборка индекса остается в журнале решений, но осмотром не считается.
func TestBuildIndex_isLoggedAsUpkeep(t *testing.T) {
	st, svc := newFind(t, finNote(), docNote())
	svc = svc.WithEmbedder(&fakeEmbedder{}, "bge-m3")
	if _, err := svc.BuildIndex(); err != nil {
		t.Fatal(err)
	}
	if len(st.decisions) != 1 || !strings.HasSuffix(st.decisions[0], " "+domain.DecisionTextIndex) {
		t.Fatalf("decisions = %q", st.decisions)
	}
	if d, ok := domain.ParseDecision(st.decisions[0]); !ok || d.Kind != domain.DecisionIndex || d.Kind.IsJudgment() {
		t.Fatalf("parsed = %+v ok=%v", d, ok)
	}
}
