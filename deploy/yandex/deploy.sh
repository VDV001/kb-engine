#!/usr/bin/env bash
# Выкатывает kbengine serve --tenants в Yandex Cloud: Serverless Container
# перед приватным бакетом с базами людей. Повторный запуск создает
# недостающее, приводит защиту существующего к описанию и выкатывает новую
# ревизию из текущего коммита.
#
#   BUCKET=<бакет> deploy/yandex/deploy.sh            выкатить
#   BUCKET=<бакет> deploy/yandex/deploy.sh --verify   только проверить живое
#
# FOLDER — каталог облака (по умолчанию kb-engine), YC — путь к yc.
# PROBE_TOKEN_FILE — файл 0600 со своим токеном: --verify тогда проверяет и
# вход (200 по X-KB-Token), а не только отказы.
# Устройство и почему оно такое: deploy/yandex/README.md.
#
# ponytail: идемпотентность написана руками (idof, bind, приведение свойств
# ниже) — потолок: каждое новое свойство ресурса чинится отдельной строкой.
# Путь апгрейда — модуль tofu с провайдером yandex рядом с deploy/terraform,
# и --verify станет `tofu plan` с пустым диффом.
set -euo pipefail

YC="${YC:-yc}"
FOLDER="${FOLDER:-kb-engine}"
BUCKET="${BUCKET:?BUCKET: имя бакета с базами людей}"
TZ_NAME="${TZ_NAME:-Asia/Yekaterinburg}"
# KB_ANDROID_APP — «пакет:отпечаток» приложения Android (печатает just android):
# сервер отдает /.well-known/assetlinks.json, и DVK на Android открывается во весь
# экран. Пусто — 404, приложение работает в окне Chrome. Отпечаток один: запятая
# в значении разорвала бы --environment.
KB_ANDROID_APP="${KB_ANDROID_APP:-}"
[[ "$KB_ANDROID_APP" != *,* ]] || { echo "KB_ANDROID_APP: один отпечаток, без запятых" >&2; exit 2; }
# KB_PUSH_CONTACT — контакт сервера для сервисов push (VAPID): mailto:адрес или
# https://сайт. Задан — телефоны получают «Компьютер ответил»; ключ VAPID сервер
# создает сам в бакете (auth/vapid.json). Пусто — push выключен.
KB_PUSH_CONTACT="${KB_PUSH_CONTACT:-}"
[[ -z "$KB_PUSH_CONTACT" || "$KB_PUSH_CONTACT" =~ ^(mailto:|https://)[^,]+$ ]] || { echo "KB_PUSH_CONTACT: mailto:… или https://…, без запятых" >&2; exit 2; }
# KB_MONIUM_PROJECT и KB_MONIUM_SECRET — ошибки сервера уходят в Monium (#440).
# Проект — идентификатор вида folder__<id каталога>; секрет — id записи Lockbox с
# API-ключом (ключ `api_key`, scope yc.monium.logs.write, сервисный аккаунт с ролью
# monium.telemetry.writer). Ключ в окружение не кладется: платформа достает его из
# Lockbox сама, поэтому сервисному аккаунту kb-server нужна роль lockbox.payloadViewer
# на этот секрет. Заданы оба или ни один; пусто — логи в Monium не уходят.
KB_MONIUM_PROJECT="${KB_MONIUM_PROJECT:-}"
KB_MONIUM_SECRET="${KB_MONIUM_SECRET:-}"
[[ -n "$KB_MONIUM_PROJECT" && -n "$KB_MONIUM_SECRET" || -z "$KB_MONIUM_PROJECT" && -z "$KB_MONIUM_SECRET" ]] || { echo "KB_MONIUM_PROJECT и KB_MONIUM_SECRET задаются вместе" >&2; exit 2; }
[[ "$KB_MONIUM_PROJECT$KB_MONIUM_SECRET" != *,* ]] || { echo "KB_MONIUM_PROJECT и KB_MONIUM_SECRET: без запятых" >&2; exit 2; }
registry=kb-engine sa=kb-server key=kb-bucket container=kb-server
say() { printf '%s\n' "$*" >&2; }
die() { say "✘ $*"; exit 1; }
yc_path="$(command -v "$YC")" || die "yc не найден: YC=$YC"
# docker берет вход в реестр у docker-credential-yc, а он лежит рядом с yc,
# который часто не в PATH (~/yandex-cloud/bin).
PATH="$(dirname "$yc_path"):$PATH"
cd "$(git rev-parse --show-toplevel)"

y() { "$YC" --folder-name "$FOLDER" "$@"; }
# idof prints the id of an existing resource, nothing when there is none.
# stdout и stderr раздельно: предупреждение yc в stderr не ломает JSON. Пустым
# считается только «… not found» от облака; любой другой отказ (вход в yc
# истек, нет прав) останавливает, а не ведет создавать ресурс заново.
idof() {
  local out err rc=0
  err="$(mktemp)"
  out="$(y "$@" --format json 2>"$err")" || rc=$?
  if [[ $rc == 0 ]]; then
    rm -f "$err"
    jq -r '.id // empty' <<<"$out"
  elif grep -qE 'with (name|id) .* not found' "$err"; then
    rm -f "$err"
  else
    cat "$err" >&2
    rm -f "$err"
    return 1
  fi
}

# bind grants role on a resource to the service account once: add-access-binding
# на уже выданную роль отвечает ошибкой, а не тишиной.
bind() { # <yc group…> <resource id> <role> <sa id>
  local id="${*: -3:1}" role="${*: -2:1}" sid="${*: -1}" group=("${@:1:$#-3}")
  if y "${group[@]}" list-access-bindings --id "$id" --format json |
    jq -e --arg r "$role" --arg s "$sid" 'any(.[]?; .role_id == $r and .subject.id == $s)' >/dev/null; then
    return
  fi
  y "${group[@]}" add-access-binding --id "$id" --role "$role" --service-account-id "$sid" >/dev/null
}

# Сроки версий для всего бакета, текущих проб и вложений телефона (#658).
lifecycle_policy() {
  jq -cn '{lifecycleRules: [
    {id: "versions", enabled: true, noncurrentExpiration: {noncurrentDays: "30"}},
    {id: "test", enabled: true, filter: {prefix: "test/"}, expiration: {days: "1"}, noncurrentExpiration: {noncurrentDays: "1"}},
    {id: "mailfiles", enabled: true, filter: {prefix: "mailfiles/"}, expiration: {days: "2"}, noncurrentExpiration: {noncurrentDays: "1"}}
  ]}'
}

# yc может вернуть snake_case, сроки в виде чисел или строк. Сохраняем
# остальные ограничения фильтра: условие по тегу делает правило уже.
verify_lifecycle() {
  jq -e --argjson expected "$(lifecycle_policy)" '
    def current:
      if . == null then null else (.days |= tostring) end;
    def noncurrent:
      if . == null then null
      else {days: ((.noncurrent_days // .noncurrentDays) | tostring)}
           + del(.noncurrent_days, .noncurrentDays)
      end;
    def active_expirations:
      [ .[]
        | select(.enabled == true)
        | (.noncurrent_expiration // .noncurrentExpiration) as $previous
        | select(.expiration != null or $previous != null)
        | [
            (.filter.prefix // .prefix // ""),
            ((.filter // {}) | del(.prefix)),
            (.expiration | current),
            ($previous | noncurrent)
          ]
      ] | sort;
    ((.lifecycle_rules // .lifecycleRules // []) | active_expirations)
      == ($expected.lifecycleRules | active_expirations)
  ' >/dev/null
}

# verify checks the live state. Каждое чтение здесь может упасть (нет сети,
# нет ресурса) — тогда проверка печатает ✘, а не обрывает скрипт молча.
# Проверки идут через check "<что>" '<выражение>': выражение в одинарных
# кавычках вычисляется в check через eval, когда переменные уже заданы, —
# поэтому SC2016 (нет подстановки в кавычках) и SC2034 (keyj, body будто не
# используются) здесь ложные.
# shellcheck disable=SC2016,SC2034
verify() {
  local ok=1 sid kid bucket keyj url code body cloud broad objs unenc n
  sid="$(idof iam service-account get --name "$sa" || true)"
  kid="$(idof kms symmetric-key get --name "$key" || true)"
  bucket="$("$YC" storage bucket get "$BUCKET" --full --format json 2>/dev/null || echo '{}')"
  keyj="$(y kms symmetric-key get --name "$key" --format json 2>/dev/null || echo '{}')"
  check() { if eval "$2"; then say "✓ $1"; else say "✘ $1"; ok=0; fi; }
  check "сервисный аккаунт $sa есть" '[[ -n "$sid" ]]'
  # Пустой ответ читался бы как «все закрыто»: проверки бакета ниже требуют,
  # чтобы бакет был.
  check "бакет $BUCKET есть" '[[ "$(jq -r ".name // empty" <<<"$bucket")" == "$BUCKET" ]]'
  [[ "$(jq -r ".name // empty" <<<"$bucket")" == "$BUCKET" ]] || bucket='{"anonymous_access_flags":{"read":true},"acl":{"grants":[{"grantee_id":"?"}]}}'
  check "бакет шифруется ключом $key по умолчанию" '[[ -n "$kid" && "$(jq -r ".encryption.rules[0].kms_master_key_id // empty" <<<"$bucket")" == "$kid" ]]'
  check "у ключа защита от удаления (без ключа данные не прочесть)" '[[ "$(jq -r ".deletion_protection // false" <<<"$keyj")" == true ]]'
  check "у бакета версии (перезапись и удаление можно откатить)" '[[ "$(jq -r ".versioning // empty" <<<"$bucket")" == VERSIONING_ENABLED ]]'
  check "анонимный доступ к бакету закрыт" '[[ "$(jq -c "(.anonymous_access_flags // {}) | [.read, .list, .config_read] | map(. == true) | any" <<<"$bucket")" == false ]]'
  check "правила хранения: старые версии 30 дней, test/ 1/1, mailfiles/ 2/1" 'verify_lifecycle <<<"$bucket"'
  check "ACL бакета: только $sa, только чтение и запись" '[[ -n "$sid" && "$(jq -c --arg s "$sid" "[.acl.grants[]? | select(.grantee_id != \$s or (.permission | IN(\"PERMISSION_READ\", \"PERMISSION_WRITE\") | not))] | length" <<<"$bucket")" == 0 ]]'
  # Роли шире бакета (на каталог или облако) дали бы доступ к данным в обход
  # ACL. Владельцу облака они положены; сервисным аккаунтам — нет.
  cloud="$(y resource-manager folder get --name "$FOLDER" --format json 2>/dev/null | jq -r '.cloud_id // empty')"
  broad="$( { y resource-manager folder list-access-bindings --name "$FOLDER" --format json 2>/dev/null || echo '[]'; \
    [[ -n "$cloud" ]] && "$YC" resource-manager cloud list-access-bindings --id "$cloud" --format json 2>/dev/null || echo '[]'; } |
    jq -s -r '[.[][] | select(.subject.type == "serviceAccount" and (.role_id | test("^(storage\\.|kms\\.|editor$|admin$)")))] | length')"
  check "ни у одного сервисного аккаунта нет прав на данные шире бакета (было $broad)" '[[ "$broad" == 0 ]]'
  # Шифрование по умолчанию касается только новых объектов: все, что вне
  # test/ (там срок жизни день), обязано быть зашифровано этим ключом.
  objs="$("$YC" storage s3api list-objects --bucket "$BUCKET" --format json 2>/dev/null | jq -r '.contents[]?.key | select(startswith("test/") | not)' || true)"
  n=0 unenc=0
  while IFS= read -r k; do
    [[ -n "$k" ]] || continue
    n=$((n + 1))
    [[ "$("$YC" storage s3api head-object --bucket "$BUCKET" --key "$k" --format json 2>/dev/null | jq -r '.sse_kms_key_id // empty')" == "$kid" ]] || unenc=$((unenc + 1))
  done <<<"$objs"
  check "все $n объектов вне test/ зашифрованы ключом $key (не так: $unenc)" '[[ "$unenc" == 0 ]]'
  url="$(y serverless container get --name "$container" --format json 2>/dev/null | jq -r '.url // empty' || true)"
  check "контейнер есть и отвечает по HTTPS" '[[ "$url" == https://* ]]'
  if [[ "$url" == https://* ]]; then
    # Отказ должен прийти от приложения (realm kbengine), а не от платформы:
    # 401 и 403 облака выглядят иначе.
    body="$(curl -s -i --max-time 30 "${url%/}/api/engine" || true)"
    check "без токена — 401 от kbengine" 'grep -q "^HTTP/[0-9.]* 401" <<<"$body" && grep -qi "realm=\"kbengine\"" <<<"$body"'
    # X-KB-Token, как его шлют окно и kbengine-mcp: Authorization платформа
    # вырезает и проверяет как IAM.
    code="$(curl -s -o /dev/null -w '%{http_code}' --max-time 30 -H "X-KB-Token: $(openssl rand -hex 24)" "${url%/}/api/engine" || true)"
    check "с чужим токеном — 401 (было $code)" '[[ "$code" == 401 ]]'
    if [[ -n "${PROBE_TOKEN_FILE:-}" ]]; then
      code="$(curl -s -o /dev/null -w '%{http_code}' --max-time 30 -H "X-KB-Token: $(<"$PROBE_TOKEN_FILE")" "${url%/}/api/engine" || true)"
      check "со своим токеном — 200 (было $code)" '[[ "$code" == 200 ]]'
      if [[ -n "$KB_PUSH_CONTACT" ]]; then
        code="$(curl -s -o /dev/null -w '%{http_code}' --max-time 30 -H "X-KB-Token: $(<"$PROBE_TOKEN_FILE")" "${url%/}/api/mail/push/key" || true)"
        check "ключ push отдается — 200 (было $code)" '[[ "$code" == 200 ]]'
      fi
    else
      say "· вход своим токеном не проверен: PROBE_TOKEN_FILE не задан"
    fi
    # Отправка ошибок в Monium включена — /healthz называет число строк, что не дошли (#697).
    if [[ -n "$KB_MONIUM_PROJECT" ]]; then
      hz="$(curl -s --max-time 30 "${url%/}/healthz" || true)"
      check "healthz называет потери логов (log-dropped)" 'grep -q "^log-dropped: [0-9]" <<<"$hz"'
    fi
    # Страница телефона и подтверждение приложения Android — без токена (#622).
    check "оболочка DVK HOME совпадает с локальной сборкой" '"$probe" "$url"'
    if [[ -n "$KB_ANDROID_APP" ]]; then
      links="$(curl -s --max-time 30 "${url%/}/.well-known/assetlinks.json" || true)"
      check "assetlinks.json называет ${KB_ANDROID_APP%%:*}" 'grep -q "\"${KB_ANDROID_APP%%:*}\"" <<<"$links"'
    fi
  fi
  [[ "$ok" == 1 ]] || die "проверка не прошла"
  say "адрес сервера: $url"
}

# Проверяем наличие подходящего Go и собираем эталон до изменений в облаке.
command -v go >/dev/null || die "для проверки DVK HOME нужен Go из go.mod в PATH"
work="$(mktemp -d)"
trap 'rm -rf -- "$work"' EXIT
probe="$work/shellprobe"
source_dir="$PWD"
if [[ "${1:-}" != "--verify" ]]; then
  [[ -z "$(git status --porcelain)" ]] || die "в дереве незакоммиченные правки или новые файлы"
  rev="$(git rev-parse --short=12 HEAD)"
  # Один снимок для проверки и образа, даже если за время сборки сменят ветку.
  source_dir="$work/source"
  mkdir "$source_dir"
  git archive "$rev" | tar -xf - -C "$source_dir"
fi
(cd "$source_dir" && go build -o "$probe" ./deploy/yandex/shellprobe) || die "не удалось собрать проверку DVK HOME"

if [[ "${1:-}" == "--verify" ]]; then
  verify
  exit 0
fi

say "· ключ KMS $key"
kid="$(idof kms symmetric-key get --name "$key")"
# Защита от удаления: удаленный ключ — это базы и финансы, которые нельзя
# расшифровать ничем. Ротация раз в год: каждая версия ключа — отдельная плата.
if [[ -z "$kid" ]]; then
  kid="$(y kms symmetric-key create --name "$key" --default-algorithm aes-256 \
    --rotation-period 8760h --deletion-protection --format json | jq -r .id)"
else
  y kms symmetric-key update --id "$kid" --deletion-protection >/dev/null
fi

say "· сервисный аккаунт $sa"
sid="$(idof iam service-account get --name "$sa")"
[[ -n "$sid" ]] || sid="$(y iam service-account create --name "$sa" \
  --description "kbengine serve --tenants: only bucket $BUCKET, key $key, registry $registry" --format json | jq -r .id)"

say "· бакет $BUCKET: шифрование, версии, доступ только $sa"
bind kms symmetric-key "$kid" kms.keys.encrypterDecrypter "$sid"
# ACL, а не роль на каталог: роль открыла бы и любой будущий бакет каталога.
# --grants заменяет ACL целиком — чужих записей в нем не остается. Версии:
# ошибка записи или украденный токен не стирают данные насовсем.
"$YC" storage bucket update --name "$BUCKET" --encryption key-id="$kid" \
  --versioning versioning-enabled \
  --public-read=false --public-list=false --public-config-read=false \
  --grants grant-type=grant-type-account,grantee-id="$sid",permission=permission-read \
  --grants grant-type=grant-type-account,grantee-id="$sid",permission=permission-write >/dev/null
# Сроки жизни. --lifecycle-rules заменяет правила целиком, поэтому здесь все
# (прежде ставились руками): старые версии — 30 дней; test/ — проба
# TestLiveYandex, день; mailfiles/ — голос и вложения телефона (#658): окно
# удаляет забранное само, забытое уходит через 2 дня, версии после удаления —
# через день (из пересекающихся правил действует более короткий срок).
"$YC" storage bucket update --name "$BUCKET" --lifecycle-rules "$(lifecycle_policy)" >/dev/null

say "· реестр $registry и образ $rev"
rid="$(idof container registry get --name "$registry")"
[[ -n "$rid" ]] || rid="$(y container registry create --name "$registry" --format json | jq -r .id)"
bind container registry "$rid" container-registry.images.puller "$sid"
"$YC" container registry configure-docker >/dev/null
meta="$work/metadata.json"
docker buildx build --platform linux/amd64 --build-arg VERSION="$rev" \
  -t "cr.yandex/$rid/kbengine:$rev" --push --metadata-file "$meta" "$source_dir"
digest="$(jq -r '."containerimage.digest"' "$meta")"
[[ "$digest" == sha256:* ]] || die "сборка не назвала digest образа"

say "· контейнер $container"
[[ -n "$(idof serverless container get --name "$container")" ]] ||
  y serverless container create --name "$container" >/dev/null
# Образ по digest, не по тегу: тег можно перевесить, digest — нет.
# Потолок экземпляров и запросов — потолок счета за чужие запросы. Лимиты
# --zone-* действуют на каждую зону доступности (в ru-central1 их три): 1
# экземпляр и 8 запросов на зону — не больше 3 экземпляров и 24 запросов.
# Метаданные: только GCE-точка, из нее код берет IAM-токен; AWS v1 закрыта.
# Секретов в окружении нет: доступ к бакету — через сервисный аккаунт, ключ Monium — из Lockbox.
# --command обязателен: --args платформа не дописывает к ENTRYPOINT образа,
# а запускает как команду («"serve": executable file not found»).
# Массивом, а не раскрытием ${…:+--secret "…"}: bash склеил бы флаг и значение в один аргумент.
secret_args=()
[[ -z "$KB_MONIUM_SECRET" ]] || secret_args=(--secret "id=$KB_MONIUM_SECRET,key=api_key,environment-variable=KB_MONIUM_API_KEY")  # gitleaks:allow — имя переменной и поле Lockbox, не значение ключа
y serverless container revision deploy --container-name "$container" \
  --image "cr.yandex/$rid/kbengine@$digest" --service-account-id "$sid" \
  --memory 512MB --cores 1 --concurrency 8 --execution-timeout 30s \
  --zone-instances-limit 1 --zone-requests-limit 8 \
  --metadata-options aws-v1-http-endpoint=disabled,gce-http-endpoint=enabled \
  --environment "TZ=$TZ_NAME${KB_ANDROID_APP:+,KB_ANDROID_APP=$KB_ANDROID_APP}${KB_PUSH_CONTACT:+,KB_PUSH_CONTACT=$KB_PUSH_CONTACT}${KB_MONIUM_PROJECT:+,KB_MONIUM_PROJECT=$KB_MONIUM_PROJECT}" \
  ${secret_args[@]+"${secret_args[@]}"} \
  --command /kbengine --args serve,--tenants,"s3://$BUCKET",--addr,0.0.0.0:8080,--allow-open >/dev/null
# Вызов открыт: окно и kbengine-mcp ходят по HTTPS, а вход — личный токен
# приложения (сервер хранит только SHA-256). Без токена — 401.
y serverless container allow-unauthenticated-invoke --name "$container" >/dev/null

verify
