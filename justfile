mac_bundle := "DVK Desktop.app"

# List available recipes
default:
    @just --list

# Run unit tests
test:
    go test ./...

# Run tests with the race detector
test-race:
    go test -race ./...

# Run tests and print the coverage summary
cover:
    go test -coverprofile=coverage.out ./...
    go tool cover -func=coverage.out | tail -1

# Run tests and fail if total coverage drops below 80% (same gate as CI)
cover-gate: cover
    @total=$(go tool cover -func=coverage.out | awk '/^total:/ {print substr($3, 1, length($3)-1)}'); \
    echo "total coverage: $total%"; \
    awk -v t="$total" 'BEGIN { if (t+0 < 80.0) { print "coverage below 80% threshold"; exit 1 } }'

# Run golangci-lint
lint:
    golangci-lint run ./...

# Build the dashboard bundle (once after cloning, then after frontend/ changes)
web:
    cd frontend && npm install && npm run build

# Build the CLI. frontend/dist is a build artifact and is not in the repository:
# run `just web` first, or go:embed fails and nothing in this file compiles.
build:
    go build -o bin/kbengine ./cmd/kbengine

# Build the macOS window (kb-desktop) as bin/DVK Desktop.app. Wails without its CLI:
# plain go build with the desktop tags; UTType is linked by hand, the CLI does
# that itself. Separate module, so the engine's CI and gates are untouched.
desktop: web
    # Витрина движка — модуль «Финансы» окна под /app/ (#435, G4): свежая сборка
    # frontend/dist встраивается в окно; прежняя копия заменяется целиком.
    find desktop/app-ui -mindepth 1 ! -name .keep -delete
    cp -R frontend/dist/. desktop/app-ui/
    cd desktop && CGO_LDFLAGS="-framework UniformTypeIdentifiers" go build -tags desktop,production -ldflags "-s -w -X main.version=$(git describe --tags --match 'v[0-9]*' --always)" -o "../bin/{{mac_bundle}}/Contents/MacOS/kb" .
    # Движок рядом с окном: кнопка «Включить» во вкладке «Браузер» запускает из него
    # kbengine browser serve (desktop/browserdesk.go ищет его рядом с окном первым).
    go build -o "bin/{{mac_bundle}}/Contents/MacOS/kbengine" ./cmd/kbengine
    # Помощник распознавания: только PDFKit и Vision macOS, ставить ничего не нужно.
    swiftc -O -o "bin/{{mac_bundle}}/Contents/MacOS/kb-extract" desktop/extract/main.swift desktop/extract/market_report_pdf.swift
    # Диктовка: только Speech и AVFoundation macOS; разрешения — в Info.plist окна.
    swiftc -O -o "bin/{{mac_bundle}}/Contents/MacOS/kb-listen" desktop/listen/main.swift
    # Touch ID и буфер со скрытой пометкой для экрана «Доступы» (#494)
    swiftc -O -o "bin/{{mac_bundle}}/Contents/MacOS/kb-auth" desktop/auth/main.swift
    cp desktop/build/Info.plist "bin/{{mac_bundle}}/Contents/Info.plist"
    @version="$(git describe --tags --match 'v[0-9]*' --abbrev=0 2>/dev/null || true)"; \
      version="${version#v}"; version="${version%%-*}"; \
      if [ -n "$version" ]; then /usr/libexec/PlistBuddy -c "Set :CFBundleShortVersionString $version" "bin/{{mac_bundle}}/Contents/Info.plist"; fi
    mkdir -p "bin/{{mac_bundle}}/Contents/Resources"
    cp desktop/build/icon/icon.icns "bin/{{mac_bundle}}/Contents/Resources/icon.icns"
    cp desktop/build/icon/menubar.png "bin/{{mac_bundle}}/Contents/Resources/menubar.png"
    # Подписываем помощников, затем весь пакет с Info.plist и ресурсами.
    # Подпись пакета для macOS дополняет подпись манифеста выпуска DVK.
    @for helper in kbengine kb-extract kb-listen kb-auth; do \
      /usr/bin/codesign --force --sign - "bin/{{mac_bundle}}/Contents/MacOS/$helper" || exit; \
    done
    /usr/bin/codesign --force --sign - "bin/{{mac_bundle}}"
    /usr/bin/codesign --verify --deep --strict "bin/{{mac_bundle}}"
    touch "bin/{{mac_bundle}}"  # Finder и Dock перечитывают иконку по времени изменения пакета

# Окно DVK под Windows (#622, этап 5) — установщик bin/windows/DVK-Setup.exe,
# собирается с Мака, без cgo и внешних программ. Внутри: DVK Desktop.exe (значок и
# DPI-манифест — desktop/winres), kbengine.exe, kb-listen.exe, kb-extract.exe.
# Помощники — GUI-подсистема (-H windowsgui): окно зовет их через трубы, и
# консоль не мигает. Без подписи кода SmartScreen скажет «неизвестный
# издатель»: «Подробнее → Выполнить в любом случае».
desktop-windows: web
    find desktop/app-ui -mindepth 1 ! -name .keep -delete
    cp -R frontend/dist/. desktop/app-ui/
    cd desktop && go run ./winres -dir build/windows -syso rsrc_windows_amd64.syso -ico build/windows/dvk.ico
    find desktop/setupwin/payload -mindepth 1 ! -name .gitkeep -delete
    cd desktop && GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -tags desktop,production -ldflags "-s -w -H windowsgui -X main.version=$(git describe --tags --match 'v[0-9]*' --always)" -o "setupwin/payload/DVK Desktop.exe" .
    cd desktop && GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -ldflags "-s -w -H windowsgui" -o setupwin/payload/kb-listen.exe ./listenwin
    cd desktop && GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -ldflags "-s -w -H windowsgui" -o setupwin/payload/kb-extract.exe ./extractwin
    GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -ldflags "-s -w" -o desktop/setupwin/payload/kbengine.exe ./cmd/kbengine
    cp desktop/build/windows/dvk.ico desktop/setupwin/payload/dvk.ico
    mkdir -p bin/windows
    cp desktop/rsrc_windows_amd64.syso desktop/setupwin/  # значок DVK и у установщика
    cd desktop && GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -ldflags "-s -w -H windowsgui -X main.version=$(git describe --tags --match 'v[0-9]*' --always)" -o ../bin/windows/DVK-Setup.exe ./setupwin
    find desktop/setupwin/payload -mindepth 1 ! -name .gitkeep -delete
    rm -f desktop/setupwin/rsrc_windows_amd64.syso
    @ls -lh bin/windows/DVK-Setup.exe

# Выпуск окна DVK (#651): сборки Mac и Windows, подписанный манифест, загрузка на
# GitHub. Запускать в СВОЕМ Терминале: ключ подписи — в Связке (спросит доступ),
# наружу уходит только то, что подписано. HEAD должен стоять на теге выпуска, а
# выпуск tag уже существовать (обычный выпуск kb-engine). Канал dvk-latest —
# постоянный выпуск с манифестом, не «latest» (ревью #672). Манифест верится
# 90 дней; продлить без пересборки — just window-renew.
# ponytail: старая пара нужна окнам до #686. Они могут увидеть переходный сбой
# проверки и повторить запрос, пока идет загрузка. После их обновления можно
# убрать публикацию пары, оставив один подписанный файл.
window-release tag:
    @test "$(git describe --tags --exact-match)" = "{{tag}}" || { echo "HEAD не на теге {{tag}}"; exit 1; }
    @git diff --quiet HEAD || { echo "в дереве есть неподтвержденные правки: подписывать нечего"; exit 1; }
    just desktop
    just desktop-windows
    rm -rf dist/window && mkdir -p dist/window/manifest
    just window-mac-archive
    cp bin/windows/DVK-Setup.exe dist/window/DVK-Setup.exe
    go run ./cmd/kbengine release sign --version {{tag}} --out dist/window/manifest darwin-arm64=dist/window/DVK-mac-arm64.zip windows-amd64=dist/window/DVK-Setup.exe
    gh release upload {{tag}} dist/window/DVK-mac-arm64.zip dist/window/DVK-Setup.exe -R VDV001/kb-engine
    gh release view dvk-latest -R VDV001/kb-engine >/dev/null 2>&1 || gh release create dvk-latest --title "DVK window channel" --notes "Манифест последнего окна DVK (подписан ключом владельца). Файлы — в выпуске своего тега." --latest=false -R VDV001/kb-engine
    gh release upload dvk-latest dist/window/manifest/dvk-manifest.json dist/window/manifest/dvk-manifest.json.sig --clobber -R VDV001/kb-engine
    gh release upload dvk-latest dist/window/manifest/dvk-manifest.signed --clobber -R VDV001/kb-engine

# Упаковать и проверить уже собранное окно macOS локально.
window-mac-archive:
    mkdir -p dist/window
    ditto -c -k --keepParent --norsrc --noextattr --noqtn --noacl "bin/{{mac_bundle}}" dist/window/DVK-mac-arm64.zip  # без ._* и xattr: AppleDouble в бандле лишний
    @verify_dir="$(mktemp -d dist/window/.mac-verify.XXXXXX)" || exit; \
      trap 'rm -rf -- "$verify_dir"' EXIT; \
      /usr/bin/ditto -x -k dist/window/DVK-mac-arm64.zip "$verify_dir" && \
      bash scripts/window-arch.sh "$verify_dir/{{mac_bundle}}" && \
      /usr/bin/codesign --verify --deep --strict "$verify_dir/{{mac_bundle}}"

# Продлить срок манифеста последнего окна без пересборки (#651): скачивает манифест
# канала, подписывает заново и кладет обратно.
window-renew days="90":
    rm -rf dist/window-renew && mkdir -p dist/window-renew
    gh release download dvk-latest -R VDV001/kb-engine --dir dist/window-renew --pattern 'dvk-manifest.json*'
    go run ./cmd/kbengine release renew --dir dist/window-renew --valid-days {{days}}
    gh release upload dvk-latest dist/window-renew/dvk-manifest.json dist/window-renew/dvk-manifest.json.sig --clobber -R VDV001/kb-engine
    gh release upload dvk-latest dist/window-renew/dvk-manifest.signed --clobber -R VDV001/kb-engine

# DVK для Android (#622) — bin/android/DVK.apk, TWA над /m/ kb-сервера.
# Запускать в своем Терминале: ключ подписи и пароль — в Связке ключей.
android host="":
    ./scripts/android-build.sh {{host}}

# Окно с инспектором WebKit — bin/kb-inspect.app, не ставится (#505). Для
# разбора, когда кнопка молчит: в kb.log консоли нет. В установленном окне
# инспектора нет намеренно: консоль дала бы любому у незаблокированного Мака
# привязки Go и открытые секреты (ревью #515).
desktop-inspect: desktop
    rm -rf bin/kb-inspect.app
    cp -R "bin/{{mac_bundle}}" bin/kb-inspect.app
    cd desktop && CGO_LDFLAGS="-framework UniformTypeIdentifiers" go build -tags desktop,production,devtools -ldflags "-s -w" -o ../bin/kb-inspect.app/Contents/MacOS/kb .
    /usr/bin/codesign --force --sign - bin/kb-inspect.app
    /usr/bin/codesign --verify --deep --strict bin/kb-inspect.app
    @echo "Закройте установленное окно (⌘Q в меню значка) и откройте bin/kb-inspect.app."
    @echo "Правый клик в любом поле ввода → Inspect Element → Console. После разбора — ⌘Q и снова обычное окно."

# Install DVK Desktop.app into ~/Applications and start it at login (launchd agent)
desktop-install: desktop
    ./scripts/desktop-install.sh

# Check desktop-install.sh in a temp dir with stubbed launchctl (nothing installed)
desktop-install-test:
    ./scripts/desktop-install-test.sh

# Remove the login item and stop the window (the app itself stays)
desktop-uninstall:
    ./scripts/desktop-install.sh --uninstall

# Rebuild desktop/build/icon/icon.icns from icon-1024.png with macOS's own sips
# and iconutil. icon-1024.png is icon.svg rendered at 1024 (any browser; there
# is no SVG renderer in the base system) — rerun this after changing either,
# or `just desktop` keeps shipping the old .icns.
desktop-icon:
    #!/usr/bin/env bash
    set -euo pipefail
    set_dir="$(mktemp -d)/kb.iconset"; mkdir -p "$set_dir"
    for s in 16 32 128 256 512; do
      sips -z $s $s desktop/build/icon/icon-1024.png --out "$set_dir/icon_${s}x${s}.png" >/dev/null
      sips -z $((s*2)) $((s*2)) desktop/build/icon/icon-1024.png --out "$set_dir/icon_${s}x${s}@2x.png" >/dev/null
    done
    iconutil -c icns "$set_dir" -o desktop/build/icon/icon.icns

# Test the desktop module (config, in-process API, path checks)
desktop-test:
    cd desktop && go test ./...

# Run the dashboard server against a catalog
serve catalog:
    go run ./cmd/kbengine serve --catalog {{catalog}}

# Build the container image (tag defaults to kbengine:dev)
docker tag="kbengine:dev":
    docker build -t {{tag}} .

# Run the containerized dashboard against a catalog dir mounted at /data
docker-serve catalog tag="kbengine:dev":
    docker run --rm -p 127.0.0.1:8080:8080 -v {{catalog}}:/data:ro {{tag}} serve --catalog /data/catalog.json --addr :8080 --allow-open

# Tidy modules
tidy:
    go mod tidy

# Install git hooks (lefthook: 18 gates — see scripts/gates/README.md)
hooks:
    lefthook install

# Architectural gates only (DDD/Clean, fast — no build required)
gates:
    ./scripts/gates/arch.sh

# Everything pre-push runs, without pushing
gates-full:
    ./scripts/gates/push.sh

# Возраст новых зависимостей ветки. В хуки не вешается намеренно: нужна сеть, а
# запрос про каждый пакет стоит секунды — в pre-push это отключили бы за неделю.
dep-age:
    ./scripts/gates/dep-age.sh

# Сверка состава выпуска с историей: какие поведенческие коммиты после тега не
# оставили записи в CHANGELOG. Обязательный шаг перед релизом — pre-push стоит
# на машине разработчика и ветку, ушедшую мимо него, уже не догонит.
#   just release-scope v0.22.0
release-scope tag:
    ./scripts/gates/release-scope.sh {{tag}}

# Отрицательный контроль того же гейта на настоящих диапазонах истории.
# Зеленая сверка состава ничего не значит, пока не показано, что гейт краснеет.
release-scope-self-test:
    ./scripts/gates/release-scope.sh --self-test

# Состав CI: что воспроизводится здесь, а что нет (ничего не запускает)
ci-parity:
    ./scripts/gates/ci-parity.sh

# Проверить инструменты, бандл, локальные сокеты и временную связку
qa-preflight:
    python3 scripts/gates/local_qa.py preflight

# Независимый прогон Go без подмены полного гейта
qa-diagnose:
    python3 scripts/gates/local_qa.py diagnose

# Список джоб берется из .github/workflows, а не переписан сюда: подпись
# «same as CI» стояла над рецептом, покрывавшим три джобы из двенадцати.
# ⚠️ Зеленый ответ НЕ равен зеленому CI: terraform, k8s и CodeQL здесь не
# воспроизводятся — гейт называет их вслух.
# Все, что CI проверяет и что можно прогнать здесь
ci:
    python3 scripts/gates/local_qa.py gate
    ./scripts/gates/ci-parity.sh --self-test
    ./scripts/gates/ci-parity.sh --run

# Быстрая проверка перед коммитом. Это НЕ состав CI: смотри `just ci-parity`.
quick: tidy lint test-race cover-gate gates

# Мутационное тестирование одного пакета: подсаживает по одному изменению и
# смотрит, упадет ли набор. Выживший мутант — место, где тесты не проверяют
# ничего, и найти его иначе нельзя: покрытие такие места считает покрытыми.
#
# ⚠️ Коэффициент таймаута обязателен и он НЕ про медленные тесты. Таймаут
# считается от базового прогона (домен — 0,1 с), а каждому мутанту нужна
# пересборка пакета в несколько секунд. Без коэффициента прогон отвечает
# «Timed out: 117, Test efficacy 0.00%» — правдоподобный ноль вместо результата,
# который легко прочитать как «тесты идеальны» или «тесты никуда не годятся».
#
# ⚠️ В CI не вешается намеренно: полторы минуты на ОДИН пакет, а их два десятка.
# Это инструмент для разбора, а не гейт.
#
# Ставится отдельно: go install github.com/go-gremlins/gremlins/cmd/gremlins@latest
# ponytail: коэффициент 300 подобран замером на домене; на пакете с медленными
# тестами он избыточен, и путь наверх — считать его от `go test -count=1`.

# Нагрузочный профиль HTTP: как задержка зависит от числа одновременных
# читателей, от размера каталога и от маршрута. Отвечает на вопрос, которого
# бенчмарки не задают: они меряют одну операцию в одиночку, а здесь — очередь.
#
# В CI не вешается намеренно: числа зависят от машины, и на общих раннерах это
# шум, который научатся игнорировать. Тесты пропускаются без KB_LOAD=1, поэтому
# обычный `go test ./...` их не платит.
#
# ⚠️ Стенд НЕ проверяет: сеть (клиент и сервер в одном процессе), параллельную
# запись, поведение за часы и память под нагрузкой.

# Нагрузочный профиль HTTP (подробности — в комментарии выше)
load:
    KB_LOAD=1 go test ./internal/adapter/httpapi -run TestLoad -v -count=1

# Мутационное тестирование пакета (подробности — в комментарии выше)
mutate PKG="./internal/domain":
    gremlins unleash --timeout-coefficient 300 {{PKG}}

# Прогон всего набора без сети. Устройство и причина — в самом скрипте; здесь
# только вызов, чтобы локальный прогон и CI звали одну и ту же вещь.

# Run the whole suite with no network at all
offline:
    ./scripts/gates/offline.sh

# Self-test of the offline gate
offline-self-test:
    ./scripts/gates/offline.sh --self-test

# Проверить, что гейт на имена людей все еще ловит подсадку
names-self-test:
    ./scripts/gates/no-people-names.sh --self-test
