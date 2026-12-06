import { appURL } from './appurl'

// Typed client for the kbengine HTTP API.

export interface Stats {
  total: number
  by_category: Record<string, number>
  by_lifecycle: Record<string, number>
  by_verdict: Record<string, number>
  by_kind: Record<string, number>
  /** Как каталог называет свои категории: ключ → «Название: описание». */
  category_labels?: Record<string, string>
  /** Читаемые названия тегов. Есть только у тех ключей, что заменили русские
   * теги: остальные читаемы сами по себе и в словаре отсутствуют. */
  tag_labels?: Record<string, string>
  /**
   * Записи, которые в файле каталога есть, а в числах выше — нет: прочитать их
   * не удалось. Приходят вместе со статистикой намеренно, потому что без них
   * «1455 записей» читается как вся база.
   */
  unreadable?: UnreadableEntry[]
  health: Health
}

/** Одна непрочитанная запись каталога. */
export interface UnreadableEntry {
  /** Место в файле. Единственный адрес, когда id прочитать тоже не удалось. */
  index: number
  id: number
  reason: string
}

/** Насколько база разобрана: доли и их среднее, посчитанные на сервере. */
export interface Health {
  total: number
  processed: number
  with_notes: number
  /** Знаменатель доли конспектов: разобранные статьи, без своих материалов. */
  notes_base: number
}

export interface Entry {
  id: number
  habr_id?: number
  title: string
  url?: string
  category: string
  kind: string
  lifecycle: string
  verdict?: string
  read_state?: string
  publish_stage?: string
  tags?: string[]
  date_added?: string
  /** Когда материал вышел у автора — не то же, что дата попадания в базу. */
  habr_date?: string
  /** Когда его прочли здесь целиком, а не пролистали. */
  deep_read_date?: string
  date_created?: string
  description?: string
  author?: string
  source?: string
  /** Перевод чужого оригинала. Раньше жило словом «[Перевод]» в заголовке. */
  is_translation?: boolean
  /** Путь к собственному тексту записи: разбор, стандарт, публикация. Есть у
   * той записи, которой файл принадлежит, — после ADR-0004 ровно у одной. */
  file?: string
  /** Связанные записи. Для статьи здесь лежит ее разбор. */
  related_ids?: number[]
}

export interface Finding {
  EntryID: number
  Title: string
  Current: string
  Reasons: string[]
}

export interface Audits {
  outdated: Finding[] | null
  canonical: Finding[] | null
  supersession: Finding[] | null
}

/**
 * Что последний скан узнал про адреса базы.
 *
 * `alive` считается вычитанием на сервере: код ответа записывается только для
 * не-200, поэтому у живой ссылки есть дата проверки и нет кода. `undecidable` —
 * отдельное состояние намеренно: habr отвечает 403 и на снятую статью, и на
 * бота, и приписать такие к живым или к мертвым значило бы соврать.
 */
export interface LinkHealth {
  alive: number
  moved: number
  gone: number
  undecidable: number
  unchecked: number
  with_url: number
}

export interface DuplicateGroup {
  Kind: string
  Key: string
  EntryIDs: number[]
}

export interface WeekCount {
  week: string
  count: number
}

export interface CategorySize {
  category: string
  count: number
}

export interface Analytics {
  growth: WeekCount[]
  categories: CategorySize[]
}

export interface Pattern {
  name: string
  clusters: string[] | null
  desc: string
}

export interface Gap {
  topic: string
  clusters: string[] | null
  priority: string
}

export interface Contradiction {
  title: string
  a: string
  b: string
  resolution: string
}

export interface ManifestoQuote {
  supports?: Support[] | null
  type?: string
  quote: string
  source: string
  date: string
  weight: string
}

export interface Support {
  text?: string
  catalog_id?: number
  title?: string
  insight?: string
}

export interface ChainLink {
  cluster: string
  evidence: string
}

export interface AnalyticsConfig {
  pull_quote?: string
  pull_quote_meta?: string
  inference_chain?: ChainLink[] | null
  patterns: Pattern[] | null
  gaps: Gap[] | null
  contradictions: Contradiction[] | null
  manifesto_quotes: ManifestoQuote[] | null
  /** Опоры под выводом: без них счетчик «9 опор» — обещание без покрытия. */
  pull_quote_supports?: QuoteSupport[] | null
  contradiction_resolution?: string
  /** Что AI делает с категорией. Ядро первого манифестного тезиса. */
  amplify_clusters?: string[] | null
  replace_clusters?: string[] | null
  neutral_clusters?: string[] | null
}

export interface QuoteSupport {
  cluster: string
  claim: string
}

export interface GraphNode {
  category: string
  count: number
}

export interface GraphEdge {
  from: string
  to: string
  weight: number
  /** Подписи владельца: у одной связи бывает несколько смыслов сразу. */
  labels?: string[]
}

/** Подпись, которой не нашлось ребра в вычисленном графе. */
export interface CuratedLink {
  from: string
  to: string
  label: string
}

export interface Graph {
  nodes: GraphNode[]
  edges: GraphEdge[]
  /** Сколько связей подписано вручную и сколько нет — без этих чисел
   * несколько выделенных связей читаются как размеченный целиком граф. */
  labeled?: number
  unlabeled?: number
  /** Подписей всего: больше, чем labeled, когда связь несет несколько смыслов. */
  label_count?: number
  unplaced_links?: CuratedLink[]
}

export interface ChangelogRelease {
  version: string
  date: string | null
  tagline: string
  sections: Record<string, string[]>
}

export interface DocCard {
  title: string
  /** Подпись над заголовком: чья это роль, а не кто ее занимает. */
  eyebrow?: string
  body?: string
  /** Зона ответственности по пунктам. Абзацем ее не читают — ищут свою строку. */
  points?: string[]
  meta?: string
  badge?: string
  url?: string
  tags?: string[]
  /**
   * Участники, между которыми идет этот шаг. Заданы явно, а не разобраны из
   * заголовка: в тексте одно и то же лицо пишется то «Отдел», то «отдел», и
   * парсер завел бы два узла вместо одного. Карточка без from/to — обычное
   * описание, в схему она не попадает.
   */
  from?: string
  to?: string
  /** Промежуточный участник: «Заказчик → Продакт → Лид» это два ребра. */
  via?: string
  /** Куда идет шаг: задача вниз (по умолчанию) или статус наверх. */
  kind?: 'task' | 'status'
}

export interface DocSection {
  title: string
  note?: string
  /**
   * В секции есть персональные данные — под маской заголовки ее карточек
   * скрываются. Признак идет из файла, а не выводится рендером: в одном
   * разделе заголовок карточки — имя человека, в другом — шаг процесса
   * («Продажник → отдел»), и спрятать второе значит стереть саму схему.
   */
  sensitive?: boolean
  cards?: DocCard[]
}

/** The generic shape of an owner-supplied view (team.json). */
export interface Document {
  label?: string
  title?: string
  subtitle?: string
  sections?: DocSection[]
}

/** Одна цифра с подписью: и в шапке страницы, и в полосе метрик карточки. */
export interface Metric {
  value: string
  label: string
}

export interface DocLink {
  label: string
  url: string
}

/**
 * Ширина карточки в сетке. Лежит в данных, а не выводится из их полноты:
 * правило вида «карточка с кодом — широкая» тихо переставляет верстку в тот
 * день, когда у проекта появляется еще одна метрика.
 */
export type CardSpan = 'full' | 'half' | 'third'

/**
 * Карточка проекта. Шире DocCard, потому что страницу показывают заказчику:
 * plain объясняет продукт через боль без терминов, image дает скриншот вместо
 * абстрактного градиента, metrics и links отвечают на «а это работает?».
 */
export interface ProjectCard extends DocCard {
  short?: string
  kicker?: string
  note?: string
  plain?: string
  image?: string
  span?: CardSpan
  metrics?: Metric[]
  links?: DocLink[]
  /** Имя градиента из палитры или готовое значение CSS. */
  accent?: string
  code?: string[]
}

export interface ProjectSection {
  title: string
  note?: string
  cards?: ProjectCard[]
}

export interface TechGroup {
  title: string
  items: { name: string; value?: string }[]
}

export interface Contact {
  /** Имя иконки из ICONS; неизвестное имя рисуется без иконки. */
  icon?: string
  label: string
  value?: string
  url: string
}

/** The owner-supplied Projects view: a portfolio he shows to clients. */
export interface ProjectDoc {
  label?: string
  title?: string
  subtitle?: string
  stats?: Metric[]
  sections?: ProjectSection[]
  tech?: TechGroup[]
  contacts?: Contact[]
  footer?: { name?: string; tagline?: string; place?: string }
}

export interface Now {
  markdown: string
  /** Когда файл правили последний раз; пусто — время узнать не удалось. */
  edited_at?: string
  /** Отстала ли страница от базы. Отсутствует у сборки сервера старше проверки. */
  freshness?: Freshness
}

/**
 * Ответ движка на вопрос «не отстала ли страница».
 *
 * `behind` и `unknown` — разные вещи: «не знаю, когда правили» нельзя
 * показывать как «все в порядке», иначе страница выглядит проверенной, не
 * будучи ею.
 */
export interface Freshness {
  behind: boolean
  unknown: boolean
  edited_at?: string
  facts: FreshnessFact[]
  draft?: string
}

/**
 * Свежесть одного источника страницы.
 *
 * `behind`, `no_anchors`, `unknown` и `stale_build` — четыре разных ответа:
 * «отстала», «сверять не с чем», «дату правки не знаем» и «отстала сборка, а не
 * страница». Сводить их значит показывать проверенным то, что не проверялось, —
 * или посылать человека править файл, который прав.
 */
export interface SourceState {
  name: string
  flag: string
  edited_at?: string
  behind: boolean
  unknown: boolean
  no_anchors: boolean
  /**
   * Страница называет версию новее собранной: обновлять надо движок. Старая
   * сборка движка поля не отдает — тогда оно undefined, и ярлык остается
   * прежним, а не выдуманным.
   */
  stale_build?: boolean
  age_days: number
  facts: FreshnessFact[]
  draft?: string
}

/** Одна причина считать страницу отставшей, в терминах ее источника. */
export interface FreshnessFact {
  kind: string
  text: string
  count?: number
  ids?: number[]
}

export interface Changelog {
  current_version: string
  current_date: string | null
  current_tagline: string
  releases: ChangelogRelease[] | null
}

/** Одна возможность движка и честный статус ее зрелости. Источник — срез
 * Capabilities() в движке, тот же, что сверяет README-таблицу. */
export interface Capability {
  name: string
  status: 'stable' | 'experimental' | 'roadmap'
  note: string
}

/** Сборка движка, которая прямо сейчас отвечает на запросы. Версия базы и
 * версия движка — разные вещи: первая про содержимое, вторая про программу. */
export interface Engine {
  version: string
  commit: string
  built: string
  /**
   * Какие необязательные источники движку передали при запуске.
   *
   * Нужно затем, чтобы вкладка могла отличить «в базе ничего нет» от «файл не
   * попросили загрузить»: о флагах командной строки она сама не знает, а
   * пустой список этих двух случаев не различает. Старая сборка поля не
   * отдает вовсе — отсюда `?`, и промолчать тогда честнее, чем выдумать.
   */
  sources?: SourceStatus[] | null
}

/** Один необязательный источник: имя флага, как в команде, и факт подключения. */
export interface SourceStatus {
  flag: string
  connected: boolean
}

// Amounts arrive as decimal strings, not numbers: the ledger stores kopecks as
// int64 so that 89.99 stays 89.99, and parsing straight into a float would put
// 89.98999999999999 back on the screen. Anything that sums amounts goes through
// kopecks (see toKopecks in views).
export interface Transaction {
  id: string
  kind: 'expense' | 'income'
  date: string
  amount: string
  category?: string
  subcategory?: string
  place?: string
  description?: string
  account?: string
  source?: string
  /**
   * Момент появления строки в книге, RFC3339. Пусто означает «неизвестен», а не
   * «давно»: строку могли вписать в книгу мимо движка. Считает сервер —
   * витрина, разбирая id сама, однажды разберет иначе.
   */
  recorded_at?: string
  /** Код валюты суммы. Нет поля — рубль, как в журнале. */
  currency?: string
}

export interface Account {
  bank: string
  balance: string
  updated: string
  /** Остаток на сейчас: подтвержденное число минус траты после подтверждения. */
  current?: string
  /** Сколько ушло с этого счета после даты подтверждения. */
  spent?: string
  /** Расчет ушел в минус — подтверждение устарело, число просит сверки. */
  needs_confirmation?: boolean
  /**
   * Род счета, прочитанный движком из имени: «Резерв → Наличные» →
   * «Резерв». Пустой у обычного счета; отсутствует у сборки сервера
   * старше этих полей — тогда карточка разбирает имя сама.
   */
  group?: string
  /** Как счет зовется внутри рода: «Резерв → Наличные» → «Хранение». */
  name_in_group?: string
  /**
   * Код валюты счета; ОТСУТСТВУЕТ у рублевого. Пустота и есть «валюта книги»:
   * отдавай движок «RUB» каждому счету, каждая страница обязана была бы
   * выучить новое поле, чтобы показать прежнее (#332).
   *
   * balance при этом — сумма в СВОЕЙ валюте, не пересчет. Без кода рядом
   * «500.00» у долларового счета читается как рубли.
   */
  currency?: string
  /** Курс, по которому счет оценили, и сама оценка в валюте книги. */
  rate?: string
  base_value?: string
  /**
   * «Оценить нечем» — отдельным ответом. Ноль в base_value читался бы как
   * «денег нет»: ложь противоположного знака, деньги есть, курса нет.
   */
  unvalued?: boolean
}

/** Один курс, участвовавший в итоге рода, и день, на который он верен. */
export interface RateUsed {
  currency: string
  per_unit: string
  /** День подтверждения счета: движок за курсом не ходит и не переоценивает. */
  on: string
}

/**
 * Итог по одному роду счетов, посчитанный движком.
 *
 * Витрина его не выводит сама. До #332 она складывала рода в TypeScript — и
 * эта вторая копия правила про деньги о валюте не знала: складывала доллары
 * с рублями и называла результат рублями, пока терминал считал верно.
 */
export interface AccountGroup {
  group: string
  total: string
  /** Счета рода, не вошедшие в total: оценить нечем. */
  unvalued?: string[]
  rates?: RateUsed[]
}

export interface Finances {
  transactions: Transaction[]
  accounts: Account[]
  /**
   * Сколько денег свободно — считает движок, а не витрина. Правило про то,
   * какие рода счетов входят в располагаемое, живет в одном месте: посчитав
   * его здесь, витрина завела бы вторую копию, и та разошлась бы молча.
   * Старая сборка поля не отдает — тогда строки «свободно» просто нет.
   */
  free?: string
  /**
   * Итоги родов от движка. Старая сборка поля не отдает — тогда карточка
   * складывает сама, как делала раньше, и на рублевой книге это верно.
   */
  groups?: AccountGroup[]
  /**
   * Деньги по каждой валюте — главная строка карточки (решение владельца
   * 05.11): рубли и доллары не складываются и не пересчитываются по курсу.
   * Старая сборка поля не отдает — тогда карточка показывает, как раньше.
   */
  currencies?: CurrencyBalance[]
  /** Итоги родов по валютам, от движка. */
  totals?: BalanceTotal[]
}

/** Деньги в одной валюте; currency пусто для валюты книги. */
export interface CurrencyBalance {
  currency: string
  current: string
  free: string
}

/** Один род счетов в одной валюте; group пусто для обычных счетов. */
export interface BalanceTotal {
  group: string
  currency: string
  confirmed: string
  current: string
}

/** Одна строка разреза с одним ключом: категория, место, источник. */
export interface NamedTotal {
  name: string
  total: string
  count: number
}

/** Подкатегория внутри категории. Склейка «Категория → Подкатегория» — дело вида. */
export interface SubcategoryTotal {
  category: string
  subcategory: string
  total: string
  count: number
}

/** Календарный период: YYYY-MM для месяцев, YYYY-MM-DD для дней. */
export interface PeriodTotal {
  period: string
  total: string
  count: number
}

/** Что набралось в одной валюте, кроме рубля. */
export interface CurrencyTotal {
  currency: string
  expenseCount: number
  expenses: string
  incomeCount: number
  income: string
  transferCount: number
  transfers: string
}

/**
 * Арифметика финансов, посчитанная сервером. Считает он, а не фронт: иначе
 * реализаций было бы две и они обязаны были бы совпадать.
 *
 * Периоды приходят только те, где расходы ЕСТЬ. Заполнять пропуски — дело
 * графика, потому что окно (плотность за 31 день) знает он.
 */
export interface FinanceSummary {
  expenseCount: number
  expenses: string
  incomeCount: number
  income: string
  net: string
  /**
   * Что в суммы выше НЕ вошло: перекладывание денег между своими счетами.
   * Ноль значит «исключать было нечего» — тогда об этом молчат.
   */
  excludedTransferCount: number
  excludedTransfers: string
  /**
   * Записи не в рублях, по валюте. В суммы выше не входят: без курса доллар и
   * рубль не складываются. Необязательное — старая сборка поля не присылает.
   */
  otherCurrencies?: CurrencyTotal[]
  byCategory: NamedTotal[]
  byAccount: NamedTotal[]
  byPlace: NamedTotal[]
  bySource: NamedTotal[]
  incomeBySource: NamedTotal[]
  bySubcategory: SubcategoryTotal[]
  byMonth: PeriodTotal[]
  byDay: PeriodTotal[]
}

/**
 * Карта архитектуры: документ о том, как проект работает на самом деле, где
 * каждое утверждение привязано к строке живого кода.
 *
 * Форма одна на все карты — разные схемы файлов сводит движок, чтобы страница
 * не держала второе правило соответствия у себя.
 */
export interface ArchMap {
  id: string
  project: string
  /** Коммит кода, против которого карту сверяли. Пуст у проекта не под git. */
  commit?: string
  checked_at?: string
  /** Что карта говорит о себе самой. */
  note?: string
  /**
   * Чем карта иллюстрирует «действия целиком». Пусто — лид без примеров.
   *
   * Необязательное намеренно: сервер всегда отдает список, но старая сборка
   * движка про это поле не знает вовсе, и отличать «карта без примеров» от
   * «движок старше поля» странице незачем — лид в обоих случаях один.
   */
  examples?: string[]
  /**
   * Путь к собственному разбору проекта — странице с рисованными диаграммами и
   * тем, чего механическая карта сказать не умеет: что делалось по неделям,
   * зачем каждая технология, где ошиблись. Открывается маршрутом /kb/, то есть
   * только если каталог этот путь называет.
   *
   * Пусто — разбора нет, и раздел не показывается вовсе: пустая вкладка
   * читается как поломка, отсутствующая — как «здесь этого просто нет».
   */
  page?: string
  roots: ArchRoot[]
  roots_note?: string
  layers: ArchLayer[]
  zones: ArchZone[]
  nodes: ArchNode[]
  flows: ArchFlow[]
  findings: ArchFinding[]
  gaps: string[]
  runtime_checks: string[]
  coverage?: ArchCoverage
  acceptance?: ArchAcceptance
  stats: ArchStats
}

export interface ArchRoot {
  name: string
  path: string
}

export interface ArchLayer {
  id: string
  title: string
  order: number
}

export interface ArchZone {
  name: string
  /** Есть ли у зоны запись о приемке. Ноль принятых зон — это «сверять не с
   * чем», а не «не принято». */
  accepted: boolean
  note?: string
  flows: number
  steps: number
}

export interface ArchNode {
  id: string
  title: string
  subtitle?: string
  layer?: string
  kind?: string
  sources: string[]
}

export interface ArchFlow {
  id: string
  title: string
  summary?: string
  zone?: string
  steps: ArchStep[]
}

export interface ArchStep {
  n: number
  from: string
  to: string
  call: string
  detail?: string
  source?: string
  symbol?: string
  /** Шаг, не подтвержденный ни прогоном, ни символом в коде. */
  unverified: boolean
  why?: string
  /** Ветка, а не продолжение прямого пути. */
  branch: boolean
}

export interface ArchFinding {
  id: string
  zone?: string
  title: string
  detail?: string
  evidence?: string
  severity?: string
  status?: string
  fix?: string
}

export interface ArchCoverage {
  scope: {
    root?: string
    patterns: string[]
    also: string[]
    exclude_dirs: string[]
  }
  exclusions: { path: string; why?: string }[]
  note?: string
}

export interface ArchAcceptance {
  classes_run: string[]
  not_done?: string
  note?: string
}

export interface ArchStats {
  nodes: number
  flows: number
  steps: number
  unverified: number
  findings: number
  runtime_checks: number
}

/** Оглавление карт: без узлов и сценариев — они весят по сотне килобайт. */
export interface ArchMapIndexEntry {
  id: string
  project: string
  commit?: string
  checked_at?: string
  zones: string[]
  stats: ArchStats
  accepted_zones: number
}

// Путь — от корня приложения (appURL): в окне DVK витрина под /app/, и запрос
// обязан пройти через его прокси с токеном.
async function getJSON<T>(path: string, options?: RequestInit): Promise<T> {
  const res = await fetch(appURL(path), options)
  if (!res.ok) {
    const said = windowPhrase(await res.text().catch(() => ''))
    // Текст сервера не показывается: в ответе 500 лежит путь к его файлам.
    throw said
      ? new WindowRefusal(said)
      : new Error(`${path}: сервер ответил ${res.status} ${res.statusText} — обновите страницу; если повторится, посмотрите журнал сервера`)
  }
  return res.json() as Promise<T>
}

/** Отказ, причину которого назвало окно DVK: «что не так» и «Что сделать». */
export class WindowRefusal extends Error {}

/**
 * Фраза окна DVK из {"error"} — «что не так — что сделать» (kbserver.Describe)
 * — строками «что не так» и «Что сделать: …». Делится по последнему « — »:
 * совет всегда в конце, а в «что не так» тире бывает внутри текста сервера.
 * null — тело не фраза окна.
 */
function windowPhrase(body: string): string | null {
  let msg: unknown
  try {
    msg = (JSON.parse(body) as { error?: unknown }).error
  } catch {
    return null
  }
  if (typeof msg !== 'string' || !msg) return null
  const i = msg.lastIndexOf(' — ')
  return i < 0 ? msg : `${msg.slice(0, i)}\nЧто сделать: ${msg.slice(i + 3)}`
}

/** Все, что нужно дашборду на первом экране, одним запросом-пачкой. */
export interface Dashboard {
  stats: Stats
  entries: Entry[]
  audits: Audits
  duplicates: DuplicateGroup[]
  analytics: Analytics
  analyticsConfig: AnalyticsConfig
  /** null — спросили и не смогли: отказ, а не отсутствие данных. */
  finances: Finances | null
  /** Почему finances null — словами, если причина известна. */
  financesError?: string
  sources: SourceState[]
}

/** Одна строка журнала так, как ее увозят в книгу. */
export interface FinanceExportRow {
  date: string
  /** «expense» или «income»: без вида доход и расход в файле неразличимы. */
  kind: 'expense' | 'income'
  category: string
  subcategory: string
  place: string
  description: string
  amount: string
  account: string
  /** Код валюты, пусто для рубля: сервер пишет его колонкой «Валюта». */
  currency: string
}

/**
 * Вызов инструмента MCP: о чем агент спросил базу и когда.
 *
 * `query` — единственное значение аргумента, которое движок отдает наружу, и
 * граница объявлена на его стороне: сюда попадают только вызовы инструментов,
 * аргументы команд движка (`fin add --amount …`) в этот список не приходят.
 */
export type ToolCall = { tool: string; query?: string; at: string; ok: boolean }

/** `exists: false` — журнала нет вовсе; это не то же самое, что пустой список. */
export type ToolCalls = { exists: boolean; total: number; calls: ToolCall[] }

export const api = {
  stats: () => getJSON<Stats>('api/stats'),
  entries: () => getJSON<Entry[]>('api/entries'),

  /**
   * Записи, подходящие под текст. Спрашивается у движка, а не считается здесь:
   * поиск — правило предметной области, и вторая его реализация на TypeScript
   * расходилась с первой измеримо (#252).
   *
   * Пустой список у старых сборок приходит как null — нормализуем, витрина не
   * должна белеть от того, чем ей ответили.
   */
  search: (q: string) =>
    getJSON<Entry[] | null>(`api/search?q=${encodeURIComponent(q)}`).then((r) => r ?? []),
  audits: () => getJSON<Audits>('api/audits'),
  // Пустой список приходил как null: тип обещал массив, а сервер писал nil-слайс.
  // Сервер это чинит у себя, но нормализация остается и здесь — клиент не должен
  // белеть от того, чем ему ответили, а сервером может оказаться и старая сборка.
  duplicates: () =>
    getJSON<DuplicateGroup[] | null>('api/duplicates').then((groups) => groups ?? []),
  linkHealth: () => getJSON<LinkHealth>('api/link-health'),
  analytics: () => getJSON<Analytics>('api/analytics'),
  analyticsConfig: () => getJSON<AnalyticsConfig>('api/analytics-config'),
  graph: () => getJSON<Graph>('api/graph'),
  changelog: () => getJSON<Changelog>('api/changelog'),
  engine: () => getJSON<Engine>('api/engine'),
  capabilities: () => getJSON<Capability[]>('api/capabilities'),
  toolCalls: () => getJSON<ToolCalls>('api/tool-calls'),
  now: () => getJSON<Now | null>('api/now'),
  sources: () => getJSON<{ sources: SourceState[] }>('api/sources'),
  maps: () => getJSON<{ maps: ArchMapIndexEntry[] }>('api/maps'),
  map: (id: string) => getJSON<ArchMap>(`api/maps/${encodeURIComponent(id)}`),
  team: () => getJSON<Document | null>('api/team'),
  projects: () => getJSON<ProjectDoc | null>('api/projects'),
  finances: () => getJSON<Finances>('api/finances', { cache: 'no-store' }),

  /**
   * Сводка за выбранные месяцы (YYYY-MM). Пустой список — за все время.
   *
   * Период уходит на сервер, а не применяется к готовой полной сводке здесь:
   * иначе рядом с серверной арифметикой появилась бы вторая, клиентская,
   * обязанная с ней совпадать.
   */
  financeSummary: (months: string[] = []) =>
    getJSON<FinanceSummary>(
      months.length > 0
        ? `api/finances/summary?months=${encodeURIComponent(months.join(','))}`
        : 'api/finances/summary',
      { cache: 'no-store' },
    ),

  /**
   * Экспорт журнала книгой xlsx. Отправляем строки, а не параметры фильтра:
   * фильтрует и сортирует вид, и повторять эти правила на сервере значило бы
   * держать две реализации одного, обязанные совпадать.
   */
  async financeExport(rows: FinanceExportRow[]): Promise<Blob> {
    const res = await fetch(appURL('api/finances/export'), {
      method: 'POST',
      // X-DVK-App — запись от самой витрины: окно DVK пропускает через свой
      // прокси только такую (защита от CSRF, #435 G3); серверу заголовок не мешает.
      headers: { 'Content-Type': 'application/json', 'X-DVK-App': '1' },
      body: JSON.stringify({ rows }),
    })
    if (!res.ok) throw new Error(`export failed: ${res.status}`)
    return res.blob()
  },

  async dashboard(): Promise<Dashboard> {
    const [stats, entries, audits, duplicates, analytics, analyticsConfig, finances, sources] =
      await Promise.all([
        api.stats(),
        api.entries(),
        api.audits(),
        api.duplicates(),
        api.analytics(),
        api.analyticsConfig(),
        // Финансы читают два файла, которые правят руками при открытом
        // дашборде, — этот запрос может упасть сам по себе, например пока
        // LibreOffice сохраняет. Остальные шесть видов из-за него падать не
        // должны, поэтому отказ гасится здесь.
        //
        // Но гасится в null, а не в пустоту: «данных нет» и «данные не
        // читаются» — разные ответы, и подставляя пустоту, дашборд выдавал
        // отказ за законное состояние с ложной инструкцией «добавьте
        // --ledger» при уже переданном флаге.
        api.finances().catch((e: unknown) => (e instanceof WindowRefusal ? e : null)),
        // Свежесть источников — та же история: страница со сводкой не должна
        // падать из-за сборки сервера, которая этого эндпоинта не знает.
        api.sources().catch(() => ({ sources: [] })),
      ])
    return {
      stats, entries, audits, duplicates, analytics, analyticsConfig,
      finances: finances instanceof WindowRefusal ? null : finances,
      financesError: finances instanceof WindowRefusal ? finances.message : undefined,
      sources: sources.sources ?? [],
    }
  },

  /**
   * Записать операцию — то же, что kbengine fin add (#435). Разбор суммы,
   * даты и словаря мест делает сервер. Отказ — AddError с кодом: 409 значит
   * «такая запись уже есть», повтор пишется только с force по явному
   * действию человека.
   */
  async addTransaction(req: TransactionAddRequest): Promise<TransactionAdded> {
    const res = await fetch(appURL('api/finances/transactions'), {
      method: 'POST',
      // X-DVK-App — запись от самой витрины: окно DVK пропускает через прокси только такую.
      headers: { 'Content-Type': 'application/json', 'X-DVK-App': '1' },
      body: JSON.stringify(req),
    })
    if (!res.ok) {
      // Фраза окна DVK (нет связи, отказ прокси) — словами, а не сырым JSON.
      const text = (await res.text()).trim()
      throw new AddError(res.status, windowPhrase(text) ?? text)
    }
    return res.json() as Promise<TransactionAdded>
  },
}

/** Операция для записи: поля как у флагов fin add, суммы и даты строками. */
export interface TransactionAddRequest {
  kind: 'expense' | 'income'
  date?: string
  amount: string
  category?: string
  subcategory?: string
  place?: string
  description?: string
  source?: string
  account?: string
  currency?: string
  /** Пояс человека (IANA): в нем сервер считает «сегодня». */
  tz?: string
  force?: boolean
}

/** Записанная операция; corrections — написания, приведенные к уже принятым. */
export interface TransactionAdded {
  id: string
  date: string
  amount: string
  corrections?: { field: string; typed: string; used: string }[]
  warnings?: string[]
}

/** Отказ записи: код ответа и текст сервера как есть. */
export class AddError extends Error {
  readonly status: number
  readonly text: string
  constructor(status: number, text: string) {
    super(`add transaction: ${status} ${text}`)
    this.status = status
    this.text = text
  }
}
