#!/usr/bin/env bash
# Локальный прогон и CI — два описания одной проверки, и расходятся они молча.
# До этого гейта justfile объявлял `ci: tidy lint test-race cover-gate gates`
# подписью «Full gate, same as CI», проверяя три джобы из двенадцати.
#
# Гейт берет состав CI С ДИСКА (секция jobs: во всех workflow), а таблицу
# соответствий держит у себя — и ругается в ОБЕ стороны:
#   джоба есть, записи нет  → новая проверка приехала в CI мимо локального прогона;
#   запись есть, джобы нет  → локально гоняем то, чего в CI давно не существует.
#
# Джоба, которую здесь воспроизвести нечем, объявляется вслух с причиной, а не
# пропускается молча: «проверять нечем» и «проверено» — разные ответы.
#
# Использование:
#   ci-parity.sh              состав: что воспроизводится, что нет
#   ci-parity.sh --run        то же и выполнить воспроизводимое
#   ci-parity.sh --self-test  проверка проверки: две подсадки, обе обязаны упасть
set -euo pipefail

WORKFLOWS=${CI_PARITY_WORKFLOWS:-.github/workflows}

# Локальный скан trivy повторяет шаг trivy-action в ci.yml: TRIVY_ACTION — его
# закрепленный SHA (v0.36.0), TRIVY_IMAGE — aquasec/trivy:0.70.0 (17.04.2026), та
# версия, которую он ставит (в логе CI: trivy-binary-v0.70.0). Dependabot двигает
# trivy-action сам, поэтому сверка в trivy_scan: SHA в ci.yml другой — отказ с
# просьбой обновить обе строки, а не молчаливое расхождение сканеров.
TRIVY_ACTION=ed142fd0673e97e23eac54620cfb913e5ce36c25
TRIVY_IMAGE=aquasec/trivy@sha256:be1190afcb28352bfddc4ddeb71470835d16462af68d310f9f4bca710961a41e

# Таблица соответствий: "<файл>:<джоба>|<вид>|<пояснение>"
#   local  — воспроизводится здесь, пояснение печатается человеку
#   absent — воспроизвести нечем, пояснение это ПРИЧИНА
#   n/a    — джоба не проверяет изменения (выпуск, автомерж бота)
# Команды живут в run_job ниже: держать их в строке таблицы значило бы
# экранировать кавычки в кавычках при каждой правке.
TABLE=(
	"dvk-chat-windows.yml:chat-windows|absent|нужна Windows для нативной проверки восстановления черновиков, профилей и форматов изображений"
	"ci.yml:build|local|форматирование, линтер, тесты с гонками, порог покрытия 80%, сборка под каждую ОС выпуска"
	"ci.yml:windows-catalog|absent|нужна Windows для нативного прогона TestAdd, блокировок файлов и ротации снимков"
	"ci.yml:home-browser|local|DVK HOME в Chromium, нужен Playwright из frontend/e2e/README.md и доступный loopback"
	"ci.yml:frontend|local|npm ci, oxlint, гейт слоев данных, vitest, сборка бандла"
	"bundle-profile.yml:bundle-profile|local|профиль загрузки при изменении рендера Now, нужен Playwright и loopback"
	"ci.yml:bench|local|бенчмарки горячих путей с -benchmem и проверкой, что хоть один прогнан"
	"ci.yml:dep-age|local|самопроверка гейта возраста и он сам против origin/main"
	"ci.yml:timezones|local|самопроверка матрицы поясов и тесты в UTC+14 и UTC-11"
	"ci.yml:changelog-scope|local|самопроверка гейта журнала и он сам"
	"ci.yml:ci-parity|local|самопроверка этого гейта и сверка состава"
	"ci.yml:arch-map|local|самопроверка валидатора карт и он сам"
	"ci.yml:capabilities|local|самопроверка гейта таблицы возможностей и сверка с README"
	"ci.yml:govulncheck|local|govulncheck по всем пакетам ядра"
	"ci.yml:govulncheck-desktop|local|govulncheck отдельного модуля DVK для Windows и macOS (нужен macOS SDK)"
	"ci.yml:gitleaks|local|gitleaks по всей истории"
	"ci.yml:offline|local|самопроверка гейта прогона без сети и он сам (нужен докер)"
	"ci.yml:docker|local|сборка образа, verify-claims и скан trivy той же версии, что в CI (нужен докер; образ здесь arm64, в CI amd64: модули Go те же, пакеты ОС и размер могут отличаться; без скана — TRIVY_SKIP=1)"
	"ci.yml:terraform|absent|нет opentofu и tflint, а джоба поднимает LocalStack в докере"
	"ci.yml:k8s|absent|нужен kind (только через nix-shell -p kind), джоба поднимает кластер"
	"local-qa.yml:diagnostic|local|независимые проверки ядра и desktop для локальной ОС"
	"codeql.yml:analyze|absent|для Go нужен CodeQL CLI, на машине его нет"
	"codeql.yml:analyze-web|absent|для JavaScript и TypeScript нужен CodeQL CLI, на машине его нет"
	"dependabot-auto-merge.yml:auto-merge|n/a|автомерж обновлений бота, изменения не проверяет"
	"release.yml:goreleaser|n/a|сборка выпуска по тегу"
	"release.yml:docker|n/a|публикация образа выпуска"
	"release.yml:promote|n/a|продвижение стабильного образа по digest"
)

# Джобы читаются с диска: ключи с отступом в два пробела внутри секции jobs:.
# Греп по '^  [a-z-]+:' не годится — под него попадает триггер push: из on:.
jobs_on_disk() {
	local f
	for f in "$WORKFLOWS"/*.yml; do
		[[ -e $f ]] || continue
		awk -v file="$(basename "$f")" '
			/^jobs:/ { inside = 1; next }
			inside && /^[a-zA-Z]/ { inside = 0 }
			inside && /^  [a-zA-Z0-9_-]+:[[:space:]]*$/ {
				gsub(/[ :]/, "", $0); print file ":" $0
			}
		' "$f"
	done
}

lookup() { # печатает "вид|пояснение" или пусто
	local key=$1 row
	for row in "${TABLE[@]}"; do
		[[ ${row%%|*} == "$key" ]] && { echo "${row#*|}"; return 0; }
	done
	return 0 # промах — не ошибка: о нем отчитывается report, назвав джобу
}

# trivy_scan — тот же скан, что шаг trivy-action в ci.yml, без установки пакета:
# образ trivy по digest. До 07.11 скан здесь пропускался, и main три коммита
# (#509–#511) стоял красным на CVE в x/net при зеленом «13 из 13»; govulncheck
# такое не ловит — он смотрит, дошел ли код до уязвимой функции, а trivy — на
# версию модуля. Образ отдается файлом (docker save), а не сокетом: у OrbStack
# /var/run/docker.sock на хосте нет. Файл и кэш — под $HOME: Colima и Lima
# пробрасывают в докер только его, а не /var/folders.
trivy_scan() {
	if [[ ${TRIVY_SKIP:-0} == 1 ]]; then
		echo "  ⚠️ скан trivy пропущен по TRIVY_SKIP=1 — CI на GitHub его сделает"
		return 0
	fi
	if ! grep -q "aquasecurity/trivy-action@$TRIVY_ACTION" "$WORKFLOWS/ci.yml"; then
		echo "✘ trivy-action в ci.yml уже не $TRIVY_ACTION: обновите TRIVY_ACTION и TRIVY_IMAGE в $0" >&2
		echo "  (версия trivy — в логе джобы docker: trivy-binary-vX.Y.Z)" >&2
		return 1
	fi
	mkdir -p "$HOME/.cache/trivy"
	(
		tmp=$(mktemp -d "$HOME/.cache/kbengine-trivy.XXXXXX")
		trap 'rm -rf "$tmp"' EXIT
		docker save -o "$tmp/img.tar" kbengine:ci
		docker run --rm -v "$tmp:/in:ro" -v "$HOME/.cache/trivy:/root/.cache/trivy" "$TRIVY_IMAGE" \
			image --input /in/img.tar --exit-code 1 --ignore-unfixed \
			--severity CRITICAL,HIGH --vuln-type os,library --quiet
	)
}

run_job() {
	case $1 in
	bundle-profile.yml:bundle-profile)
		bash scripts/gates/bundle-profile.sh
		;;
	ci.yml:bench)
		[[ -d frontend/dist ]] || (cd frontend && npm ci && npm run build)
		go test -run '^$' -bench . -benchmem -benchtime 200x ./... | tee /tmp/kbengine-bench.txt
		grep -q "^Benchmark" /tmp/kbengine-bench.txt || { echo "ни один бенчмарк не прогнан"; return 1; }
		;;
	ci.yml:build)
		[[ -d frontend/dist ]] || (cd frontend && npm ci && npm run build)
		[[ -z $(gofmt -l .) ]] || { echo "gofmt: файлы не отформатированы"; return 1; }
		golangci-lint run
		go test -race -coverprofile=coverage.out ./...
		go tool cover -func=coverage.out | awk '/^total:/ {
			total = substr($3, 1, length($3) - 1)
			printf "total coverage: %s%%\n", total
			if (total + 0 < 80.0) { print "coverage below 80% threshold"; exit 1 }
		}'
		./scripts/gates/cross-build.sh --self-test
		./scripts/gates/cross-build.sh
		;;
	ci.yml:home-browser)
		python3 -B -m unittest -v deploy.yandex.test_deploy_lifecycle
		node frontend/e2e/dvk-phone.cjs
		bash scripts/gates/home-browser.sh
		;;
	ci.yml:frontend)
		(cd frontend && npm ci && npx oxlint src && npx vitest run && npm run build)
		./scripts/gates/web-data-layer.sh
		;;
	ci.yml:offline)
		./scripts/gates/offline.sh --self-test
		./scripts/gates/offline.sh
		;;
	ci.yml:dep-age)
		./scripts/gates/dep-age.sh --self-test
		./scripts/gates/dep-age.sh "$(git merge-base origin/main HEAD)"
		;;
	ci.yml:timezones)
		./scripts/gates/tz-matrix.sh --self-test
		local tz
		for tz in Pacific/Kiritimati Pacific/Midway; do
			echo "  TZ=$tz"
			TZ=$tz go test ./... -count=1
		done
		;;
	ci.yml:changelog-scope)
		python3 -B scripts/gates/test_docker_release.py
		./scripts/gates/changelog-scope.sh --self-test
		# Гейт хочет диапазон: в CI это база PR, здесь — точка расхождения с main.
		# Он отвечает «какой путь требует записи» (код 1 — «никакой»), а не
		# «пройдено»: решение то же, что в push.sh — путь назван, а CHANGELOG.md
		# в ветке не тронут. Прямой вызов краснел на ветке без кода (выпуск 0.35.0).
		local base culprit touched
		base="$(git merge-base origin/main HEAD)"
		culprit="$(./scripts/gates/changelog-scope.sh "$base..HEAD" || true)"
		touched="$(git log "$base..HEAD" --format=%s -- CHANGELOG.md | grep -cvE '^docs\(changelog\): релиз' || true)"
		if [ -n "$culprit" ] && [ "$touched" -eq 0 ]; then
			echo "  ✘ ветка меняет поведение (тронут $culprit), но CHANGELOG.md не тронут"
			return 1
		fi
		;;
	ci.yml:ci-parity)
		./scripts/gates/ci-parity.sh --self-test
		;;
	local-qa.yml:diagnostic)
		python3 -B scripts/gates/test_local_qa.py
		python3 -B scripts/gates/local_qa.py diagnose
		;;
	ci.yml:arch-map)
		./scripts/gates/arch-map.sh --self-test
		./scripts/gates/arch-map.sh --commit-warn
		;;
	ci.yml:capabilities)
		./scripts/gates/capabilities.sh --self-test
		./scripts/gates/capabilities.sh
		;;
	ci.yml:govulncheck)
		go run golang.org/x/vuln/cmd/govulncheck@v1.10.0 ./...
		;;
	ci.yml:govulncheck-desktop)
		(
			if [[ $(go env GOHOSTOS) != darwin ]]; then
				echo "  ✘ для desktop-скана с macOS SDK нужен Mac"
				exit 1
			fi
			scan_bin_dir=$(mktemp -d)
			trap 'rm -rf "$scan_bin_dir"' EXIT
			GOBIN="$scan_bin_dir" go install golang.org/x/vuln/cmd/govulncheck@v1.10.0
			cd desktop
			GOOS=windows GOARCH=amd64 CGO_ENABLED=0 "$scan_bin_dir/govulncheck" -tags desktop,production ./...
			GOOS=darwin CGO_ENABLED=1 "$scan_bin_dir/govulncheck" -tags desktop,production ./...
		)
		;;
	ci.yml:gitleaks)
		gitleaks git --no-banner --redact --exit-code 1 .
		;;
	ci.yml:docker)
		docker build -t kbengine:ci .
		# verify-claims — как в ci.yml: размер файловой системы контейнера, а не
		# docker images. Образ здесь arm64, README называет amd64: 07.11 вышло 18.3
		# против 18.6 MB, в допуске гейта.
		cid="$(docker create kbengine:ci)"
		bytes="$(docker export "$cid" | wc -c)"
		docker rm "$cid" >/dev/null
		./scripts/gates/verify-claims.sh --self-test
		VERIFY_IMAGE_MB="$(awk -v b="$bytes" 'BEGIN{printf "%.1f", b/1048576}')" ./scripts/gates/verify-claims.sh
		trivy_scan
		;;
	*)
		echo "run_job: нет команды для $1" >&2
		return 1
		;;
	esac
}

report() { # печатает состав; код 1, если таблица разошлась с диском
	local disk key kind note failed=0
	disk=$(jobs_on_disk)
	local -a local_jobs=() absent_jobs=() na_jobs=() unknown=()
	while read -r key; do
		[[ -z $key ]] && continue
		local entry
		entry=$(lookup "$key")
		if [[ -z $entry ]]; then
			unknown+=("$key")
			continue
		fi
		kind=${entry%%|*}
		note=${entry#*|}
		case $kind in
		local) local_jobs+=("$key|$note") ;;
		absent) absent_jobs+=("$key|$note") ;;
		n/a) na_jobs+=("$key|$note") ;;
		esac
	done <<<"$disk"

	local n_files
	n_files=$(find "$WORKFLOWS" -maxdepth 1 -name '*.yml' | wc -l | tr -d ' ')
	echo "состав CI взят с диска: $WORKFLOWS — файлов $n_files, джоб $(echo "$disk" | grep -c . || true)"

	# Прогон отличается от CI не только составом джоб, но и тем, ЧЕМ он их гонит.
	# CI ставит Go по GO_VERSION с check-latest, то есть свежайший патч; локальная
	# цепочка живет своей жизнью, и govulncheck здесь краснее не из-за кода.
	local go_local ci_spec
	go_local=$(go version 2>/dev/null | awk '{print $3}')
	ci_spec=$(awk -F'"' '/GO_VERSION:/ {print $2; exit}' "$WORKFLOWS/ci.yml" 2>/dev/null)
	if [[ -n $go_local ]]; then
		echo "инструменты: локально $go_local · CI ставит последний патч ${ci_spec:-?} (check-latest)"
		# Разница в патче — не косметика: 19.08 локальный go1.26.5 давал шесть
		# достижимых уязвимостей stdlib, а CI на свежем патче был зеленым. Пока
		# отставание не названо, оно читается как «у меня что-то краснеет».
		# Спрашиваем go.dev, а не держим список в скрипте: список устареет.
		# Ответ забирается целиком, и только потом разбирается. Конвейер
		# curl | awk с ранним exit валит curl по SIGPIPE, а pipefail делает из
		# этого падение всего гейта — проверено, код 23 при нормальном на вид выводе.
		local body latest
		body=$(curl -sf -m 5 "https://go.dev/dl/?mode=json" 2>/dev/null || true)
		latest=$(printf '%s' "$body" |
			awk -v br="${ci_spec:-}" '
				found { next }
				/"version": "go/ {
					v = $2; gsub(/[",]/, "", v)
					if (br == "" || index(v, "go" br ".") == 1) { print v; found = 1 }
				}' || true)
		if [[ -z $latest ]]; then
			echo "  (свежесть патча не проверена: go.dev не ответил)"
		elif [[ $latest != "$go_local" ]]; then
			echo "  ⚠️ вышел $latest — локальная цепочка отстает, govulncheck здесь краснее, чем в CI"
		fi
	fi
	echo
	echo "воспроизводится локально — ${#local_jobs[@]}"
	local row
	for row in "${local_jobs[@]}"; do printf "  %-24s %s\n" "${row%%|*}" "${row#*|}"; done
	echo
	echo "воспроизвести нечем — ${#absent_jobs[@]}"
	for row in "${absent_jobs[@]}"; do printf "  %-24s %s\n" "${row%%|*}" "${row#*|}"; done
	echo
	echo "изменения не проверяют — ${#na_jobs[@]}"
	for row in "${na_jobs[@]}"; do printf "  %-36s %s\n" "${row%%|*}" "${row#*|}"; done

	if ((${#unknown[@]})); then
		echo
		echo "❌ джоба есть в CI, а в таблице ci-parity.sh ее нет — ${#unknown[@]}:"
		for row in "${unknown[@]}"; do echo "    $row"; done
		echo "   Допишите строку в TABLE: воспроизводима — с командой в run_job,"
		echo "   иначе видом absent и причиной."
		failed=1
	fi

	# Обратная половина: запись живет, а джобы уже нет. Без нее локальный прогон
	# годами гонял бы то, чего в CI не существует, и молчал об этом.
	local stale=()
	for row in "${TABLE[@]}"; do
		key=${row%%|*}
		grep -qx "$key" <<<"$disk" || stale+=("$key")
	done
	if ((${#stale[@]})); then
		echo
		echo "❌ в таблице есть запись, а джобы в CI нет — ${#stale[@]}:"
		for row in "${stale[@]}"; do echo "    $row"; done
		failed=1
	fi

	if ((failed == 0 && ${#absent_jobs[@]} > 0)); then
		echo
		echo "⚠️ зеленый локальный прогон НЕ равен зеленому CI:"
		echo "   ${#absent_jobs[@]} джобы здесь не проверялись вовсе."
	fi
	return $failed
}

self_test() {
	local work
	work=$(mktemp -d)
	# shellcheck disable=SC2064
	trap "rm -rf '$work'" RETURN
	cp "$WORKFLOWS"/*.yml "$work"/

	# Подсадка 1: в CI приехала джоба, которой нет в таблице.
	printf '\n  surprise:\n    runs-on: ubuntu-latest\n' >>"$work/ci.yml"
	# Вывод забирается в переменную, а не идет в grep по конвейеру: при pipefail
	# кодом конвейера станет код падающего гейта, и проверка «назвал ли он джобу»
	# провалится ровно тогда, когда гейт сработал правильно.
	local out
	out=$(CI_PARITY_WORKFLOWS=$work "$0" 2>&1) && {
		echo "self-test: новая джоба в CI не замечена — гейт не работает" >&2
		return 1
	}
	if ! grep -q "surprise" <<<"$out"; then
		echo "self-test: гейт упал, но не назвал джобу surprise" >&2
		return 1
	fi
	echo "  ✓ подсадка 1: новая джоба в CI названа"

	# Подсадка 2: джоба из CI исчезла, запись в таблице осталась.
	cp "$WORKFLOWS"/*.yml "$work"/
	awk '/^  gitleaks:/{skip=1} skip && /^  [a-zA-Z0-9_-]+:[[:space:]]*$/ && !/^  gitleaks:/{skip=0} !skip' \
		"$WORKFLOWS/ci.yml" >"$work/ci.yml"
	out=$(CI_PARITY_WORKFLOWS=$work "$0" 2>&1) && {
		echo "self-test: исчезнувшая джоба не замечена — проверена лишь одна половина" >&2
		return 1
	}
	if ! grep -q "ci.yml:gitleaks" <<<"$out"; then
		echo "self-test: гейт упал, но не назвал исчезнувшую джобу" >&2
		return 1
	fi
	echo "  ✓ подсадка 2: исчезнувшая джоба названа"
	echo "self-test пройден: обе половины сверки работают"
}

case ${1:-} in
--self-test) self_test ;;
--run)
	report
	echo
	echo "── выполняю воспроизводимое ──"
	# Список забирается в массив ДО цикла, а stdin каждой джобы закрыт. Иначе
	# первая же команда, читающая stdin, съедает остаток списка: прогон молча
	# обрывался после govulncheck и возвращал ноль, не тронув gitleaks и docker.
	planned=()
	while read -r key; do
		[[ -z $key ]] && continue
		entry=$(lookup "$key")
		[[ ${entry%%|*} == local ]] && planned+=("$key")
	done < <(jobs_on_disk)

	ran=0
	for key in "${planned[@]}"; do
		echo
		echo "▶ $key"
		run_job "$key" </dev/null
		# Не ((ran++)): постинкремент возвращает СТАРОЕ значение, на нуле это код 1,
		# и set -e убивает прогон после первой же джобы.
		ran=$((ran + 1))
	done

	# Отчет об успехе обязан совпасть с планом. Прогон, оборвавшийся на середине,
	# и прогон, прошедший целиком, снаружи выглядят одинаково — пока их не сверить.
	if ((ran != ${#planned[@]})); then
		echo
		echo "❌ выполнено $ran из ${#planned[@]} — прогон оборвался, зеленым его считать нельзя"
		exit 1
	fi
	echo
	echo "✓ выполнено $ran из ${#planned[@]} локальных джоб; невоспроизводимые перечислены выше"
	;;
*) report ;;
esac
