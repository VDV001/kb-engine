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
