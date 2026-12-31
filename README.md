# kb-engine

Data-agnostic knowledge-base engine in Go. It loads a catalog of entries
(articles, notes, creations), runs lifecycle and stewardship audits, finds
duplicates, ingests new entries, computes analytics, and serves an embedded
React dashboard — all from a single static binary.

The engine is data-agnostic: the catalog path is passed by flag, so it works
with any knowledge base. No personal data lives in this repository.

Built with TDD + DDD + Clean Architecture. Design notes:
[docs/adr/0001-architecture.md](docs/adr/0001-architecture.md).

## Features

- **Catalog model** — entries with typed value objects (verdict, read-state,
  publish-stage, lifecycle, category) and enforced invariants.
- **Audits** — outdated candidates (keyword + skip-unavailable), canonical
  candidates (by reference count), canonical health, supersession integrity,
  age (Habr articles older than 18 months).
- **Duplicate detection** — exact-URL and normalized-title grouping.
- **Inbox ingestion** — map bot-collected articles into the catalog with
  deduplication and a faithful, non-lossy writer.
- **Analytics** — growth over time, category sizes, plus an optional curated
  semantic layer (patterns / gaps / contradictions / manifesto).
- **Changelog** — parse a Keep-a-Changelog `CHANGELOG.md` into structured JSON.
- **Dashboard** — embedded React + Vite SPA (Dashboard, Archives, Analytics,
  Projects, Now, Team, Finances, Health, About), served live by the binary.
  `Audits` and `Duplicates` merged into `Health` in 0.5.0; `Summary` became
  `About`.
- **Entry editing** — `set` changes lifecycle, verdict, tags, versions and links
  in place, keeping fields the domain does not model untouched.
- **Own artefacts** — `add` puts a standard, a write-up or a draft into the
  catalog. Such an entry has no address on the internet: it is identified by the
  file it lives in, and that file is what the dedup keys on.
- **Terminal UI** — `tui` opens the same catalog in the terminal: type to filter,
  arrows to move, Enter for the entry card. With `--ledger` it also opens the
  finances screen on `Tab`, where `a` records an expense and `i` an income
  through the same use case `fin add` writes with, and `q` takes the whole entry
  as one line. Add `--from` and `s` carries the rows over to the workbook — the
  same sync `fin sync` runs — while `b` shows what each account holds and records
  a new balance, the same write `fin balance` performs. It reads through the same
  use case the dashboard does, so the two surfaces cannot disagree.
- **DVK window** (`desktop/`, `just desktop-install`) — a macOS window over the
  same engine: search across the base, folders, Google Drive and kb servers, plus
  a chat over your documents (ADR-0006): a small local model gets the documents
  the window finds, a strong one searches and reads them itself. Answers stream,
  can be read aloud (macOS voices or cloud voices via Vercel AI Gateway) and asked
  by voice (hold, toggle or hands-free); chats can be renamed (double-click a
  title). The context ring is always in the input
  row; when a question would not fit the model's context, the window offers to
  fold the old part of the chat into a summary (the file keeps every message,
  nothing is folded without your consent). **«Что DVK помнит обо мне»** (ADR-0007)
  is a portrait of the person the chat starts from: facts by section, added by
  hand, found after an answer or offered by the model — new ones wait for your
  approval. It lives in a folder of your choice (0600) or on your kb server
  (`GET/PUT /api/portrait`, versioned by ETag). With a cloud model the approved
  portrait goes to its provider with every chat; the window says so. An unsent
  question is kept as a draft per chat (0600, next to the history) and comes
  back after a restart. The
  **Finances** module can keep a private journal on this computer. Choose
  **«Начать учет на этом компьютере»** in Settings → Window and add an expense
  or income with **«Операция»**. The window starts the bundled engine when you
  open the journal. Advanced finance settings also support a kb server in
  Sources or a manually started local `kbengine serve`.
  On a fresh profile, **«Добавить папку»** opens the system picker and guides you
  through indexing to the first search. If a source fails, search keeps the
  results it already found and offers **«Повторить»**. **«Искать везде»** clears
  the current tab and filter while keeping the query.
  In **«Маркеты»**, a read-only Yandex Market connection shows orders by date
  and current stock by warehouse. Chat can use the store summary after you
  enable access for that store. **Wildberries** has separate views for orders,
  stock, and a sales funnel forecast. The available reports depend on the token
  type and permissions. See the [Wildberries workflow](docs/dvk-user-workflows.md#открыть-отчеты-wildberries).
  In **Ozon → Магазин**, importing a cost table shows which prices changed and
  which rows need fixing. Use **«Последний отчет импорта»** or the report number
  to reopen the result after restarting DVK.
  In **Ozon → Реклама**, **«История наблюдений»** shows local bid snapshots and
  daily SKU results. Choose one day when loading statistics to add a daily result.
  The **Help** module explains window workflows, keyboard shortcuts, and
  terminal commands. Search by task («записать доход», «конкурентная ставка»).
  Enter copies the selected command.
  **Доступы** keeps logins to your products: the card (product, environment,
  address, login) in `credentials.json` next to the window's settings, the
  password only in the macOS Keychain, shown or copied after Touch ID;
  `kbengine creds` does the same from the terminal, and the MCP tool
  `search_access` gives an agent the card without the password or the note.
  **Браузер** drives your own Chrome, Brave, Edge or Chromium inside the window
  (`kbengine browser serve`, DevTools protocol), and **Доступы** also keeps
  machines (ssh hosts) with a project scan. **Memory** (ADR-0008) has two
  layers (`kbengine memory`: a hot `HOT.md` of rules and a cold layer) with a
  health score that drops when nobody reviews it. Settings → **Хранилище** shows
  what takes disk space and clears each item on its own. The
  **Артефакты** search tab (always next to the main ones) gathers the iterations of one document (docx, pptx, xlsx, pdf)
  from the window's folders into a family, oldest first, each version saying
  what was added or removed since the previous one; a byte-identical copy is
  shown as a duplicate, and files are never changed. Each version takes your
  note and an «актуальная» badge, two versions open side by side with the
  differing lines marked, and a button asks the model (with your consent, only
  the differing lines leave) to draft the note. The chat and the MCP tools
  `search_versions` / `open_version` read the same families, and the chat can
  offer a result as a new iteration: a new docx next to the others, only after
  you confirm, never over an existing file (not for a document with a version
  longer than the model reads at once — the model says so instead of saving a
  cut text). The version buttons take a palette, a border style and an
  animation in Оформление → Артефакты.
  **Статистика** shows the model calls the window made — a feed, an activity
  map and money at the gateway's own prices, with a spend limit you set and the
  month's spend by chat (the dearest chats and their share; a chat opens its
  Journal, and a costly one offers to open it and compress; image calls of
  your own model are a line of their own). **Chat models:** a main and a second
  model — a hint line above the field advises one by rules (no model call),
  every answer is signed with the model that wrote it; Settings → Чат и модель
  also connects **your own image model** (a gateway address, a model name, the
  key in the Keychain; you top the balance up yourself) that draws the card
  infographic in Маркеты. The **phone** (the PWA over the mailbox, an Android
  app, a Windows window) shows the window's chats and lets you pick the model
  and the sources for its turns. The window **updates itself**: it checks a
  release signed with the owner's ed25519 key (a manifest with an expiry, the
  file's sha256) at start and daily, offers «обновить до …», and installs on
  your click — `just window-release <tag>` publishes it, `just window-renew`
  extends the manifest without a rebuild. When a
  button in the
  window stays silent, `just desktop-inspect` builds `bin/kb-inspect.app` with
  the WebKit inspector (right-click in any input → Inspect Element); the
  installed window has no inspector on purpose.
- **Link drift** — `drift` checks whether the catalog's urls are still alive,
  records the verdict, and can replace an address with the canonical one from a
  redirect. Its report starts with what it did **not** check.

## DVK user workflows

See the [v0.51.2 changelog](CHANGELOG.md#0512--2026-12-07) for direct Ozon seller prices and the niche selector.
See the [v0.51.1 changelog](CHANGELOG.md#0511--2026-12-07) for Ozon niche selection, draft references and saved costs.
See the [v0.51.0 changelog](CHANGELOG.md#0510--2026-12-06) for the Ozon product draft workflow and CPC report reconciliation.
See the [v0.50.3 changelog](CHANGELOG.md#0503--2026-12-06) for PDF search refresh and connection card improvements.
See the [v0.50.2 changelog](CHANGELOG.md#0502--2026-12-06) for journal refresh, the local journal folder and price-cache feedback.
See the [v0.50.1 changelog](CHANGELOG.md#0501--2026-12-06) for finance entry and file history updates.
See the [v0.50.0 changelog](CHANGELOG.md#0500--2026-12-06) for the file, help, Ozon and MCP changes.

Use the built-in **«Справка»** to find instructions by task. See the
[DVK workflow guide](docs/dvk-user-workflows.md) for step-by-step help with
documents, chat, file copies, finance and Ozon reports. The
[KB reference by surface](docs/kb-surface-guide.md) lists desktop modules, web
tabs, phone screens, CLI commands and MCP tools with their settings and recovery steps.

Если сервис недоступен при включенном VPN, откройте [проверку сети и настройку маршрутов DVK Desktop](docs/dvk-desktop-network.md).

## Status

Каждая возможность помечена честным статусом. Источник таблицы один — срез
`Capabilities()` в движке; та же таблица на вкладке About (`/api/capabilities`),
а гейт `scripts/gates/capabilities.sh` не дает README разойтись с источником.

| Возможность | Статус | Замечание |
|---|---|---|
| Каталог знаний | ✅ stable | Записи, категории, статусы жизненного цикла; аудит целостности. |
| Поиск: подстрока, транслитерация, опечатки, словарь | ✅ stable | Четыре слоя в одном usecase; терминал и веб отвечают одинаково. |
| Смысловой слой поиска | ⚠️ experimental | Векторы от внешней службы; закрывает единичные запросы, не все. |
| Финансовый учет | ✅ stable | Журнал + xlsx в шаге; балансы, отчеты, проверка написаний. |
| Терминальный интерфейс (TUI) | ✅ stable | Второй равноправный интерфейс поверх того же usecase. |
| Веб-витрина | ✅ stable | Дашборд, карты архитектуры, артефакты базы через /kb/. |
| Метрики Prometheus | ✅ stable | Формат текста без клиентской библиотеки; /metrics. |
| Профилировщик pprof | ✅ stable | Под флагом, на своем слушателе; выключен по умолчанию. |
| Разбивка ответа (Server-Timing) | ✅ stable | Шаги запроса в заголовке; выключено по умолчанию. |
| Развертывание в Kubernetes и Helm | ⚠️ experimental | Манифесты и чарт написаны; нагрузка и многоузловость не проверены. |
| Хранилище каталога в S3 (Terraform) | ⚠️ experimental | Проверено на LocalStack и versitygw (до октября 2026 на MinIO); настоящий AWS не прогонялся. |
| MCP-сервер над каталогом | ⚠️ experimental | Отдельный бинарь kbengine-mcp; подключен в Claude Code, все три инструмента вызваны из живого агента. |

## Quick start

Released binaries and the container image are self-contained — the dashboard is
already inside them. Building **from source** needs Node as well as Go: the
bundle is a build artifact, so it is not kept in the repository.

```sh
# Build the dashboard bundle (needs Node; repeat after frontend/ changes)
just web

# Build the binary — go:embed folds the bundle into it
just build            # or: go build -o bin/kbengine ./cmd/kbengine

# Serve the dashboard against a catalog
./bin/kbengine serve --catalog path/to/catalog.json
# → open http://localhost:8080
```

## Commands

```
kbengine serve        --catalog X [--analytics-config Y] [--ledger L --from W] [--changelog C]
                      [--now N] [--team T] [--projects P] [--media DIR] [--addr HOST:PORT]
                      [--token-file F] [--tls-cert C --tls-key K] [--allow-open]
kbengine add          --catalog X --title T --category C --file PATH [--description D] [--tags T]
                      [--version SEMVER] [--lifecycle L] [--source S]
kbengine tui          --catalog X [--ledger L] [--from WORKBOOK]
kbengine audit        --catalog X [--check outdated|canonical|canonical-health|supersession|integrity|versions|batch|links|age|all]
kbengine dedup        --catalog X
kbengine drift        --catalog X [--apply] [--update-urls] [--limit N] [--delay D] [--timeout T]
kbengine migrate      <versions|urls> --catalog X [--apply]
kbengine set          --catalog X --ids 1,2,3 [--lifecycle V] [--verdict V] [--add-tag T] [--remove-tag T]
                      [--related IDS] [--version SEMVER | --revision N] [--file PATH] [--url ADDR]
                      [--notes N] [--author A] [--title T] [--description D] [--supersedes ID]
kbengine inbox        --catalog X --inbox DIR [--processed DIR]
kbengine audit-tasks  --catalog X [--json] < tasklist
kbengine changelog    --in CHANGELOG.md --out changelog.json
kbengine fin          <import|add|balance|list|report|sync> [flags]
kbengine version
```

`set` is the only command that edits existing entries. It rewrites them member by
member in the order the file already has, so fields the domain does not model are
carried through untouched, and it applies either every id or none — a typo in one
id of fifty leaves the catalog exactly as it was:

```sh
kbengine set --catalog X --ids 809,1087 --lifecycle outdated
kbengine set --catalog X --ids 42 --add-tag go,harness --remove-tag old
kbengine set --catalog X --ids 42 --related 469,478      # --related= clears the list
kbengine set --catalog X --ids 42 --file notes/2026-08-01_x.md --url=   # move a path out of url
```

`--title`, `--description` and `--supersedes` describe a single entry and refuse
several ids: a title written to fifty entries at once is not an edit anyone
meant. `--notes` and `--author` may be set on a group.

An empty string means "the flag was not passed", never "clear the field": a
forgotten flag must not wipe data. Clearing is a separate instruction — `--url=`
and `--related=` — and it conflicts with setting the same field.

`--check links` is deliberately **not** part of `--check all`. With hundreds of
entries never checked, its output would bury the handful of real findings; `all`
prints a one-line summary and names the command instead.

`--check integrity` reports links that point nowhere: a `related_ids` value with
no such entry, or one pointing at itself. Neither shows up on any screen — a
broken link simply does not draw.

### Access from the network (`serve --token-file`)

`serve` binds `127.0.0.1` by default. An address the network can reach needs a bearer
token **and** TLS, or the server refuses to start: without the token anyone on the
network reads the catalog (and, with `--ledger`, the finances); without TLS the token
crosses the network in clear text. With `--token-file` every request, pages and
`/metrics` included, needs the token in `X-KB-Token` or `Authorization: Bearer <token>` and
gets 401 otherwise (the window and the MCP server send `X-KB-Token`: Yandex Serverless
Containers strip `Authorization` and check a Bearer in it as their own IAM token);
`/healthz` and `/readyz` stay open for probes (`/readyz` without a token answers with the
status code only). The token is for API clients — the kb-desktop window and the MCP server.
A browser cannot send it, and the check applies to every request wherever it comes from, so
the web dashboard needs a second `serve` **without** a token bound to loopback on the same
host, reached through an SSH tunnel (`ssh -L 8080:127.0.0.1:8080 host`). `--pprof` is refused
on anything but loopback: heap dumps carry the token and the data.

The token file must belong to this user or root, must not be writable by the group or
readable by others, and holds 32–4096 printable ASCII characters. In Kubernetes mount it
from a Secret with `defaultMode: 0440` and the pod's `fsGroup`, which these rules allow.

The token is read from a file, never a flag (a flag's value shows in `ps`). The file
must be readable by its owner only, and the token at least 32 characters:

```sh
mkdir -p ~/.config/kbengine
(umask 077; openssl rand -base64 33 | tr -d '\n' > ~/.config/kbengine/token)
```

**On this Mac, for another machine on the VPN.** Serve TLS directly; the client
must trust the certificate:

```sh
kbengine serve --catalog ~/kb/catalog.json --addr 10.8.0.1:8443 \
  --token-file ~/.config/kbengine/token --tls-cert cert.pem --tls-key key.pem
```

Kept running by launchd the same way `just desktop-install` keeps the window: a
plist in `~/Library/LaunchAgents` with these arguments and `KeepAlive`.

**On a VPS or in Yandex Cloud, behind a reverse proxy.** The proxy holds the
certificate (Caddy gets one from Let's Encrypt by itself); `serve` stays on loopback
and still checks the token. **The token is the only guard here**: the server cannot see
the proxy, so `serve` without `--token-file` behind a public proxy serves the catalog (and,
with `--ledger`, the finances) to anyone — the startup line says `token off`:

```sh
kbengine serve --catalog /srv/kb/catalog.json --addr 127.0.0.1:8080 \
  --token-file /etc/kbengine/token
```

```caddy
kb.example.ru {
	reverse_proxy 127.0.0.1:8080
}
```

**In a container** the bind has to be open (`--addr :8080`) and the platform, an
ingress or `docker run -p 127.0.0.1:8080:8080`, decides who reaches it. That is said
out loud with `--allow-open`; the Kubernetes and Helm manifests carry it.

### MCP server (`kbengine-mcp`)

A separate binary for coding agents over MCP (stdio). The catalog tools
`search_catalog`, `get_entry`, and `stats` use the same catalog as the dashboard
and TUI. Access-card and machine metadata and the memory tools are also
registered by default. See the [MCP reference](docs/kb-surface-guide.md#mcp-для-агента)
for file tools, permissions, and recovery steps.

```jsonc
// ~/.claude.json or another MCP client config
{
  "mcpServers": {
    "kb": {
      "command": "kbengine-mcp",
      "args": ["--catalog", "/path/to/catalog.json"]
    }
  }
}
```

It ships in the same release archives as `kbengine`: apart they would drift into
different versions, and "search answers differently over here" would become a
question with no answer.

Two deliberate limits, both measured rather than assumed. The MCP SDK adds
~4 MB, so this is a separate binary — `kbengine` itself is byte-for-byte
unchanged by it, and a stdio server is pointless inside the dashboard image.
File search requires `--files-config`. Catalog tools publish the catalog
projection. The separate tools for access cards and machines return metadata,
and the memory tools work with the configured memory store.

Add `--runlog-metadata-only` to the MCP server arguments to record each tool's
name, timing, and outcome without its raw arguments. The dashboard still shows
the call, with an empty query field. This flag applies to new MCP calls.
The journal is append-only and has no automatic expiration. Existing entries,
including their arguments, remain in the journal when you enable the flag.
Set `KBENGINE_RUNLOG` to select a separate journal if needed.

#### Files on this machine (`--files-config`)

```jsonc
"args": ["--catalog", "/path/to/catalog.json",
         "--files-config", "/Users/you/Library/Application Support/kb-desktop/config.json"]
```

The flag adds file search, file and version cards, and document reading over
the folders in the window's `config.json`. It also enables discovery of scoped
actions for Google Drive and copy planning. Check the selected sources and
permissions before passing a window profile to an agent. The file adapter
observes `exclude` and filters secret-looking files and tool folders.
`read_file` returns up to 20,000 runes at a time with `next_offset`. For PDF
citations, use `describe_file` and `read_pdf_page` with a checked revision and
page number.
The window reprocesses older OCR entries to bind extracted text to the file's
SHA-256 digest. The page reader can read the selected PDF revision while this
runs.


MCP builds a file index on the first `search_files` call and waits for it for
up to 10 seconds. A new process or a changed folder scope builds from verified
folders. While the scope stays current, the active index is refreshed every
10 minutes, so recently written files may take time to appear. After 15
minutes without searches MCP drops the index from memory. Direct file reading
works without loading the search index. Local file search, reads and version tools verify the current
folder scope, permissions and directory identity before returning a result.
After a change, search can ask the client to retry while the authorized index
is rebuilt. If the configuration cannot be read, local file results are withheld.
`~/` in the `--files-config` path is expanded.

## Stack

Go 1.27 · standard library · React + Vite + Tailwind · golangci-lint v2.15 · just ·
GitHub Actions CI.

## Development

```sh
just             # list recipes
just test        # unit tests
just test-race   # with the race detector
just lint        # golangci-lint
just cover       # coverage summary
just cover-gate  # fail if total coverage drops below 80%
just hooks       # install git hooks (gitleaks + Conventional Commits)
just web         # rebuild the embedded frontend after UI changes
just docker      # build the container image (kbengine:dev)
just ci          # full gate (tidy + lint + race tests + coverage gate)
```

### Docker

The image is a ~20.4 MB distroless/static binary with the dashboard embedded.
(Measured, not estimated: the uncompressed filesystem of the image, `docker export`
of a container piped to `wc -c` — the same measure CI's `verify-claims` gate uses.
It grew with the dashboard — the figure was ~9 MB while the SPA was a fraction of
its current size — by ~0.15 MB with file search, PR #371, and to 20.4 MB with the
phone mailbox and the phone page with its fonts, PR #636.)
The catalog is runtime data, so mount it and pass `--catalog`:

```sh
# Pull a released multi-arch image from GHCR...
docker run --rm -p 127.0.0.1:8080:8080 -v "$PWD/data:/data:ro" \
  ghcr.io/vdv001/kb-engine:latest serve --catalog /data/catalog.json --addr :8080 --allow-open

# ...or build it locally:
just docker
docker run --rm -p 127.0.0.1:8080:8080 -v "$PWD/data:/data:ro" \
  kbengine:dev serve --catalog /data/catalog.json --addr :8080 --allow-open
```

After GoReleaser succeeds, a tag like `v0.52.0` publishes a full-version
`linux/amd64` + `linux/arm64` image to `ghcr.io/vdv001/kb-engine`.
Prereleases get only their full version (for example `0.52.0-rc.1`).
Only the highest stable Git tag can promote its published digest to
`MAJOR.MINOR` and then `latest`. Rerunning that version may refresh both aliases.
Older reruns publish only the exact version, even if a newer stable tag failed.
Malformed tags and versions with build metadata do not publish images.

Promotion starts only after both release jobs succeed. It uses the exact
multi-platform digest returned by the build. The registry writes are separate.
If promotion stops after the minor alias changes, check both aliases and rerun
the promotion job for the newest stable version to reconcile them. A failed
minor write stops promotion before the command for `latest`.

The server exposes `GET /healthz` (liveness, always 200) and `GET /readyz`
(readiness, 503 until the catalog loads) for container/orchestrator probes.

Hooks require [`lefthook`](https://github.com/evilmartians/lefthook) and
[`gitleaks`](https://github.com/gitleaks/gitleaks) on `PATH`. CI also runs
gitleaks and enforces the coverage gate independently.

## Architecture (Clean Architecture)

```
cmd/kbengine        CLI: flags → use case → output (no business logic)
internal/domain     entities / value objects with invariants (no I/O)
internal/usecase    scenarios + repository interfaces (DIP)
internal/adapter    catalog JSON, HTTP API, parsers, report rendering
frontend/           React dashboard, embedded into the binary via go:embed
```

## License

AGPL-3.0-or-later. See [LICENSE](LICENSE).

The engine is free to run, modify and self-host. AGPL adds one condition that
matters here: if you run a modified version as a network service, the people
using that service are entitled to its source. For a knowledge base that is the
point — improvements to it should reach the people whose knowledge it holds.

A commercial licence is available for organisations that cannot accept those
terms — see [COMMERCIAL-LICENSE.md](COMMERCIAL-LICENSE.md).

Releases up to and including `v0.3.0` were published under MIT. That grant is
irrevocable for those versions: anyone who obtained them under MIT keeps MIT
terms for that code. The change applies from `v0.4.0` onward.
