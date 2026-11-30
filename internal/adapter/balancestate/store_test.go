package balancestate_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/balancestate"
)

// Момент подтверждения переживает запись и чтение. Ради этого файл и заведен:
// лист «Счета» хранит день, а внутри дня решает момент.
func TestRecordThenLoad(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".balance-state.json")
	at := time.Date(2026, 8, 10, 12, 0, 0, 0, time.FixedZone("книга", 5*60*60))

	if err := balancestate.Record(path, "Сбербанк", at); err != nil {
		t.Fatalf("Record: %v", err)
	}

	got, err := balancestate.Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	moment, known := got.At("Сбербанк")
	if !known {
		t.Fatal("момент не прочитался")
	}
	if !moment.Equal(at) {
		t.Errorf("момент = %s, ожидался %s", moment, at)
	}
}

// Файла нет — это не сбой. У книги, которую ни разу не подтверждали через
// движок, состояния нет, и расчет обязан продолжить работать по прежнему
// правилу, а не отказать целиком.
func TestLoadMissingFileIsEmptyNotAnError(t *testing.T) {
	got, err := balancestate.Load(filepath.Join(t.TempDir(), "нет-такого.json"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(got) != 0 {
		t.Errorf("прочитано %d записей, ожидалось 0", len(got))
	}
}

// Битый файл — это уже сбой, и молчать о нем нельзя: расчет вернется к прежнему
// правилу и завысит остаток, а человек будет думать, что смотрит на точное
// число. Пустой ответ и испорченный файл — разные ответы.
func TestLoadReportsABrokenFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".balance-state.json")
	if err := os.WriteFile(path, []byte("{не json"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	if _, err := balancestate.Load(path); err == nil {
		t.Error("испорченный файл прочитался без ошибки")
	}
}

// Подтверждение одного счета не стирает то, что известно про остальные.
func TestRecordKeepsTheOtherAccounts(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".balance-state.json")
	first := time.Date(2026, 8, 4, 14, 18, 0, 0, time.UTC)
	second := time.Date(2026, 8, 10, 12, 0, 0, 0, time.UTC)

	if err := balancestate.Record(path, "Альфа-Банк", first); err != nil {
		t.Fatalf("Record: %v", err)
	}
	if err := balancestate.Record(path, "Сбербанк", second); err != nil {
		t.Fatalf("Record: %v", err)
	}

	got, err := balancestate.Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if moment, known := got.At("Альфа-Банк"); !known || !moment.Equal(first) {
		t.Errorf("Альфа-Банк = %s (известен=%v), ожидался %s", moment, known, first)
	}
	if moment, known := got.At("Сбербанк"); !known || !moment.Equal(second) {
		t.Errorf("Сбербанк = %s (известен=%v), ожидался %s", moment, known, second)
	}
}

// Повторное подтверждение того же счета заменяет момент, а не добавляет второй.
// Иначе расчет однажды сравнил бы трату с давно устаревшим подтверждением.
func TestRecordReplacesTheMomentOfTheSameAccount(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".balance-state.json")
	older := time.Date(2026, 8, 10, 12, 0, 0, 0, time.UTC)
	newer := time.Date(2026, 8, 10, 18, 30, 0, 0, time.UTC)

	for _, at := range []time.Time{older, newer} {
		if err := balancestate.Record(path, "Сбербанк", at); err != nil {
			t.Fatalf("Record: %v", err)
		}
	}

	got, err := balancestate.Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(got) != 1 {
		t.Errorf("записей %d, ожидалась 1", len(got))
	}
	if moment, _ := got.At("Сбербанк"); !moment.Equal(newer) {
		t.Errorf("момент = %s, ожидался последний %s", moment, newer)
	}
}

// Написание счета решает домен и здесь: «долг→кузнецов», записанный терминалом,
// и «Долг → Кузнецов» с листа «Счета» — один счет, иначе у него окажется две
// записи и расчет возьмет ту, что попалась.
func TestRecordMatchesTheAccountTheWayTheDomainDoes(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".balance-state.json")
	older := time.Date(2026, 8, 4, 12, 0, 0, 0, time.UTC)
	newer := time.Date(2026, 8, 10, 12, 0, 0, 0, time.UTC)

	if err := balancestate.Record(path, "Долг → Кузнецов", older); err != nil {
		t.Fatalf("Record: %v", err)
	}
	if err := balancestate.Record(path, "долг→кузнецов", newer); err != nil {
		t.Fatalf("Record: %v", err)
	}

	got, err := balancestate.Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("записей %d, ожидалась 1 — это один и тот же счет", len(got))
	}
	if moment, _ := got.At("Долг → Кузнецов"); !moment.Equal(newer) {
		t.Errorf("момент = %s, ожидался %s", moment, newer)
	}
}

// Состояние лежит рядом с книгой, потому что подтверждают остаток счета, а
// счета живут в книге. Команда `fin balance` другого пути и не знает: у нее
// есть --from и нет --ledger.
func TestPathNextToTheWorkbook(t *testing.T) {
	got := balancestate.PathNextTo(filepath.Join("/дом", "finances", "Учет_финансов.xlsx"))
	want := filepath.Join("/дом", "finances", ".balance-state.json")
	if got != want {
		t.Errorf("путь = %s, ожидался %s", got, want)
	}
}

// Переименованный счет без своего момента не наследует чужой: момент,
// оставшийся под новым именем от удаленного счета, поменял бы, какие траты
// вычитаются, и никто бы этого не заметил.
func TestRename_withoutAMomentDropsAStaleOneUnderTheNewName(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".balance-state.json")
	if err := balancestate.Record(path, "Наличные", time.Date(2026, 5, 1, 9, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}

	if err := balancestate.Rename(path, "Кошелек", "Наличные"); err != nil {
		t.Fatalf("Rename: %v", err)
	}
	got, err := balancestate.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if at, ok := got.At("Наличные"); ok {
		t.Errorf("переименованный счет унаследовал чужой момент %v", at)
	}
}

// Два написания одного счета в старом файле: переезжает самый поздний момент,
// а не тот, что первым попался в карте.
func TestRename_takesTheLatestOfTwoSpellings(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".balance-state.json")
	body := `{"confirmed": {"Т-Банк": "2026-08-01T10:00:00Z", "т банк": "2026-08-03T10:00:00Z"}}`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	for range 20 {
		if err := balancestate.Rename(path, "Т-Банк", "Т-Банк карта"); err != nil {
			t.Fatalf("Rename: %v", err)
		}
		got, err := balancestate.Load(path)
		if err != nil {
			t.Fatal(err)
		}
		at, _ := got.At("Т-Банк карта")
		if want := time.Date(2026, 8, 3, 10, 0, 0, 0, time.UTC); !at.Equal(want) {
			t.Fatalf("переехал момент %v, ожидался самый поздний %v", at, want)
		}
		// Вернуть исходное состояние для следующего круга.
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// Нечего переносить — файл не появляется и не переписывается.
func TestRename_withNothingToMoveLeavesNoFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".balance-state.json")
	if err := balancestate.Rename(path, "Кошелек", "Наличные"); err != nil {
		t.Fatalf("Rename: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("файл состояния появился без причины: %v", err)
	}
}

func TestRenamePreservesJournalSnapshot(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".balance-state.json")
	at := time.Date(2026, 8, 10, 12, 0, 0, 0, time.UTC)
	if err := balancestate.Record(path, "Банк", at, "sample-id"); err != nil {
		t.Fatal(err)
	}
	if err := balancestate.Record(path, "Другой", at, []string{}...); err != nil {
		t.Fatal(err)
	}
	if err := balancestate.Rename(path, "Банк", "Карта"); err != nil {
		t.Fatal(err)
	}
	got, err := balancestate.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if conf, ok := got.For("Карта"); !ok || len(conf.Seen) != 1 || conf.Seen[0] != "sample-id" {
		t.Fatal("renamed account lost the journal snapshot")
	}
	if conf, ok := got.For("Другой"); !ok || conf.Seen == nil || len(conf.Seen) != 0 {
		t.Fatal("empty journal snapshot turned into a legacy confirmation")
	}
}
