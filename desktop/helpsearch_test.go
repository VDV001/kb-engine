package main

import (
	"os/exec"
	"testing"
)

// Поиск справки (frontend/help.js) — чистые функции без DOM; проверяются node,
// как их видит окно. Стенда для app.js нет, поэтому логика поиска вынесена
// отдельно (ревью #509): синонимы задачи, «ё», И по словам, подсветка по сырому
// тексту — по экранированному короткое слово ломало «&quot;».
const helpSearchCheck = `
const vm = require("vm"), fs = require("fs");
const ctx = {};
vm.createContext(ctx);
vm.runInContext(fs.readFileSync(process.argv[1], "utf8") + ";this.api = { HELP, helpTerms, helpHits, helpMarker, helpGuide };", ctx);
const { HELP, helpTerms, helpHits, helpMarker, helpGuide } = ctx.api;
const fail = (m) => { console.error(m); process.exit(1); };
const find = (q) => HELP.flatMap((s) => helpHits(s, helpTerms(q)).map((it) => it.cmd || it.k.join(" ")));
if (!find("доход").some((c) => c.includes("--kind income"))) fail("«доход» не нашел fin add --kind income: " + JSON.stringify(find("доход")));
if (!find("отчёт").some((c) => c.includes("fin report"))) fail("«отчёт» с ё не нашел fin report");
if (find("пароль буфер").length !== 1) fail("«пароль буфер» — И по словам: " + JSON.stringify(find("пароль буфер")));
if (!find("артефакты").length || !find("версии документа").length || !find("дубль").length) fail("справка не знает про Артефакты: " + JSON.stringify(find("артефакты")));
if (!find("заметка версии").length || !find("актуальная").length || !find("сравнить версии").length) fail("справка не знает про заметки, значок и сравнение версий");
if (!find("описать версию").length || !find("версии в чате").length) fail("справка не знает про описание версий и версии в чате");
if (!find("новая версия из чата").length) fail("справка не знает про новую версию из чата");
if (find("zzzz").length) fail("«zzzz» что-то нашел");
if (!find("терминал").some((c) => c.startsWith("kbengine tui"))) fail("«терминал» не нашел kbengine tui");
if (!find("выдать токен").some((c) => c.startsWith("kbengine users add"))) fail("«выдать токен» не нашел users add: " + JSON.stringify(find("выдать токен")));
if (!find("входящие бот").some((c) => c.startsWith("kbengine inbox"))) fail("«входящие бот» не нашел inbox");
// «Браузер»: человек ищет задачу, а не команду.
if (!find("браузер").some((c) => c.startsWith("kbengine browser serve"))) fail("«браузер» не нашел kbengine browser serve: " + JSON.stringify(find("браузер")));
if (!find("brave").some((c) => c.includes("Brave Browser.app"))) fail("«brave» не нашел команду именно для Brave: " + JSON.stringify(find("brave")));
if (!find("chrome путь").some((c) => c.includes("--chrome"))) fail("«chrome путь» не нашел --chrome: " + JSON.stringify(find("chrome путь")));
if (!find("brave").length || !find("сайт").length) fail("«brave» и «сайт» ничего не нашли");
if (!find("окно скрыто").some((c) => c.includes("--window"))) fail("«окно скрыто» не нашел --window: " + JSON.stringify(find("окно скрыто")));
if (!find("не запущен").length) fail("«не запущен» не нашел подсказку про запуск");
if (!find("порядок вкладок").length || !find("config.json").length) fail("настройки окна не находятся");
// Новое 19-20.11: человек ищет задачу, а не команду. Каждый запрос обязан найти строку справки.
const must = (q, what) => { if (!find(q).length) fail("справка не знает про " + what + ": «" + q + "» ничего не нашел"); };
must("ключ без логина", "ключи без логина во вкладке «Ключи»");
must("добавить ключ", "добавление ключа");
must("touch id", "Touch ID в хранилище");
must("хранилище закрывается", "автозапирание хранилища");
must("машина скан", "машины и их скан");
must("обновить окно", "обновление окна");
must("кнопка обновления", "кнопку обновления");
for (const id of ["local-finance", "storage", "ozon-ads", "unit-economics", "ozon-images", "phone"]) {
  const guide = helpGuide(id);
  if (guide?.items.length < 4 || !guide?.lead) fail("неполная справка по задаче: " + id);
  if (guide.items.some((item) => item.cmd)) fail("в пошаговой справке есть команды терминала: " + id);
}
if (helpGuide("browser") || helpGuide("__proto__")) fail("показан раздел без пошаговой справки");
must("папка после очистки", "отсутствующий каталог данных и очистку");
must("фактическая цена клика", "разницу между ставкой и ценой клика");
must("журнал после перезапуска", "проверку сохранения финансового журнала");

must("привязать телефон", "привязку телефона");
must("nano banana ключ", "подключение Nano Banana своим ключом");
for (const [id, q, text] of [
  ["first-document", "отключен диск", "настройки папки"],
  ["first-document", "пустая папка", "Выбрать другую папку"],
  ["first-document", "ошибка проверки", "Повторить проверку"],
  ["chat-stats", "ошибка 403", "сверяйте адрес API"],
  ["chat-stats", "dns tls", "компьютер не нашел адрес сервера"],
  ["chat-stats", "полный id", "Скопировать ID"],
  ["chat-stats", "избранное", "текущего подключения"],
  ["chat-stats", "сортировка по цене", "начальную ставку"],
  ["chat-stats", "сбросить вторую модель", "снимает назначение"],
  ["chat-stats", "выбор модели с телефона", "привязанном телефоне"],
  ["chat-stats", "глубина рассуждения", "По умолчанию"],
  ["chat-stats", "токены рассуждения", "последний вызов"],
  ["chat-stats", "поставщик vercel", "Только выбранный"],
  ["chat-stats", "тарифы поставщиков", "Сохранить маршрут"],
  ["chat-stats", "поставщик недоступен", "Вернуть автовыбор"],
  ["chat-stats", "цена до отправки", "Только вход"],
  ["chat-stats", "лимит ответа", "При лимите ответа"],
  ["chat-stats", "стоить вопрос", "По данным провайдера"],
  ["chat-stats", "оценка недоступна", "разбор ответов для портрета"],
  ["chat-stats", "что такое токены", "часть текста"],
  ["chat-stats", "факт и оценка", "Без цены"],
  ["chat-stats", "без цены", "Цена неизвестна"],
  ["chat-stats", "маршрут неизвестен", "Ответил"],
  ["chat-stats", "маршрут неизвестен", "Тарифы моделей"],
  ["model-comparison", "сравнение моделей", "Архив · 100 заданий"],
  ["model-comparison", "мягкая проверка", "Строгая"],
  ["model-comparison", "повтор архива", "Лимит запросов"],
  ["model-comparison", "через api", "Что получат модели"],
  ["model-comparison", "жесткий бюджет", "сохраненным ценам"],
  ["model-comparison", "исход неизвестен", "Если остались задания и лимит запросов"],
  ["model-comparison", "модели для рекомендации", "все модели прогона"],
  ["model-comparison", "строгий ответ", "включая ошибки"],
  ["model-comparison", "csv html", "Включить задания, эталоны и ответы"],
  ["unit-economics", "сверить цены покупателя", "Сохранить сверку"],
  ["ozon-ads", "заменить ключ", "Заменить ключ"],
  ["ozon-ads", "тире заказы", "Тире"],
  ["ozon-ads", "сравнение ставок", "Целевой ДРР"],
  ["ozon-ads", "ориентир по ставке", "100 кликов"],
  ["ozon-ads", "затраты на проданные модели", "Затраты на проданные модели"],
  ["ozon-ads", "взять затраты из юнит-экономики", "тот же SKU"],
  ["unit-economics", "дрр excel", "Основание"],
  ["ozon-images", "списание nano banana", "Статистика"],
  ["phone", "iphone уведомления", "iOS 16.4"],
  ["phone", "оформление телефона", "Выбор сохраняется в этом браузере"],
  ["phone", "привязать телефон windows", "Диспетчере учётных данных"],
]) {
  const guide = helpGuide(id);
  if (!guide || !helpHits(guide, helpTerms(q)).some((item) => item.d.includes(text))) {
    fail(id + ": запрос «" + q + "» не находит «" + text + "» в нужной теме");
  }
}
for (const [id, q, text] of [
  ["kb", "windows каталог", "повторит замену файла"],
  ["markets", "отказ при получении", "Низкая доля отказов и отмен"],
  ["markets", "не загружаются данные ozon", "проверяет чтение остатков"],
  ["markets", "Seller деактивирован", "История и настройки кабинета сохранятся"],
]) {
  const section = HELP.find((s) => s.id === id);
  if (!section || !helpHits(section, helpTerms(q)).some((item) => item.d.includes(text))) {
    fail(id + ": запрос «" + q + "» не находит «" + text + "» в нужном разделе");
  }
}
must("qr телефон", "QR для телефона");
must("токен только добавлять", "область токена append");
must("область токена", "области токенов");
must("лимит добавления", "пределы области append");
must("поменять область токена", "users scope");
must("заменить токен", "замену токена");
must("шпаргалки теги", "теги на шпаргалках");
must("адрес только http", "правило адреса записи");
must("kind ключ агент", "поле kind у агента");
if (!find("добавить ключ").some((c) => c.includes("--kind key"))) fail("«добавить ключ» не нашел creds add --kind key: " + JSON.stringify(find("добавить ключ")));
if (!find("токен только добавлять").some((c) => c.includes("--scope append"))) fail("«токен только добавлять» не нашел users add --scope append");
const m = helpMarker(helpTerms("q").words)('kbengine search -q "x" <id>');
if (m.includes("&<mark>") || !m.includes("&quot;x&quot;") || !m.includes("&lt;id&gt;")) fail("подсветка портит экранирование: " + m);
if (!m.includes("<mark>q</mark>")) fail("«q» не подсвечен: " + m);
if (helpMarker([])("<b>") !== "&lt;b&gt;") fail("без слов текст не экранирован");
`

func TestHelpSearch(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("нет node: поиск справки не проверен")
	}
	out, err := exec.Command(node, "-e", helpSearchCheck, "frontend/help.js").CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}
