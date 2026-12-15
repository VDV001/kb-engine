import { api } from './api'
import type { DocCard, DocSection, Document } from './api'
import { useResource } from './hooks/useResource'
import { FreshnessBanner } from './FreshnessBanner'
import { flowEnds, layoutFlow } from './flowLayout'
import type { FlowLayout } from './flowLayout'
import { Card, Label } from './components/ui'

// The owner's personal views — Now, Team, Projects — rendered from files the
// engine is pointed at. The schema is deliberately generic (sections of
// cards): the engine renders structure, the owner's files carry the meaning,
// and the repo never embeds anyone's content. docs/examples carries an
// anonymised fixture of the shape.

const badgeTone: Record<string, string> = {
  prod: 'bg-tag-bg-2 text-tag-text-2',
  dev: 'bg-tag-bg-1 text-tag-text-1',
  published: 'bg-tag-bg-2 text-tag-text-2',
  private: 'bg-tag-bg-3 text-tag-text-3',
  paused: 'bg-tag-bg-3 text-tag-text-3',
  // Состояния людей в команде. «Уходит» и «ушел» — разные вещи: первое еще
  // можно застать, второе уже нет, и по цвету это должно быть видно.
  работает: 'bg-tag-bg-2 text-tag-text-2',
  уходит: 'bg-tag-bg-4 text-tag-text-4',
  ушел: 'bg-tag-bg-3 text-tag-text-3',
  вакансия: 'bg-tag-bg-1 text-tag-text-1',
}

function DocCardView({ c, masked = false }: { c: DocCard; masked?: boolean }) {
  return (
    <Card className="space-y-2">
      {c.eyebrow && (
        // Подпись роли идет НАД именем: страница про то, кто за что отвечает,
        // и роль здесь — то, что ищут глазами, а имя — то, чем она занята.
        <div className="flex items-center justify-between gap-2">
          <span className="label text-secondary">{c.eyebrow}</span>
          {c.badge && (
            <span className="shrink-0 rounded-full border border-outline-variant px-2 py-0.5 font-label text-[10px] uppercase tracking-wider text-on-surface-variant">
              {c.badge}
            </span>
          )}
        </div>
      )}
      <div className="flex items-start justify-between gap-2">
        <h3 className="font-headline text-base font-bold">
          {masked ? (
            // Заголовок карточки в этом виде — имя человека. Под маской от него
            // остается длина: полоса на месте имени читается как «здесь имя,
            // скрытое», а пустая строка — как сломанная карточка.
            <span className="select-none text-on-surface-variant" aria-label="имя скрыто">
              {'•'.repeat(Math.min(12, Math.max(3, c.title.length)))}
            </span>
          ) : c.url ? (
            <a href={c.url} target="_blank" rel="noreferrer" className="hover:underline">
              {c.title}
            </a>
          ) : (
            c.title
          )}
        </h3>
        {/* Бейдж рисуется один раз: с подписью-ролью он ушел наверх, к ней. */}
        {c.badge && !c.eyebrow && (
          <span
            className={`shrink-0 rounded-full px-2 py-0.5 text-xs font-medium ${
              badgeTone[c.badge] ?? badgeTone.private
            }`}
          >
            {c.badge}
          </span>
        )}
      </div>
      {/* Роль и статус остаются под маской, заметка — нет: «Тим-лид, уходит»
          говорит о положении дел, а «на нем держится вот это» — о человеке. */}
      {c.body && !masked && (
        <p className="text-sm leading-relaxed text-on-surface-variant">{c.body}</p>
      )}
      {/* Зона ответственности остается под маской: скрыто, КТО занимает роль,
          а не за что она отвечает — иначе страница перестает быть моделью. */}
      {(c.points ?? []).length > 0 && (
        <ul className="space-y-1.5 pt-1">
          {c.points!.map((p) => (
            <li key={p} className="flex gap-2 text-sm leading-relaxed text-on-surface-variant">
              <span className="select-none text-secondary">·</span>
              <span>{p}</span>
            </li>
          ))}
        </ul>
      )}
      {c.meta && <p className="label">{c.meta}</p>}
      {(c.tags ?? []).length > 0 && (
        <div className="flex flex-wrap gap-1.5 pt-1">
          {c.tags!.map((t) => (
            <span key={t} className="rounded bg-surface-high px-2 py-0.5 font-label text-[10px] uppercase text-on-surface-variant">
              {t}
            </span>
          ))}
        </div>
      )}
    </Card>
  )
}

/**
 * Схема потока: участники и стрелки между ними. Рисуется над карточками той же
 * секции, а не вместо них — граф отвечает «куда идет работа», карточка «что там
 * происходит», и второе списком читается лучше, чем подписью на стрелке.
 *
 * Ширина фиксированная и скроллится по горизонтали: сжимать схему до ширины
 * телефона значило бы налепить подписи друг на друга, а нечитаемая схема хуже
 * ее отсутствия.
 */
/** Образец линии для легенды: та же геометрия, что и на схеме. */
function LegendLine({ status }: { status: boolean }) {
  return (
    <svg width="34" height="12" viewBox="0 0 34 12" aria-hidden="true" className="shrink-0">
      <path
        d="M2 6 H26"
        stroke={status ? 'var(--donut-secondary)' : 'var(--on-surface-variant)'}
        strokeWidth={status ? 1 : 1.5}
        strokeDasharray={status ? '4 3' : undefined}
      />
      <path
        d="M26 2 L32 6 L26 10 z"
        fill={status ? 'var(--donut-secondary)' : 'var(--on-surface-variant)'}
      />
    </svg>
  )
}

/**
 * Легенда занимает место справа от схемы, которое иначе пустует: сама схема
 * узкая, а секция широкая. Она объясняет нотацию — то, что нарисовано, — а
 * состав участников берет из самой схемы, чтобы список не разошелся с
 * картинкой при первом же изменении файла.
 */
function FlowLegend({ flow }: { flow: FlowLayout }) {
  const { sources, sinks } = flowEnds(flow)
  const tiers = new Set(flow.nodes.map((n) => n.tier)).size
  const statuses = flow.edges.filter((e) => e.kind === 'status').length

  return (
    // Занимает весь остаток строки, а не фиксированную колонку: схема узкая, и
    // рядом с ней оставался пустой правый край во всю ширину секции.
    <aside className="w-full space-y-4 rounded-xl border border-outline-variant bg-surface-container/60 p-5 text-sm lg:flex-1">
      <p className="label">Как читать схему</p>

      <dl className="space-y-3">
        <div className="flex items-start gap-3">
          <LegendLine status={false} />
          <div>
            <dt className="font-medium">Задача вниз</dt>
            <dd className="text-on-surface-variant">
              Кто кому ставит работу. Сплошная линия, {flow.edges.length - statuses} на схеме.
            </dd>
          </div>
        </div>
        <div className="flex items-start gap-3">
          <LegendLine status />
          <div>
            <dt className="font-medium">Статус наверх</dt>
            <dd className="text-on-surface-variant">
              Отчеты, блокеры, эскалация. Пунктир, {statuses} на схеме; уведен вбок, чтобы не лечь
              поверх встречной задачи.
            </dd>
          </div>
        </div>
      </dl>

      <div className="space-y-2 border-t border-outline-variant pt-4 text-on-surface-variant">
        <p>
          <span className="font-medium text-on-surface">Ярусы</span> — расстояние от входа, а не
          порядок карточек: {tiers} уровня, {flow.nodes.length} участников.
        </p>
        <p>
          <span className="font-medium text-on-surface">Входы</span> — им работу не ставит никто:{' '}
          {sources.join(', ')}.
        </p>
        <p>
          <span className="font-medium text-on-surface">Дальше не передают</span> — на них поток
          заканчивается: {sinks.join(', ')}.
        </p>
        <p>Каждая стрелка описана карточкой ниже — там, что именно на ней происходит.</p>
      </div>
    </aside>
  )
}

function FlowGraph({ cards }: { cards: DocCard[] }) {
  const flow = layoutFlow(cards)
  if (flow.edges.length === 0) return null

  const center = (id: string) => {
    const n = flow.nodes.find((x) => x.id === id)!
    return { x: n.x + n.width / 2, y: n.y + n.height / 2, top: n.y, bottom: n.y + n.height }
  }

  return (
    // Схема и легенда стоят рядом, пока хватает ширины: место справа от узкой
    // схемы все равно пустует, а объяснение нужнее всего рядом с картинкой.
    // На узком экране легенда уходит под схему, а не сжимает ее.
    <div className="flex flex-col gap-6 pb-2 lg:flex-row lg:items-start lg:gap-10">
      <div className="-mx-1 overflow-x-auto px-1">
      <svg
        width={flow.width}
        height={flow.height}
        viewBox={`0 0 ${flow.width} ${flow.height}`}
        className="max-w-none"
        role="img"
        aria-label="Схема движения задач между участниками"
      >
        <defs>
          <marker id="flow-arrow" markerWidth="7" markerHeight="7" refX="6" refY="3.5" orient="auto">
            <path d="M0 0 L7 3.5 L0 7 z" fill="var(--on-surface-variant)" />
          </marker>
          <marker id="flow-arrow-status" markerWidth="7" markerHeight="7" refX="6" refY="3.5" orient="auto">
            <path d="M0 0 L7 3.5 L0 7 z" fill="var(--donut-secondary)" />
          </marker>
        </defs>

        {flow.edges.map((e, i) => {
          const a = center(e.from)
          const b = center(e.to)
          const down = b.top >= a.bottom
          // Линия цепляется за края блоков, а не за их центры: иначе стрелка
          // упирается в текст и указывает как будто внутрь слова.
          const y1 = down ? a.bottom : a.top
          const y2 = down ? b.top : b.bottom
          const status = e.kind === 'status'
          // Статусы уводятся вбок: они идут по той же паре, что и задача, и
          // ровно поверх нее их было бы не видно как отдельный поток.
          const bend = status ? 26 : 0
          return (
            <path
              key={`${e.from}-${e.to}-${i}`}
              d={`M${a.x + bend} ${y1} C ${a.x + bend} ${(y1 + y2) / 2}, ${b.x + bend} ${(y1 + y2) / 2}, ${b.x + bend} ${y2}`}
              fill="none"
              stroke={status ? 'var(--donut-secondary)' : 'var(--on-surface-variant)'}
              strokeWidth={status ? 1 : 1.5}
              strokeDasharray={status ? '4 3' : undefined}
              markerEnd={`url(#${status ? 'flow-arrow-status' : 'flow-arrow'})`}
              opacity={status ? 0.75 : 0.9}
            />
          )
        })}

        {flow.nodes.map((n) => (
          <g key={n.id}>
            <rect
              x={n.x}
              y={n.y}
              width={n.width}
              height={n.height}
              rx={10}
              fill="var(--surface)"
              stroke="var(--outline-variant)"
            />
            <text
              x={n.x + n.width / 2}
              y={n.y + n.height / 2}
              dominantBaseline="central"
              textAnchor="middle"
              className="fill-on-surface text-[13px]"
            >
              {n.id}
            </text>
          </g>
        ))}
        </svg>
      </div>

      <FlowLegend flow={flow} />
    </div>
  )
}

function SectionView({ s, masked = false }: { s: DocSection; masked?: boolean }) {
  const cols =
    (s.cards?.length ?? 0) >= 4
      ? 'sm:grid-cols-2 xl:grid-cols-3'
      : 'sm:grid-cols-2'
  return (
    <section className="space-y-4">
      <div className="flex items-center gap-3">
        <span className="label">{s.title}</span>
        <span className="h-px flex-1 bg-outline-variant" />
      </div>
      {s.note && <p className="max-w-2xl text-sm text-on-surface-variant">{s.note}</p>}
      <FlowGraph cards={s.cards ?? []} />
      {(s.cards ?? []).length > 0 && (
        <div className={`grid grid-cols-1 gap-4 ${cols}`}>
          {s.cards!.map((c) => (
            // Маска действует только там, где файл сам сказал «здесь люди».
            <DocCardView key={c.title} c={c} masked={masked && s.sensitive === true} />
          ))}
        </div>
      )}
    </section>
  )
}

/** Вид не настроен: сервер ответил null, либо запрос не дошел. */
function NotConfigured({ name, hint }: { name: string; hint: string }) {
  return (
    <p className="p-12 text-center text-sm text-on-surface-variant">
      Вид «{name}» не настроен — {hint}
    </p>
  )
}

/** Файл указан, но прочитать его не вышло. Причина — от сервера, дословно. */
function LoadFailed({ name, error }: { name: string; error: string }) {
  // Отличить «это не JSON» от прочих сбоев можно только по тексту: сервер
  // отвечает одним и тем же кодом. Формат — единственный случай, где можно
  // сказать, ЧТО чинить, поэтому он и разбирается отдельно.
  const notJSON = error.includes('not valid JSON')
  return (
    <div className="mx-auto max-w-xl p-12 text-center text-sm text-on-surface-variant">
      {notJSON ? (
        <>
          <p>
            Файл для вида «{name}» найден, но не разобран: это не JSON. Флаг ждет{' '}
            <code className="tabular">team.json</code> — структуру, а не markdown.
          </p>
          <p className="mt-2">
            Пример формы — <code className="tabular">docs/examples</code> в репозитории движка.
          </p>
        </>
      ) : (
        <>
          <p>Вид «{name}» не загрузился.</p>
          <p className="mt-2 font-mono text-xs text-secondary">{error}</p>
        </>
      )}
    </div>
  )
}

export function DocumentView({
  load,
  name,
  masked = false,
}: {
  load: () => Promise<Document | null>
  name: string
  masked?: boolean
}) {
  const res = useResource(load)
  if (res.status === 'loading')
    return <p className="p-12 text-center text-on-surface-variant">Загрузка…</p>
  // Три состояния, а не одно. Раньше сбой чтения и отсутствие настройки
  // рендерились одинаково — советом добавить флаг, который у человека уже
  // стоял: на живом запуске --team был указан, файл существовал, но оказался
  // markdown вместо JSON. Совет чинить сделанное хуже, чем молчание.
  if (res.status === 'failed') return <LoadFailed name={name} error={res.error} />
  if (res.data === null)
    return (
      <NotConfigured name={name} hint="запустите serve с соответствующим флагом (--team / --projects)." />
    )
  const doc = res.data
  return (
    <div className="space-y-10">
      <header>
        {doc.label && <Label className="text-secondary">{doc.label}</Label>}
        <h1 className="mt-1 text-4xl">{doc.title ?? name}</h1>
        {doc.subtitle && <p className="mt-2 max-w-2xl text-sm text-on-surface-variant">{doc.subtitle}</p>}
      </header>
      {(doc.sections ?? []).map((s) => (
        <SectionView key={s.title} s={s} masked={masked} />
      ))}
    </div>
  )
}

// Only a configured, nonempty document needs the Markdown parser.
// Fetch the document first so the other tabs never pay for the parser.
export function NowView() {
  const res = useResource(api.now)

  if (res.status === 'loading')
    return <p className="p-12 text-center text-on-surface-variant">Загрузка…</p>
  if (res.status === 'failed' || res.data === null)
    return <NotConfigured name="Now" hint="укажите --now путь к active-pipeline.md." />
  const now = res.data
  return (
    <div className="space-y-6">
      <header>
        <Label className="text-secondary">Active backlog</Label>
        <h1 className="mt-1 text-4xl">Now</h1>
        <p className="mt-2 text-sm text-on-surface-variant">
          Что в работе сейчас. Источник: <code className="tabular">active-pipeline.md</code>, читается при
          каждом обращении.
        </p>
      </header>
      {/* Полоса свежести стоит НАД текстом, а не под ним: читать страницу,
          не зная, что она отстала, — ровно то, от чего она заводилась. */}
      <FreshnessBanner freshness={now.freshness} />
      {/* prose-стили руками: tailwind typography — еще одна зависимость ради
          одного view, а нужных правил здесь полтора десятка. */}
      <div className="now-prose max-w-4xl">
        {now.markdown && <NowContent text={now.markdown} />}
      </div>
    </div>
  )
}

function NowContent({ text }: { text: string }) {
  const renderer = useResource(() => import('./NowMarkdown'))
  if (renderer.status === 'loading') return <p>Загрузка…</p>
  // An open tab may reference an old chunk after a deployment.
  if (renderer.status === 'failed') return <pre className="whitespace-pre-wrap">{text}</pre>
  const Markdown = renderer.data.default
  return <Markdown text={text} />
}
