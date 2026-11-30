package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"strings"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/financejsonl"
	"github.com/daniil/kb-engine/internal/adapter/financevocab"
	"github.com/daniil/kb-engine/internal/adapter/financexlsx"
	"github.com/daniil/kb-engine/internal/domain"
	"github.com/daniil/kb-engine/internal/usecase/finance"
)

// runFinBalance records a new balance for one account on the workbook's Счета
// sheet.
//
// Balances live in the workbook rather than the ledger: they are a snapshot of
// what a bank says today, not a transaction, and nothing in the ledger produces
// them. The journal only tells us which same-day expenses were already recorded.
func runFinBalance(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("fin balance", flag.ContinueOnError)
	fs.SetOutput(stderr)
	from := fs.String("from", "", "path to Учет_финансов.xlsx")
	bank := fs.String("bank", "", "account name as the Счета sheet spells it")
	amount := fs.String("amount", "", "new balance, e.g. 4321,55")
	create := fs.Bool("create", false, "add the account to the Счета sheet (it must not be there yet)")
	currency := fs.String("currency", "", "currency code of the account, e.g. USD (empty means the book's own currency)")
	rate := fs.String("rate", "", "how much of the book's currency one unit is worth, e.g. 84,28")
	ledger := fs.String("ledger", "", "path to transactions.jsonl (for balance confirmation defaults to the journal next to the workbook; required for --rename)")
	rename := fs.String("rename", "", "new name for the account; moves it between kinds («Род → имя» or a plain bank)")
	if code, stop := parseFlags(fs, args); stop {
		return code
	}
	if *rename != "" {
		return renameAccount(renameParams{
			book: *from, ledger: *ledger, bank: *bank, to: *rename,
			mixed: *amount != "" || *create || *currency != "" || *rate != "",
		}, stdout, stderr)
	}
	money, code := requireBalanceArgs(*from, *bank, *amount, stderr)
	if code != 0 {
		return code
	}

	// Прежнее значение читается до записи, чтобы отчет мог сказать, что именно
	// произошло. Одно сообщение и на «сумма изменилась», и на «сумма уже была
	// такой» — это «выполнено» без содержания: после него никто не приходит
	// проверять, хотя изменилась только дата подтверждения.
	// Валюта и курс разбираются ДО чтения книги и до любой записи: отказ обязан
	// оставить книгу ровно такой, какой она была, а полработы хуже, чем ничего,
	// потому что за ними никто не приходит.
	cur, accRate, code := parseCurrencyAndRate(*currency, *rate, stderr)
	if code != 0 {
		return code
	}

	existing, known := balanceOf(*from, *bank)
	at := time.Now()
	seen, err := balanceSnapshot(*from, *ledger, *bank, at)
	if err != nil {
		fmt.Fprintf(stderr, "fin balance: %v\n", err)
		return 1
	}
	now := func() time.Time { return at }

	if *create {
		return createAccount(*from, *bank, money, cur, accRate, now, seen, stdout, stderr)
	}

	if code := applyCurrency(*from, *bank, *currency, *rate, cur, accRate, stderr); code != 0 {
		return code
	}

	if err := financexlsx.SetBalance(*from, *bank, money, now, seen...); err != nil {
		fmt.Fprintf(stderr, "fin balance: %v\n", err)
		// Незнакомое имя — это либо опечатка, либо счет, которого еще нет.
		// Движок не может решить, какое из двух, но обязан назвать выход из
		// второго случая: иначе человек ищет его вне движка, а вне движка
		// единственный способ — писать в ячейки мимо него.
		if errors.Is(err, financexlsx.ErrUnknownAccount) {
			fmt.Fprintf(stderr, "  если это новый счет, а не опечатка — тот же вызов с --create заведет его\n")
		}
		return 1
	}

	today := at.Format(time.DateOnly)
	reportUpdate(reportParams{
		path: *from, bank: *bank, flagCurrency: *currency,
		existing: existing, known: known, money: money,
		currency: cur, rate: accRate, today: today,
	}, stdout)
	return 0
}

func balanceSnapshot(workbook, ledger, bank string, at time.Time) ([]string, error) {
	inferred := ledger == ""
	if inferred {
		ledger = filepath.Join(filepath.Dir(workbook), "transactions.jsonl")
	}
	records, err := financejsonl.Load(ledger, func() time.Time { return at })
	if inferred && errors.Is(err, fs.ErrNotExist) {
		return nil, nil // workbook-only callers keep the legacy confirmation rule
	}
	if err != nil {
		return nil, err
	}
	return finance.SeenExpenses(records, bank, at), nil
}

// reportParams — что нужно знать, чтобы напечатать одну строку отчета.
//
// Структурой, а не восемью аргументами: у половины из них один тип, и порядок
// в вызове перепутать легче, чем заметить это потом.
type reportParams struct {
	path, bank, flagCurrency string
	existing                 domain.Account
	known                    bool
	money                    domain.Money
	currency                 domain.Currency
	rate                     domain.Rate
	today                    string
}

// reportUpdate печатает, что стало со счетом.
//
// Отдельной функцией: сама команда уже разбирает флаги, читает книгу, пишет и
// решает три вида отказа — отчет был в ней четвертой заботой, и линтер это
// заметил раньше меня.
func reportUpdate(p reportParams, stdout io.Writer) {
	// Счет называется так, как он записан на листе, а не так, как его набрали:
	// «сбербанк» в отчете о собственной книге читается как другой счет.
	name := p.bank
	if p.known && p.existing.Bank() != "" {
		name = p.existing.Bank()
	}
	// Единица берется у счета, КАК ОН ЛЕЖИТ В КНИГЕ ПОСЛЕ ЗАПИСИ, а не у
	// флагов: обновляя баланс валютного счета, --currency обычно не передают —
	// он там уже записан, и молчание отчета про валюту было бы молчанием про
	// самое важное в строке.
	unit := unitSuffix(p.currency, p.rate)
	if p.flagCurrency == "" {
		if after, ok := balanceOf(p.path, p.bank); ok {
			unit = unitSuffix(after.Currency(), after.Rate())
		}
	}
	before := p.existing.Balance()
	switch {
	case p.known && before.String() == p.money.String():
		fmt.Fprintf(stdout, "%s: %s%s — сумма не изменилась, обновлена дата подтверждения (%s)\n",
			name, p.money, unit, p.today)
	case p.known:
		fmt.Fprintf(stdout, "%s: %s → %s%s (%s)\n", name, before, p.money, unit, p.today)
	default:
		fmt.Fprintf(stdout, "%s: %s%s (%s)\n", name, p.money, unit, p.today)
	}
}

// createAccount заводит счет, которого на листе «Счета» еще нет.
//
// Отдельная функция, а не ветка внутри команды: заведение и правка баланса —
// разные намерения, и читаются они врозь.
func createAccount(path, bank string, amount domain.Money, currency domain.Currency, rate domain.Rate, now func() time.Time, seen []string, stdout, stderr io.Writer) int {
	if err := financexlsx.AddAccount(path, bank, amount, currency, rate, now, seen...); err != nil {
		fmt.Fprintf(stderr, "fin balance: %v\n", err)
		if errors.Is(err, financexlsx.ErrAccountExists) {
			fmt.Fprintf(stderr, "  счет уже есть — обновить его баланс можно тем же вызовом без --create\n")
		}
		return 1
	}
	// Заведение названо вслух отдельной строкой: «Займ → Коллеге: 3000.00»
	// читается одинаково и когда счет появился, и когда у него поменялась
	// сумма, а различить их — ровно то, ради чего человек передал флаг.
	// Валюта называется вслух, если она не рублевая: строка «500.00» у счета в
	// долларах читается как рубли, и это ровно тот дефект, из-за которого
	// заведена #332.
	fmt.Fprintf(stdout, "%s: %s%s — новый счет на листе «Счета» (%s)\n",
		bank, amount, unitSuffix(currency, rate), now().Format(time.DateOnly))
	return 0
}

// unitSuffix — чем строка отчета заканчивается у валютного счета и чем не
// заканчивается у рублевого.
//
// Рублевый молчит намеренно: приписка «RUB» к каждой строке — шум, который
// приучает не дочитывать строку до конца, а дочитать ее придется именно у
// валютной. «Курс неизвестен» при этом произносится: пустота на месте курса
// снаружи неотличима от курса, который забыли напечатать.
func unitSuffix(currency domain.Currency, rate domain.Rate) string {
	if currency.IsBase() {
		return ""
	}
	if per, ok := rate.PerUnit(); ok {
		return fmt.Sprintf(" %s по курсу %s", currency.Code(), per)
	}
	return " " + currency.Code() + " (курс неизвестен)"
}

// balanceOf возвращает остаток, записанный на счете сейчас, и его имя так, как
// оно стоит на листе. Последнее значение — false, когда книгу прочитать не
// удалось или счета в ней нет: тогда отчет молчит о прежнем значении, а не
// выдумывает его.
//
// Написание сверяет домен — тем же правилом, которым его сверяет запись. Раньше
// здесь стояло побайтовое равенство, и отчет не узнавал счет, который сам же
// только что обновил.
func balanceOf(path, bank string) (domain.Account, bool) {
	led, err := financexlsx.Read(path, time.Now)
	if err != nil {
		return domain.Account{}, false
	}
	for _, a := range led.Accounts {
		if domain.SameAccountName(a.Bank(), bank) {
			return a, true
		}
	}
	return domain.Account{}, false
}

// parseCurrencyAndRate разбирает пару флагов и решает, законна ли она.
//
// Курс без валюты — противоречие, а не мелочь: рубль оценивают в рублях только
// по единице, и такая пара почти всегда означает, что человек перепутал флаг.
// Валюта без курса, наоборот, законна: у наличных, полученных подарком, курса
// может не быть вовсе, и выдумывать его значило бы записать замер, которого
// никто не делал.
func parseCurrencyAndRate(code, rawRate string, stderr io.Writer) (domain.Currency, domain.Rate, int) {
	rate := domain.UnknownRate()
	if code == "" {
		if rawRate != "" {
			fmt.Fprintf(stderr, "fin balance: --rate без --currency: у счета в валюте книги курс всегда единица\n")
			return domain.Currency{}, rate, 2
		}
		return domain.Currency{}, rate, 0
	}
	cur, err := domain.NewCurrency(code)
	if err != nil {
		fmt.Fprintf(stderr, "fin balance: --currency %q: %v\n", code, err)
		return domain.Currency{}, rate, 1
	}
	if rawRate == "" {
		return cur, rate, 0
	}
	per, err := domain.ParseMoney(rawRate)
	if err != nil {
		fmt.Fprintf(stderr, "fin balance: --rate %q: %v\n", rawRate, err)
		return domain.Currency{}, rate, 1
	}
	if rate, err = domain.NewRate(per); err != nil {
		fmt.Fprintf(stderr, "fin balance: --rate %q: %v\n", rawRate, err)
		return domain.Currency{}, rate, 1
	}
	return cur, rate, 0
}

// applyCurrency обновляет валюту счета, который на листе уже есть.
//
// Вынесено из runFinBalance ради читаемости: сама команда и без того решает
// четыре вопроса — разобрать сумму, завести счет, обновить остаток, сказать,
// что именно изменилось.
func applyCurrency(path, bank, rawCurrency, rawRate string, currency domain.Currency, rate domain.Rate, stderr io.Writer) int {
	if rawCurrency == "" && rawRate == "" {
		return 0
	}
	if err := financexlsx.SetCurrency(path, bank, currency, rate, time.Now); err != nil {
		fmt.Fprintf(stderr, "fin balance: %v\n", err)
		return 1
	}
	return 0
}

// requireBalanceArgs проверяет обязательные флаги и разбирает сумму.
//
// ParseMoney, а не MoneyFromFloat: это текст, который набрал человек, поэтому
// точность мельче копейки — опечатка, и о ней сообщают, а не округляют ее.
func requireBalanceArgs(from, bank, amount string, stderr io.Writer) (domain.Money, int) {
	for _, req := range []struct{ flag, value string }{
		{"--from", from}, {"--bank", bank}, {"--amount", amount},
	} {
		if req.value == "" {
			fmt.Fprintf(stderr, "fin balance: %s is required\n", req.flag)
			return domain.Money{}, 2
		}
	}
	money, err := domain.ParseMoney(amount)
	if err != nil {
		fmt.Fprintf(stderr, "fin balance: --amount %q: %v\n", amount, err)
		return domain.Money{}, 1
	}
	return money, 0
}

// renameParams — что знает команда о переименовании.
type renameParams struct {
	book, ledger, bank, to string
	mixed                  bool
}

// renameAccount переименовывает счет: лист «Счета», момент подтверждения и
// словарь быстрого ввода.
//
// Отдельное намерение, как и заведение: сумма здесь не нужна, и переданная
// вместе с --rename она делала бы два дела одной командой — отказ второго
// оставил бы первое сделанным наполовину.
//
// Журнал обязателен: счет по имени называют его записи — и перенесенные в
// книгу, и еще нет, — и словарь рядом с журналом (правило 26: словарь —
// писатель, и правка одного читателя ничего не закрывает). Счет с любой
// историей переименовать нельзя намеренно: история обязана читаться так, как
// была записана, а слияние счетов — отдельная, не сделанная работа.
func renameAccount(p renameParams, stdout, stderr io.Writer) int {
	vocab, code := checkRename(p, stderr)
	if code != 0 {
		return code
	}
	to := strings.TrimSpace(p.to)
	old, err := financexlsx.RenameAccount(p.book, p.bank, p.to, time.Now)
	if err != nil && old == "" {
		fmt.Fprintf(stderr, "fin balance: %v\n", err)
		return 1
	}
	if code := finishRename(old, to, vocab, err, stderr); code != 0 {
		return code
	}
	fmt.Fprintf(stdout, "%s → %s: счет переименован, сумма и дата подтверждения прежние\n", old, to)
	return 0
}

// checkRename — все, что можно проверить до записи: флаги, журнал в обе
// стороны и читаемость словаря. Возвращает путь словаря.
func checkRename(p renameParams, stderr io.Writer) (string, int) {
	if p.book == "" || p.bank == "" || p.ledger == "" {
		fmt.Fprintln(stderr, "fin balance: --rename needs --from, --ledger and --bank")
		return "", 2
	}
	if p.mixed {
		fmt.Fprintln(stderr, "fin balance: --rename only renames — run it without --amount, --create, --currency and --rate")
		return "", 2
	}
	recs, err := financejsonl.Load(p.ledger, time.Now)
	if err != nil {
		fmt.Fprintf(stderr, "fin balance: %v\n", err)
		return "", 1
	}
	if n := recordsNaming(recs, p.bank); n > 0 {
		fmt.Fprintf(stderr, "fin balance: %d record(s) of %s name %q — renaming the account would leave them pointing at nothing\n",
			n, p.ledger, p.bank)
		return "", 1
	}
	// И обратная сторона, как у книги: записи, где новое имя уже стоит счетом,
	// после переименования стали бы тратами этого счета.
	if n := recordsNaming(recs, p.to); n > 0 {
		fmt.Fprintf(stderr, "fin balance: %d record(s) of %s already name %q — they would start counting as this account\n",
			n, p.ledger, strings.TrimSpace(p.to))
		return "", 1
	}
	vocab := financevocab.PathNextTo(p.ledger)
	// Спор двух написаний магазина к счетам не относится: остальные команды
	// считают его предупреждением, и переименование он не блокирует.
	if _, err := financevocab.Load(vocab); err != nil && !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, finance.ErrVocabularyConflict) {
		fmt.Fprintf(stderr, "fin balance: %v\n", err)
		return "", 1
	}
	return vocab, 0
}

// finishRename переносит словарь после того, как книга переименована.
//
// Все проверки уже прошли, поэтому сбой здесь — диск, а не данные. Книга уже
// под новым именем, и повторить команду нельзя: старого имени на листе нет.
// Сообщение обязано назвать, как довести руками.
func finishRename(old, to, vocab string, stateErr error, stderr io.Writer) int {
	vocabErr := financevocab.RenameAccount(vocab, old, to)
	if stateErr != nil {
		fmt.Fprintf(stderr, "fin balance: %v\n", stateErr)
		fmt.Fprintf(stderr, "  книга уже под новым именем; момент подтверждения вернется следующим `fin balance --bank %q --amount …`\n", to)
	}
	if vocabErr != nil {
		fmt.Fprintf(stderr, "fin balance: account renamed, vocabulary not: %v\n", vocabErr)
		fmt.Fprintf(stderr, "  в %s замените значения %q на %q\n", vocab, old, to)
	}
	if stateErr != nil || vocabErr != nil {
		return 1
	}
	return 0
}

// recordsNaming counts ledger records whose account is this one.
func recordsNaming(recs []finance.Record, bank string) int {
	n := 0
	for _, r := range recs {
		if acc := r.Transaction().Account(); acc != "" && domain.SameAccountName(acc, bank) {
			n++
		}
	}
	return n
}
