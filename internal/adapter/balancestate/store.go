// Package balancestate stores when each account balance was confirmed, next to
// the workbook that holds the balances themselves.
//
// Лист «Счета» хранит ДЕНЬ подтверждения, и это правильно: колонку читает
// человек, а человеку нужен день. Расчету же дня не хватает — траты того же дня
// делятся на записанные до того, как владелец посмотрел в приложение банка, и
// после, и вычитать нужно только вторые. Момент живет здесь, чтобы книга
// осталась читаемой, а расчет перестал гадать.
package balancestate

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/daniil/kb-engine/internal/domain"
	"github.com/daniil/kb-engine/internal/usecase/finance"
)

// FileName — имя состояния рядом с книгой, по образцу состояния синхронизации.
const FileName = ".balance-state.json"

// PathNextTo returns where the state lives for a given workbook.
//
// Рядом с книгой, а не с журналом: подтверждают остаток счёта, счета живут в
// книге, и запись баланса знает только путь к ней (--ledger у `fin balance`
// нужен одному --rename).
func PathNextTo(workbookPath string) string {
	return filepath.Join(filepath.Dir(workbookPath), FileName)
}

// file is the shape on disk: account names as the sheet spells them, so the
// file stays readable next to the workbook it describes.
type file struct {
	Confirmed map[string]time.Time `json:"confirmed"`
	Seen      map[string][]string  `json:"seen_expenses,omitempty"`
}

// Load reads the confirmation moments.
//
// Отсутствующий файл — пустое состояние, а не сбой: у книги, которую ни разу не
// подтверждали через движок, момента нет, и расчет обязан продолжить работать
// по прежнему правилу. Испорченный файл — наоборот сбой, и молчать о нем
// нельзя: расчет вернулся бы к приблизительному правилу молча, а человек
// смотрел бы на завышенное число как на точное.
func Load(path string) (finance.Confirmations, error) {
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return finance.Confirmations{}, nil
	}
	if err != nil {
		return finance.Confirmations{}, err
	}
	var f file
	if err := json.Unmarshal(raw, &f); err != nil {
		return finance.Confirmations{}, fmt.Errorf("%s: %w", path, err)
	}
	out := make(finance.Confirmations, len(f.Confirmed))
	for name, at := range f.Confirmed {
		out[name] = finance.Confirmation{At: at, Seen: f.Seen[name]}
	}
	return out, nil
}

// Record remembers when this account was confirmed, keeping the other accounts.
//
// Счет ищется правилом домена: «долг→кузнецов» из терминала и «Долг → Кузнецов» с листа
// «Счета» — один счет, и две записи о нем означали бы, что расчет возьмет ту,
// которая попалась первой в карте.
func Record(path, bank string, at time.Time, seen ...string) error {
	f, err := read(path)
	if err != nil {
		return err
	}
	forget(f, bank)
	f.Confirmed[bank] = at
	if seen != nil {
		f.Seen[bank] = seen
	}
	return write(path, f)
}

// Rename carries the moment over to the account's new name.
//
// Момент хранится по имени, и, оставшись под прежним, он перестал бы находиться:
// расчет молча вернулся бы к правилу «по дню» и завысил бы остаток на траты,
// записанные после подтверждения. Счет без момента так и остается без него.
func Rename(path, from, to string) error {
	f, err := read(path)
	if err != nil {
		return err
	}
	// Самый поздний из найденных: старый файл может держать два написания
	// одного счета, и порядок обхода карты выбирал бы между ними случайно.
	var at time.Time
	var seen []string
	for name, t := range f.Confirmed {
		if domain.SameAccountName(name, from) && t.After(at) {
			at = t
			seen = f.Seen[name]
		}
	}
	// Момент, лежавший под новым именем, принадлежал другому счету — его
	// нельзя унаследовать, даже когда своего у переименованного нет.
	changed := forget(f, from)
	changed = forget(f, to) || changed
	if !at.IsZero() {
		f.Confirmed[to] = at
		if seen != nil {
			f.Seen[to] = seen
		}
		changed = true
	}
	// Нечего менять — файл не трогается и не появляется.
	if !changed {
		return nil
	}
	return write(path, f)
}

// read returns the state on disk; a missing file is an empty state.
func read(path string) (file, error) {
	f := file{Confirmed: map[string]time.Time{}, Seen: map[string][]string{}}
	switch raw, err := os.ReadFile(path); {
	case err == nil:
		if err := json.Unmarshal(raw, &f); err != nil {
			return file{}, fmt.Errorf("%s: %w", path, err)
		}
		if f.Confirmed == nil {
			f.Confirmed = map[string]time.Time{}
		}
		if f.Seen == nil {
			f.Seen = map[string][]string{}
		}
	case os.IsNotExist(err):
		// Первое подтверждение через движок создает состояние.
	default:
		return file{}, err
	}
	return f, nil
}

// forget drops every spelling of the account and says whether it dropped any.
func forget(f file, bank string) bool {
	dropped := false
	for name := range f.Confirmed {
		if domain.SameAccountName(name, bank) {
			delete(f.Confirmed, name)
			delete(f.Seen, name)
			dropped = true
		}
	}
	return dropped
}

func write(path string, f file) error {
	body, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(body, '\n'), 0o600)
}
