# Проверки интерфейса DVK в Playwright

Chromium открывает HTML, CSS и JS из desktop. Сценарии подставляют контролируемые ответы HTTP и привязок Wails. Для системных диалогов нужен запуск установленного DVK на Mac и Windows.

Playwright установлен отдельно от зависимостей витрины. Пример для macOS или Linux из корня репозитория:

```sh
runner="$(mktemp -d)"
npm install --prefix "$runner" playwright@1.58.2
"$runner/node_modules/.bin/playwright" install chromium
NODE_PATH="$runner/node_modules" node frontend/e2e/partial-search.cjs
```

Сценарий поиска проверяет оба размера, 390 и 1280 px. В проверку входят частичная выдача и повтор запроса, клавиатура, вкладки и фильтры, индексация, полный сбой и браузерный fallback.

`DVK_E2E_OUTPUT` задаёт каталог для скриншотов. `DVK_CHROMIUM_BIN` выбирает уже установленный Chromium. В среде с одним разрешённым процессом Chromium можно дополнительно передать `DVK_CHROMIUM_SINGLE_PROCESS=1`.

Для первой папки запуск из того же окружения:

```sh
NODE_PATH="$runner/node_modules" node frontend/e2e/first-folder.cjs
```

Проверяются выбор и отмена, индексация и фокус ввода, открытие найденного файла,
настройка палитры и восстановление её после перезагрузки. Набор размеров —
320, 390, 680, 681 и 1280 px, со стилями Mac и Windows.

## Выбор модели чата

```sh
NODE_PATH="$runner/node_modules" node frontend/e2e/model-identity.cjs
```

В открытом списке найдите `Muse Ember 1.1`, выберите запись клавишей Enter,
перезагрузите страницу и откройте список снова. Для проверки совпадения имён
выполните `sessionStorage.collision = '1'` в консоли браузера и снова откройте
список. Стенд подставляет каталог и хранит выбор в `sessionStorage`.

## Финансы, Маркеты и Хранилище

Сначала соберите витрину для сценария финансов из корня репозитория.

```sh
npm --prefix frontend run build
NODE_PATH="$runner/node_modules" node frontend/e2e/local-finances.cjs
NODE_PATH="$runner/node_modules" node frontend/e2e/ozon-ads.cjs
NODE_PATH="$runner/node_modules" node frontend/e2e/unit-economics.cjs
NODE_PATH="$runner/node_modules" node frontend/e2e/cost-import-report.cjs
NODE_PATH="$runner/node_modules" node frontend/e2e/storage-locations.cjs
```

Сценарии используют синтетические ответы. Они проверяют штатные действия в
интерфейсе при 390 и 1280 px. `unit-economics.cjs` также проверяет изменение
ширины и сворачивание карточки в магазине Ozon. Запись журнала на диск отдельно проверяет тест
`TestLocalFinancesWritesAndReopensJournal` в `cmd/kbengine`. Системные окна Finder
и Проводника и реальный рекламный кабинет требуют отдельного живого прогона.

`cost-import-report.cjs` проверяет открытие отчета после импорта, вид строк с
разными результатами и повторное открытие по номеру после перезапуска без CSV.

`ozon-ads.cjs` проверяет снимки ставок и однодневные результаты, выбор SKU в
истории, устаревший ответ, пустые данные и повтор после ошибки.


## Веб и телефон

```sh
npm --prefix frontend run build
NODE_PATH="$runner/node_modules" node frontend/e2e/surface-recovery.cjs
```

Веб-архив проверяется на 390 и 1280 px. После ответа 503 кнопка повторяет
загрузку и сохраняет выбранный раздел и запрос. Телефонный экран проверяется
на 390 px с тестовым кодом привязки и локальными ответами API. Сценарий
открывает раздел «Компьютер», повторяет проверку связи и возвращается к поиску.

Телефонный сценарий также можно запустить с WebKit из обычного Terminal на Mac:

```sh
NODE_PATH="$runner/node_modules" DVK_PHONE_WEBKIT=1 node frontend/e2e/surface-recovery.cjs phone
```

Установите браузер WebKit той же версией Playwright, которая запускает тест.
В управляемой сессии macOS сценарий с WebKit завершается до запуска браузера.
Для Chromium указывайте браузер из комплекта Playwright. Запускайте каждый
размер в отдельном процессе при `DVK_CHROMIUM_SINGLE_PROCESS=1`.

## DVK HOME

После установки Playwright и Chromium из начала документа запустите из корня:

```sh
export NODE_PATH="$runner/node_modules"
node frontend/e2e/dvk-phone.cjs
DVK_HOME_ARTIFACTS="$runner/diagnostics" bash scripts/gates/home-browser.sh
```

Первая команда проверяет управляемые события на двух размерах экрана.
Вторая запускает локальный Go-сервер и настоящий Service Worker. Сначала
проверка обязана поймать тестовую сборку со снятой проверкой версии.
Затем Chromium проверяет установку A, отказ смешанной B, офлайн-запуск,
восстановление, применение и отсрочку до закрытия всех клиентов.
Профили и переписка синтетические. Нужен доступ к loopback.
Если Chromium недоступен, проверка завершается ошибкой.
В CI ищите этап и версии в журнале home-browser, снимок и трассировку
сбоя основного сценария в home-diagnostics. Приёмка на iPhone остаётся отдельной.

## Профиль загрузки витрины

После установки Playwright и Chromium по инструкции выше нужен loopback.
Из корня репозитория с установленными по lock-файлу пакетами frontend:

```sh
NODE_PATH="$runner/node_modules" bash scripts/gates/bundle-profile.sh c95aac4522d46026766051f29b219d5617eb8dd8
```

Передайте базовый коммит явно, если нет origin/main. Для сравнения нужны исходники
базового рендера DocViews.tsx. Обе сборки создаются заново из текущего HEAD, у
первой используется прежний рендер. Результаты идут в stdout. Интерфейс готов,
когда появился заголовок Dashboard или кнопка записи расхода. Для Now измеряется
отрезок от нажатия до отрисовки ячейки Markdown-таблицы. Это время появления DOM,
не время сборки или отрисовки нативного окна. Время сравнивается на одном runner,
контроль объёма начального скрипта — 500 000 байт до gzip.

## Поиск в магазине Ozon

[Сценарии, результаты и методика](../../docs/shop-profile.md) для задачи #1000. Используйте отдельный Chromium и учебные товары. Вызовы кабинета не требуются.
