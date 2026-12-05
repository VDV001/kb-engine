package chat_test

import (
	"context"
	"encoding/json/v2"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/daniil/kb-engine/internal/domain"
	"github.com/daniil/kb-engine/internal/usecase/chat"
)

// scriptModel answers with the replies in order and remembers each request.
type scriptModel struct {
	replies []chat.ModelReply
	asked   [][]chat.ModelMessage
	tools   [][]chat.Tool
}

func (m *scriptModel) Complete(_ context.Context, msgs []chat.ModelMessage, tools []chat.Tool) (chat.ModelReply, error) {
	m.asked = append(m.asked, append([]chat.ModelMessage(nil), msgs...))
	m.tools = append(m.tools, tools)
	if len(m.replies) == 0 {
		return chat.ModelReply{Content: "конец"}, nil
	}
	r := m.replies[0]
	m.replies = m.replies[1:]
	return r, nil
}

type fakeReader struct {
	docs map[string]chat.Doc
	read []string
}

func (f *fakeReader) Read(_ context.Context, ref string) (chat.Doc, error) {
	f.read = append(f.read, ref)
	d, ok := f.docs[ref]
	if !ok {
		return chat.Doc{}, errors.New("нет такого документа")
	}
	return d, nil
}

func call(id, name, args string) chat.ModelReply {
	return chat.ModelReply{ToolCalls: []chat.ToolCall{{ID: id, Name: name, Arguments: args}}}
}

// Режим «модель ищет» (сильные модели): модель сама зовет поиск и чтение,
// окно исполняет и возвращает результат; документы чата — прочитанные.
func TestToolsMode(t *testing.T) {
	s := &fakeSearch{docs: docs}
	r := &fakeReader{docs: map[string]chat.Doc{"kb:12": docs[0]}}
	m := &scriptModel{replies: []chat.ModelReply{
		call("c1", "search", `{"q":"срок поставки"}`),
		call("c2", "read", `{"ref":"kb:12"}`),
		{Content: "Срок — 30 дней (Договор поставки)."},
	}}
	turn, err := chat.NewService(s, m, chat.WithReader(r)).Answer(context.Background(), nil, "какой срок?", chat.ModeTools)
	if err != nil {
		t.Fatal(err)
	}
	if turn.Answer != "Срок — 30 дней (Договор поставки)." || len(turn.Docs) != 1 || turn.Docs[0].Ref != "kb:12" {
		t.Fatalf("turn = %+v", turn)
	}
	if len(s.queries) != 1 || s.queries[0] != "срок поставки" || len(r.read) != 1 {
		t.Fatalf("search %v, read %v", s.queries, r.read)
	}
	// Результат поиска вернулся модели сообщением инструмента с тем же id и
	// называет ref, по которому читать.
	last := m.asked[1][len(m.asked[1])-1]
	if last.Role != chat.RoleTool || last.ToolCallID != "c1" || !strings.Contains(last.Content, "kb:12") {
		t.Fatalf("результат поиска = %+v", last)
	}
	if len(m.tools[0]) != 2 {
		t.Fatalf("модели предложено %d инструментов, ждали search и read", len(m.tools[0]))
	}
}

// Ошибка инструмента — не конец хода: модель узнает о ней и отвечает дальше.
// Неизвестный инструмент и битые аргументы — тоже ответ модели, а не паника.
func TestToolsMode_ToolErrorsGoBackToModel(t *testing.T) {
	m := &scriptModel{replies: []chat.ModelReply{
		call("c1", "read", `{"ref":"kb:404"}`),
		call("c2", "delete_all", `{}`),
		call("c3", "search", `не json`),
		{Content: "Не нашел."},
	}}
	turn, err := chat.NewService(&fakeSearch{}, m, chat.WithReader(&fakeReader{})).Answer(context.Background(), nil, "q", chat.ModeTools)
	if err != nil || turn.Answer != "Не нашел." {
		t.Fatalf("turn = %+v, %v", turn, err)
	}
	for i, want := range []string{"нет такого документа", "неизвестный инструмент", "аргументы"} {
		got := m.asked[i+1][len(m.asked[i+1])-1].Content
		if !strings.Contains(got, want) {
			t.Errorf("шаг %d: модели вернулось %q, ждали %q", i+1, got, want)
		}
	}
}

// Предел шагов: модель, что зовет инструменты без конца, получает последний
// запрос без инструментов и обязана ответить.
func TestToolsMode_StepLimit(t *testing.T) {
	var replies []chat.ModelReply
	for range chat.MaxSteps + 3 {
		replies = append(replies, call("c", "search", `{"q":"x"}`))
	}
	m := &scriptModel{replies: replies}
	_, _ = chat.NewService(&fakeSearch{docs: docs}, m, chat.WithReader(&fakeReader{})).Answer(context.Background(), nil, "q", chat.ModeTools)
	if len(m.asked) != chat.MaxSteps+1 {
		t.Fatalf("запросов к модели %d, ждали %d", len(m.asked), chat.MaxSteps+1)
	}
	if m.tools[len(m.tools)-1] != nil {
		t.Fatal("последний запрос предлагает инструменты — модель могла бы не ответить")
	}
}

// Последний шаг говорит модели словами, что шаги кончились; пустой ответ после
// него — своя ошибка, а не «empty answer» (живая проверка 12.11: модель на
// последнем шаге снова звала инструмент и молчала).
func TestToolsMode_StepLimitAsksToAnswerAndNamesTheEmptyEnd(t *testing.T) {
	var replies []chat.ModelReply
	for range chat.MaxSteps + 1 {
		replies = append(replies, call("c", "search", `{"q":"x"}`))
	}
	m := &scriptModel{replies: replies}
	_, err := chat.NewService(&fakeSearch{docs: docs}, m, chat.WithReader(&fakeReader{})).Answer(context.Background(), nil, "q", chat.ModeTools)
	if !errors.Is(err, chat.ErrOutOfSteps) || !errors.Is(err, chat.ErrModel) {
		t.Fatalf("ошибка = %v, ждали ErrOutOfSteps", err)
	}
	last := m.asked[len(m.asked)-1]
	if msg := last[len(last)-1]; msg.Role != chat.RoleUser || !strings.Contains(msg.Content, "ответь сейчас") {
		t.Errorf("последний запрос не просит ответить: %+v", msg)
	}
}

// Без чтения документов модель могла отвечать по поиску: документы чата —
// найденные поиском, без повторов.
func TestToolsMode_DocsFromSearchWhenNothingRead(t *testing.T) {
	m := &scriptModel{replies: []chat.ModelReply{
		call("c1", "search", `{"q":"a"}`), call("c2", "search", `{"q":"b"}`), {Content: "ok"},
	}}
	turn, err := chat.NewService(&fakeSearch{docs: docs}, m, chat.WithReader(&fakeReader{})).Answer(context.Background(), nil, "q", chat.ModeTools)
	if err != nil || len(turn.Docs) != 2 {
		t.Fatalf("turn = %+v, %v", turn, err)
	}
}

// Режим «модель ищет» без читателя документов — ошибка настройки, а не тихий
// переход на другой режим.
func TestToolsMode_NeedsReader(t *testing.T) {
	_, err := chat.NewService(&fakeSearch{}, &scriptModel{}).Answer(context.Background(), nil, "q", chat.ModeTools)
	if !errors.Is(err, chat.ErrNoReader) {
		t.Fatalf("err = %v", err)
	}
}

// Инструмент «запомнить» (#479): в режиме «модель ищет» модель сама
// предлагает устойчивый факт о человеке; окно кладет его на одобрение.
// Без Remember (портрет не ведется) инструмента нет вовсе.
func TestToolsMode_Remember(t *testing.T) {
	r := &fakeReader{docs: map[string]chat.Doc{}}
	m := &scriptModel{replies: []chat.ModelReply{
		call("c1", "remember", `{"section":"prefs","text":"Отвечать коротко"}`),
		{Content: "Хорошо, буду коротко."},
	}}
	var got []string
	req := chat.Request{Question: "отвечай коротко, всегда", Mode: chat.ModeTools,
		Remember: func(_ context.Context, section, text string) error { got = append(got, section+"|"+text); return nil }}
	turn, err := chat.NewService(&fakeSearch{}, m, chat.WithReader(r)).Respond(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if turn.Answer != "Хорошо, буду коротко." || len(got) != 1 || got[0] != "prefs|Отвечать коротко" {
		t.Fatalf("turn %+v, remembered %v", turn, got)
	}
	if res := m.asked[1][len(m.asked[1])-1].Content; !strings.Contains(res, "одобр") {
		t.Fatalf("модели о предложении: %q", res)
	}
	i := slices.IndexFunc(m.tools[0], func(x chat.Tool) bool { return x.Name == "remember" })
	if i < 0 {
		t.Fatal("remember не предложен модели")
	}
	var schema struct {
		Type       string `json:"type"`
		Properties struct {
			Section struct {
				Type string   `json:"type"`
				Enum []string `json:"enum"`
			} `json:"section"`
			Text struct {
				Type        string `json:"type"`
				Description string `json:"description"`
			} `json:"text"`
		} `json:"properties"`
		Required []string `json:"required"`
	}
	if err := json.Unmarshal(m.tools[0][i].Parameters, &schema); err != nil {
		t.Fatalf("schema remember: %v", err)
	}
	if schema.Type != "object" || schema.Properties.Section.Type != "string" ||
		schema.Properties.Text.Type != "string" || schema.Properties.Text.Description == "" ||
		!slices.Equal(schema.Required, []string{"section", "text"}) {
		t.Fatalf("unexpected remember schema: %+v", schema)
	}
	var wantSections []string
	for _, section := range domain.FactSections() {
		wantSections = append(wantSections, string(section))
	}
	if !slices.Equal(schema.Properties.Section.Enum, wantSections) {
		t.Fatalf("remember sections = %v, want %v", schema.Properties.Section.Enum, wantSections)
	}
	m2 := &scriptModel{replies: []chat.ModelReply{{Content: "ок"}}}
	req.Remember = nil
	if _, err := chat.NewService(&fakeSearch{}, m2, chat.WithReader(r)).Respond(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(m2.tools[0], func(x chat.Tool) bool { return x.Name == "remember" }) {
		t.Fatal("remember предложен без портрета")
	}
}

// fakeExtra — инструменты модуля окна («Маркеты»): свои описания и ответы.
type fakeExtra struct {
	ran   []string
	reply string
}

func (f *fakeExtra) Prompt() string {
	return "\nМагазин продавца — инструменты shop_*."
}
func (f *fakeExtra) Tools() []chat.Tool {
	return []chat.Tool{{Name: "shop_summary", Description: "сводка магазина", Parameters: []byte(`{"type":"object","properties":{}}`)}}
}
func (f *fakeExtra) Describe(name string, _ []byte) (chat.Use, bool) {
	if name != "shop_summary" {
		return chat.Use{}, false
	}
	return chat.Use{Kind: chat.UseConnection, ID: "ozon-1", Name: "Ozon «Пример»", What: "сводка магазина"}, true
}
func (f *fakeExtra) Exec(_ context.Context, name string, args []byte) (string, bool) {
	if name != "shop_summary" {
		return "", false
	}
	f.ran = append(f.ran, string(args))
	if f.reply != "" {
		return f.reply, true
	}
	return "заказано 10 шт", true
}

func TestToolsModeFailedConnectionIsNotAUsedSource(t *testing.T) {
	m := &scriptModel{replies: []chat.ModelReply{call("c1", "shop_summary", `{}`), {Content: "Данные недоступны."}}}
	var steps []chat.Use
	turn, err := chat.NewService(&fakeSearch{}, m, chat.WithReader(&fakeReader{})).Respond(t.Context(),
		chat.Request{Question: "как магазин?", Mode: chat.ModeTools,
			Extras: []chat.Extra{&fakeExtra{reply: "ошибка: кабинет не ответил"}},
			Step:   func(u chat.Use) { steps = append(steps, u) }})
	if err != nil || len(steps) != 1 || len(turn.Uses) != 0 {
		t.Fatalf("steps = %+v, uses = %+v, err = %v", steps, turn.Uses, err)
	}
}

// Инструменты модуля (#580): модель видит их рядом с поиском, окно исполняет
// их модулем; без модуля их нет.
func TestToolsMode_Extra(t *testing.T) {
	r := &fakeReader{docs: map[string]chat.Doc{}}
	m := &scriptModel{replies: []chat.ModelReply{call("c1", "shop_summary", `{}`), {Content: "Заказано 10 шт."}}}
	x := &fakeExtra{}
	turn, err := chat.NewService(&fakeSearch{}, m, chat.WithReader(r)).Respond(context.Background(),
		chat.Request{Question: "как магазин?", Mode: chat.ModeTools, Extras: []chat.Extra{x}})
	if err != nil {
		t.Fatal(err)
	}
	if turn.Answer != "Заказано 10 шт." || len(x.ran) != 1 || x.ran[0] != "{}" {
		t.Fatalf("turn %+v, ran %v", turn, x.ran)
	}
	if res := m.asked[1][len(m.asked[1])-1].Content; res != "заказано 10 шт" {
		t.Errorf("tool result to the model = %q", res)
	}
	if !strings.Contains(m.asked[0][0].Content, "инструменты shop_*") {
		t.Error("the module's rule is not in the system prompt")
	}
	if !slices.ContainsFunc(m.tools[0], func(x chat.Tool) bool { return x.Name == "shop_summary" }) {
		t.Error("shop_summary not offered")
	}
}

// Инструмент без обязательных полей модель зовет с пустыми аргументами:
// через шлюз Haiku прислал "" к shop_money, и чат ответил «аргументы не
// разобраны» вместо денег магазина (живой чат 14.11). Пусто — это «{}».
func TestToolsMode_EmptyArgumentsAreNoArguments(t *testing.T) {
	for _, args := range []string{"", "  ", "\n"} {
		r := &fakeReader{docs: map[string]chat.Doc{}}
		m := &scriptModel{replies: []chat.ModelReply{call("c1", "shop_summary", args), {Content: "Заказано 10 шт."}}}
		x := &fakeExtra{}
		if _, err := chat.NewService(&fakeSearch{}, m, chat.WithReader(r)).Respond(context.Background(),
			chat.Request{Question: "как магазин?", Mode: chat.ModeTools, Extras: []chat.Extra{x}}); err != nil {
			t.Fatal(err)
		}
		if res := m.asked[1][len(m.asked[1])-1].Content; res != "заказано 10 шт" || len(x.ran) != 1 {
			t.Errorf("args %q: tool result %q, ran %v", args, res, x.ran)
		}
	}
}

// Человек видит, куда ходит ход: каждый вызов — шаг со словами, где и что
// (живой отзыв 14.11: «не видно, что он подтянул подключения»). Ход помнит,
// откуда ответ, без повторов: документы, подключение.
func TestToolsMode_StepsNameWhereTheTurnGoes(t *testing.T) {
	r := &fakeReader{docs: map[string]chat.Doc{"kb:12": docs[0]}}
	m := &scriptModel{replies: []chat.ModelReply{
		call("c1", "search", `{"q":"срок поставки"}`),
		call("c2", "read", `{"ref":"kb:12"}`),
		call("c3", "shop_summary", `{}`),
		call("c4", "shop_summary", `{}`),
		{Content: "Ответ."},
	}}
	var steps []chat.Use
	turn, err := chat.NewService(&fakeSearch{docs: docs}, m, chat.WithReader(r)).Respond(context.Background(),
		chat.Request{Question: "как магазин?", Mode: chat.ModeTools, Extras: []chat.Extra{&fakeExtra{}},
			Step: func(u chat.Use) { steps = append(steps, u) }})
	if err != nil {
		t.Fatal(err)
	}
	want := []chat.Use{
		{Kind: chat.UseDocs, What: "ищет «срок поставки»"},
		{Kind: chat.UseDocs, What: "читает kb:12"},
		{Kind: chat.UseConnection, ID: "ozon-1", Name: "Ozon «Пример»", What: "сводка магазина"},
		{Kind: chat.UseConnection, ID: "ozon-1", Name: "Ozon «Пример»", What: "сводка магазина"},
	}
	if !slices.Equal(steps, want) {
		t.Errorf("steps\n got %+v\nwant %+v", steps, want)
	}
	wantUses := []chat.Use{
		{Kind: chat.UseDocs, What: "ищет «срок поставки»"},
		{Kind: chat.UseDocs, What: "читает kb:12"},
		{Kind: chat.UseConnection, ID: "ozon-1", Name: "Ozon «Пример»", What: "сводка магазина"},
	}
	if !slices.Equal(turn.Uses, wantUses) {
		t.Errorf("uses\n got %+v\nwant %+v", turn.Uses, wantUses)
	}
}

// Модель называет, откуда цифры, и не выдумывает источник, которого у нее нет
// (отзыв 14.11: человек должен понимать, где чат брал данные).
func TestToolsMode_PromptAsksToNameWhereFrom(t *testing.T) {
	m := &scriptModel{replies: []chat.ModelReply{{Content: "ответ"}}}
	if _, err := chat.NewService(&fakeSearch{}, m, chat.WithReader(&fakeReader{})).Answer(context.Background(), nil, "?", chat.ModeTools); err != nil {
		t.Fatal(err)
	}
	p := strings.ToLower(m.asked[0][0].Content)
	// Ссылки из вопроса окно прочло само — модель не должна говорить, что их не
	// открывала (живая проверка 14.11); а ту, что не открылась, не выдумывает (ревью 14.11).
	for _, want := range []string{"откуда", "подключени", "интернет", "ссылок из вопроса", "не открылась"} {
		if !strings.Contains(p, want) {
			t.Errorf("system prompt lacks %q:\n%s", want, p)
		}
	}
}
