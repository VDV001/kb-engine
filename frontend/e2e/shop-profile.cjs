// Профиль магазина на синтетических данных, #1000. Команда запуска в README.md.
const { chromium } = require('playwright')
const { join } = require('node:path')
const assert = require('node:assert/strict')
const run = async (page) => {
  const theme = process.env.DVK_SHOP_THEME === 'light' ? 'light' : 'dark'
  const context = await page
    .context()
    .browser()
    .newContext({
      viewport: { width: 1280, height: 860 },
      colorScheme: theme,
      reducedMotion: 'reduce',
      serviceWorkers: 'block',
    })
  try {
    const page = await context.newPage()
    page.setDefaultTimeout(4500)
    const errors = []
    page.on('pageerror', (e) => errors.push(e.message))
    await page.addInitScript((theme) => {
      localStorage.setItem('theme', theme)
      window.go = {
        main: {
          App: {
            MarketsManagementOzonAccounts: async () => [],
            Sources: async () => ({ sources: [], exclude: [] }),
            Tabs: async () => [],
            Modules: async () =>
              'chat finances stats access memory browser markets help'
                .split(' ')
                .map((id) => ({ id, enabled: true })),
            Accents: async () => ({ off: [] }),
            UpdateState: async () => ({}),
            IndexStatus: async () => ({ indexed: 1, skipped: 0, building: false }),
            ServerStates: async () => [],
            Connections: async () => [],
            ChatSettings: async () => ({ url: 'https://text.example/v1', model: 'example/text' }),
            Portrait: async () => ({}),
            Chats: async () => [],
          },
        },
      }
    }, theme)
    await context.route('**/*', (route) => {
      const url = new URL(route.request().url())
      if (url.origin !== 'https://dvk.test') return route.abort()
      const path = url.pathname,
        base = join(__dirname, '../..') + '/'
      const file = (s) => route.fulfill({ path: base + s }).catch(() => route.abort())
      if (path === '/browser/') return file('internal/adapter/cdpbrowser/start.html')
      if (path === '/app/' || path.startsWith('/app/assets/'))
        return file('frontend/dist/' + (path === '/app/' ? 'index.html' : path.slice(5)))
      if (['/market-report/', '/market-report/app.js', '/market-report/style.css'].includes(path))
        return file('internal/adapter/marketledger/web/' + (path.split('/').pop() || 'index.html'))
      if (path.startsWith('/market-report/')) return route.fulfill({ json: {} })
      if (path.startsWith('/app/api/'))
        return route.fulfill({ status: 503, json: { error: 'Сервис недоступен' } })
      if (path.startsWith('/api/')) return route.fulfill({ json: { indexed: 1, skipped: 0, hits: [] } })
      if (path === '/favicon.ico') return route.abort()
      return file('desktop/frontend' + (path === '/' ? '/index.html' : path))
    })
    // Expose the actual input handlers and table without a Seller account or a backend.
    const seedShop = (n) => {
      sh.v = {
        source: 'ozon',
        path: 'test',
        hints: {},
        products: Array.from({ length: n }, (_, i) => ({
          sku: String(300000 + i).padStart(10, '0'),
          article: i % 13 === 0 ? '' : 'DVK-' + String(i).padStart(5, '0'),
          name:
            (i % 17 === 0 ? 'Ёлка ' : 'Товар ') +
            String(i).padStart(5, '0') +
            ' ' +
            (i % 5 === 0 ? 'Футболка Синяя ' : 'Костюм Светлый ') +
            (i % 7 === 0 ? 'новаяколлекция'.repeat(5) : ''),
          ordered: i % 79,
          issues: [],
          stock: 10,
          buyout: 0,
          refuse: 0,
          cancel: 0,
          orderedSum: 0,
          reviews: 0,
          delivered: 0,
          boughtOut: 0,
          refused: 0,
          returned: 0,
          cancelled: 0,
          profit: i % 9 === 0 ? null : 150 - (i % 187),
        })),
      }
      Object.assign(sh, { q: '', sel: 0, sort: 'ordered', dir: -1, only: null, issue: '' })
      for (const id of ['sh-grid', 'sh-filters', 'sh-results', 'mk-shop'])
        document.getElementById(id).hidden = false
      shTable()
    }
    const phases = [], audit = process.env.DVK_SHOP_AUDIT || '', footprints = [], checks = []
    const measure = audit !== 'only' && audit !== 'memory'
    const numbers = process.argv.length > 2 ? process.argv.slice(2).map(Number) : [1500, 5000, 10000],
      samples = [],
      long = []
    for (const n of numbers) {
      assert.ok(Number.isSafeInteger(n) && n >= 1500 && n <= 10000, 'size 1500..10000')
      await page.goto('https://dvk.test/')
      await page.waitForFunction((theme) => document.documentElement.dataset.theme === theme, theme)
      await page.bringToFront()
      await page.click('[data-tab="module:markets"]')
      await page.click('[data-mk-tab="shop"]')
      const q = page.locator('#sh-q')
      await page.evaluate(seedShop, n)
      await q.waitFor({ state: 'visible' })
      await page.evaluate(() => {
        window.shopLong = []
        window.activeShop = null
        new PerformanceObserver((list) =>
          shopLong.push(...list.getEntries().map((e) => [e.startTime, e.duration])),
        ).observe({ type: 'longtask', buffered: false })
        const old = { list: shList, card: shCard, table: shTable }

        const wrap = (name, f) =>
          function (...a) {
            const s = performance.now()
            try {
              return f(...a)
            } finally {
              if (activeShop) activeShop[name] += performance.now() - s
            }
          }
        shList = wrap('list', old.list)
        shCard = wrap('card', old.card)
        shTable = wrap('table', old.table)
        const table = document.querySelector('#sh-table'),
          proto = Object.getOwnPropertyDescriptor(Element.prototype, 'innerHTML')
        // This counter covers only assignments to table.innerHTML; compare total table time across renderers.
        Object.defineProperty(table, 'innerHTML', {
          get() {
            return proto.get.call(this)
          },
          set(v) {
            let t = performance.now()
            try {
              proto.set.call(this, v)
            } finally {
              if (activeShop) activeShop.tableInnerHTML += performance.now() - t
            }
          },
        })
        window.beginShop = () => {
          activeShop = {
            priorSelection: sh.sel,
            list: 0,
            card: 0,
            table: 0,
            tableInnerHTML: 0,
            first: null,
            last: null,
            count: 0,
            queries: [],
          }
          shopLong.length = 0
        }
        for (const el of [document.querySelector('#sh-q'), table])
          for (const name of ['input', 'click'])
            el.addEventListener(
              name,
              (e) => {
                if (!activeShop) return
                if (e.type === 'click' && !e.target.closest('[data-sh-sort]')) return
                const now = performance.now()
                activeShop.first ??= now
                activeShop.last = now
                activeShop.count++
                if (e.type === 'input') activeShop.queries.push(e.target.value)
              },
              true,
            )
        window.endShop = async (which) => {
          // Two rAF callbacks bracket a rendering opportunity. This is not photon latency.
          const t = await new Promise((r) =>
            requestAnimationFrame(() => requestAnimationFrame(() => r(performance.now()))),
          )
          const a = activeShop
          activeShop = null
          await new Promise((resolve) => setTimeout(resolve, 0))
          const normalize = (s) => s.toLocaleLowerCase('ru').split('ё').join('е'),
            q = normalize(document.querySelector('#sh-q').value.trim()),
            v = sh.v.products
          const compare = (a, b) => {
            const k =
              which.startsWith('name') && which !== 'name'
                ? 'name'
                : which.startsWith('profit')
                  ? 'profit'
                  : sh.sort
            const direction = which.endsWith('Asc') ? 1 : which.endsWith('Desc') ? -1 : sh.dir
            if (k === 'name') return direction * a.p.name.localeCompare(b.p.name, 'ru')
            let x = a.p[k],
              y = b.p[k]
            if (k === 'profit' && (x == null || y == null)) return Number(x == null) - Number(y == null)
            return direction * ((x ?? 0) - (y ?? 0))
          }
          const ranked = v.map((p, i) => ({ p, i })).sort(compare)
          const find = (text) => ranked
            .filter(({ p }) => [p.name, p.article, p.sku].some((x) => normalize(x).includes(text)))
            .map((r) => r.i)
          const expected = find(q)
          let selection = a.priorSelection
          for (const query of a.queries.length ? a.queries.map((text) => normalize(text.trim())) : [q]) {
            const hits = query === q ? expected : find(query)
            if (!hits.includes(selection)) selection = hits[0] ?? -1
          }
          // Validate the logical result plus real row content, including mounted rows in the long table.
          const rows = [...table.querySelectorAll('tbody tr[data-sh-n]:not([hidden])')]
          const selected = table.querySelector('tbody [aria-selected="true"]:not([hidden])')
          const heading = document.querySelector('#sh-card h3')?.textContent || ''
          const windowed = table.hasAttribute('aria-rowcount')
          const positions = rows.map((row, i) => windowed ? Number(row.getAttribute('aria-rowindex')) - 2 : i)
          let sizeMatches = expected.length === rows.length
          if (windowed) {
            const logical = shList(), box = document.querySelector('#sh-results')
            const height = parseFloat(table.style.getPropertyValue('--sh-window-row'))
            const first = Math.floor(box.scrollTop / height)
            const last = Math.min(expected.length, Math.ceil((box.scrollTop + box.clientHeight - table.tHead.offsetHeight) / height))
            const mounted = new Set(positions)
            const covers = Array.from({ length: Math.max(0, last - first) }, (_, i) => first + i)
              .every((pos) => mounted.has(pos))
            sizeMatches = Number(table.getAttribute('aria-rowcount')) === expected.length + 1 &&
              logical.length === expected.length && logical.every((index, i) => index === expected[i]) &&
              (rows.length > 0) === (expected.length > 0) && covers
          }
          const valid =
            sh.q.trim() === document.querySelector('#sh-q').value.trim() &&
            (which !== 'rapid' || q === 'елка') && sizeMatches &&
            rows.every((row, i) => {
              const x = Number(row.dataset.shN), first = row.cells[0], pos = positions[i]
              return expected[pos] === x && (!i || pos > positions[i - 1]) &&
                first.firstChild.textContent === v[x].name &&
                first.querySelector('.sku').textContent.includes(v[x].sku)
            }) &&
            sh.sel === selection && heading === (v[selection]?.name || '') &&
            (rows.some((row) => Number(row.dataset.shN) === selection)
              ? Number(selected?.dataset.shN) === selection
              : selected === null)
          return {
            ...a,
            firstFrame: a.first === null ? null : t - a.first,
            lastFrame: a.last === null ? null : t - a.last,
            valid,
            rows: expected.length,
            mountedRows: rows.length,
            long: shopLong.filter((x) => x[0] + x[1] >= a.first && x[0] <= t).map((x) => x[1]),
            dir: sh.dir,
            sort: sh.sort,
          }
        }
      })
      const prof = await page.context().newCDPSession(page)
      await prof.send('Profiler.enable')
      await prof.send('Profiler.setSamplingInterval', { interval: 1000 })
      const selectors = { profit: '[data-sh-sort="profit"]', name: '[data-sh-sort="name"]' }
      const cases = [
        ['name', async () => q.pressSequentially('Фут', { delay: 8 })],
        ['sku', async () => q.fill('0000300231')],
        [
          'articlePaste',
          async () => {
            await q.focus()
            await page.evaluate(() => {
              let el = document.getElementById('sh-q')
              el.value = 'DVK-00012'
              el.dispatchEvent(
                new InputEvent('input', { bubbles: true, inputType: 'insertFromPaste', data: 'DVK-00012' }),
              )
            })
          },
        ],
        [
          'clearDelete',
          async () => {
            await q.fill('Футболка')
            await page.evaluate(() => beginShop())
            await q.press('ControlOrMeta+a')
            await q.press('Backspace')
          },
        ],
        ['miss', async () => q.fill('Нет такого 10000XYZ')],
        ['profitDesc', async () => page.click(selectors.profit)],
        ['profitAsc', async () => page.click(selectors.profit)],
        ['nameAsc', async () => page.click(selectors.name)],
        ['nameDesc', async () => page.click(selectors.name)],
        [
          'rapid',
          async () =>
            page.evaluate(() => {
              const el = document.querySelector('#sh-q')
              for (let s of ['к', 'ко', 'кос', 'Елка']) {
                el.value = s
                el.dispatchEvent(new InputEvent('input', { bubbles: true, inputType: 'insertText' }))
              }
            }),
        ],
      ]
      // Discard one warm-up for every operation and size.
      for (let i = 0; measure && i <= 7; i++)
        for (const [caseName, f] of cases) {
          await q.fill('')
          if (caseName.endsWith('Asc') || caseName.endsWith('Desc'))
            await page.evaluate(
              ({ c }) => {
                sh.sort = c.startsWith('profit')
                  ? c === 'profitAsc'
                    ? 'profit'
                    : 'ordered'
                  : c === 'nameDesc'
                    ? 'name'
                    : 'ordered'
                sh.dir = c === 'profitAsc' ? -1 : 1
              },
              { c: caseName },
            )
          if (i === 7 && caseName === 'rapid') await prof.send('Profiler.start')
          await page.evaluate(() => beginShop())
          await f()
          const r = await page.evaluate((k) => endShop(k), caseName)
          if (caseName.endsWith('Asc') || caseName.endsWith('Desc')) {
            assert.equal(r.sort, caseName.startsWith('profit') ? 'profit' : 'name')
            assert.equal(r.dir, caseName.endsWith('Asc') ? 1 : -1)
          }
          assert.ok(r.valid && r.count && r.firstFrame !== null, JSON.stringify({ caseName, n, i, r }))
          if (i === 7 && caseName === 'rapid') {
            let profile = (await prof.send('Profiler.stop')).profile
            let counts = {}
            for (let id of profile.samples || []) {
              let name = profile.nodes.find((node) => node.id === id)?.callFrame.functionName || '(anonymous)'
              counts[name] = (counts[name] || 0) + 1
            }
            long.push([
              n,
              Object.entries(counts)
                .sort((a, b) => b[1] - a[1])
                .slice(0, 8),
            ])
          }

          if (i > 0) samples.push({ n, i, caseName, ...r })
        }
      // Separate warmed pass on the same catalog. Keep the timing hooks out of production.
      const detail = await page.evaluate(async () => {
        const table = document.querySelector('#sh-table'),
          query = document.querySelector('#sh-q')
        const saved = Array.prototype.sort,
          timed = []
        let sorting = 0
        const prior = shList
        for (const q of ['', 'фут', '0000300231']) {
          query.value = q
          query.dispatchEvent(new Event('input', { bubbles: true }))
          const reference = prior()
          for (let k = 0; k <= 7; k++) {
            sorting = 0
            const start = performance.now()
            let result
            try {
              Array.prototype.sort = function (...args) {
                const t = performance.now()
                try {
                  return saved.apply(this, args)
                } finally {
                  sorting += performance.now() - t
                }
              }
              result = prior()
            } finally {
              Array.prototype.sort = saved
            }
            const total = performance.now() - start
            if (result.length !== reference.length || result.some((v, i) => v !== reference[i]))
              throw Error('изменился состав выдачи')
            if (k) timed.push([q, total - sorting, sorting])
          }
        }
        const row = table.querySelector('tbody tr[data-sh-n]:not([hidden])')
        if (!row || !row.innerText.includes('0000300231')) throw Error('SKU missing')
        query.focus()
        query.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))
        const count = table.hasAttribute('aria-rowcount')
          ? Number(table.getAttribute('aria-rowcount')) - 1
          : table.querySelectorAll('tbody tr[data-sh-n]:not([hidden])').length
        if (query.value || sh.q || count !== sh.v.products.length) throw Error('Escape')
        query.value = '000030023'
        query.dispatchEvent(new Event('input', { bubbles: true }))
        if (sh.sel === 231) table.querySelector('[data-sh-n="232"]').click()
        if (sh.sel === 231) throw Error('select a different product first')
        const chosen = table.querySelector('tbody [data-sh-n="231"]')
        chosen.click()
        const verify = () => {
          const row = table.querySelector('tbody tr[aria-selected=true]')
          const h = document.querySelector('#sh-card h3')
          return row?.dataset.shN === '231' && h?.textContent === sh.v.products[231].name
        }
        if (!verify()) throw Error('selection')
        query.value = '000030023'
        query.dispatchEvent(new Event('input', { bubbles: true }))
        if (!verify()) throw Error('selection lost')
        query.value = '0000300232'
        query.dispatchEvent(new Event('input', { bubbles: true }))
        if (sh.sel !== 232 || document.querySelector('#sh-card h3')?.textContent !== sh.v.products[232].name)
          throw Error('stale selection')
        return timed
      })
      phases.push([n, detail])
      if (audit) {
        footprints.push([n, await shopFootprint(page, prof)])
        if (audit !== 'memory') checks.push([n, await shopRegression(page)])
      }
      await prof.detach()
    }
    assert.deepEqual(errors, [])
    const out = {
      samples,
      phases,
      footprints,
      checks,
      long,
      errors,
      browser: page.context().browser().version(),
      ua: await page.evaluate(() => navigator.userAgent),
      viewport: page.viewportSize(),
      theme,
    }
    return out
  } finally {
    await context.close()
  }
}
async function shopFootprint(page, session) {
  const sizes = {}
  for (const [key, query] of [['all', ''], ['singleSKU', '0000300231']]) {
    await page.locator('#sh-q').fill(query)
    await page.evaluate(() => new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(done))))
    // Count retained nodes and heap separately from the latency samples.
    await session.send('HeapProfiler.collectGarbage')
    const counters = await session.send('Memory.getDOMCounters')
    const heap = await session.send('Runtime.getHeapUsage')
    const table = await page.evaluate(() => ({
      renderedRows: document.querySelectorAll('#sh-table tbody tr[data-sh-n]:not([hidden])').length,
      attachedRows: document.querySelectorAll('#sh-table tbody tr[data-sh-n]').length,
      elements: document.querySelector('#sh-table').querySelectorAll('*').length,
    }))
    sizes[key] = { ...table, nodes: counters.nodes, jsHeapBytes: heap.usedSize }
  }
  return sizes
}

async function shopRegression(page) {
  await page.locator('#sh-q').fill('')
  const navigation = await page.evaluate(() => {
    const table = document.querySelector('#sh-table'), box = document.querySelector('#sh-results')
    const kept = table.querySelectorAll('tbody tr[data-sh-n]:not([hidden])')[8]
    const sort = table.querySelector('[data-sh-sort="profit"]')
    kept.click()
    kept.focus({ preventScroll: true })
    box.scrollTop = 700
    box.scrollLeft = 100
    const top = box.scrollTop, left = box.scrollLeft
    sort.click()
    const row = table.querySelector(`[data-sh-n="${kept.dataset.shN}"]`)
    if (document.activeElement !== row || !row || row.getAttribute('aria-selected') !== 'true') throw Error('sorting lost focused SKU')
    if (box.scrollTop !== top || box.scrollLeft !== left) throw Error('sorting lost scroll')
    const order = shList(), pos = order.indexOf(Number(row.dataset.shN))
    const next = order[pos + 1]
    if (next === undefined) throw Error('missing next row')
    row.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowDown', bubbles: true }))
    if (Number(document.activeElement?.dataset.shN) !== next || document.activeElement.getAttribute('aria-selected') !== 'true')
      throw Error('keyboard selected stale row')
    sort.focus({ preventScroll: true })
    sort.click()
    if (document.activeElement !== sort) throw Error('sorting button lost focus')
    return { top, left, selected: next }
  })
  assert.ok(navigation.top > 0 && navigation.left > 0)
  await page.locator('#sh-q').fill('Футболка')
  const filtered = await page.evaluate(async () => {
    const box = document.querySelector('#sh-results')
    const table = document.querySelector('#sh-table')
    const windowed = table.hasAttribute('aria-rowcount')
    box.scrollTop = 0
    await new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(done)))
    const visible = () => [...table.querySelectorAll('tbody tr[data-sh-n]:not([hidden])')]
    const arrow = (row, step) => {
      const order = shList(), index = order.indexOf(Number(row.dataset.shN))
      const expected = order[index + step]
      if (expected === undefined) throw Error('fixture needs another logical row')
      row.dispatchEvent(new KeyboardEvent('keydown', { key: step === 1 ? 'ArrowDown' : 'ArrowUp', bubbles: true }))
      const current = document.activeElement
      if (Number(current.dataset.shN) !== expected || current.getAttribute('aria-selected') !== 'true')
        throw Error('wrong neighbor while filtering')
      return current
    }
    const rows = visible()
    // Small table: cross hidden neighbors. Large table: cross the mounted range.
    const start = windowed ? rows[rows.length - 1] : rows.find((row) => row.nextElementSibling?.hidden)
    if (!start) throw Error('fixture lacks an edge row')
    start.focus({ preventScroll: true })
    const next = arrow(start, 1)
    const again = arrow(next, -1)
    if (again.dataset.shN !== start.dataset.shN) throw Error('ArrowUp did not return to the starting SKU')
    document.querySelector('[data-sh-sort="name"]').click()
    if (document.activeElement?.dataset.shN !== start.dataset.shN) throw Error('filtered sort lost focus')
    const sorted = shList(), index = sorted.indexOf(Number(start.dataset.shN))
    const chosen = arrow(document.activeElement, index === sorted.length - 1 ? -1 : 1)
    return { chosen: Number(chosen.dataset.shN), windowed }
  })
  await page.locator('#sh-q').fill('')
  await page.waitForFunction((selected) => sh.sel === selected &&
    document.querySelector('#sh-card h3')?.textContent === sh.v.products[selected].name, filtered.chosen)
  if (filtered.windowed) {
    const tail = await page.evaluate(async () => {
      const box = document.querySelector('#sh-results'), table = document.querySelector('#sh-table')
      box.scrollTop = box.scrollHeight
      await new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(done)))
      const last = table.querySelector('tbody tr[data-sh-n]:last-of-type')
      if (!last || Number(last.dataset.shN) !== shList().at(-1)) throw Error('last logical row is missing')
      const height = last.getBoundingClientRect().height
      const ideal = parseFloat(table.style.getPropertyValue('--sh-window-row'))
      if (Math.abs(height - ideal) > 1) throw Error('row height does not match spacers: ' + height)
      return Number(last.dataset.shN)
    })
    filtered.tail = tail
    const focusEdge = (backwards) => page.evaluate(async (reverse) => {
      const box = document.querySelector('#sh-results')
      document.querySelector('#sh-q').focus({ preventScroll: true })
      box.scrollTop = Math.floor(box.scrollHeight / 2)
      await new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(done)))
      const rows = [...document.querySelectorAll('#sh-table tbody tr[data-sh-n]')]
      const row = reverse ? rows[0] : rows.at(-1)
      const pos = Number(row.getAttribute('aria-rowindex')) - 2
      const order = shList(), index = order[pos + (reverse ? -1 : 1)]
      if (index === undefined) throw Error('Tab fixture reached the end of the whole table')
      const controls = row.querySelectorAll('button')
      const control = reverse ? row : controls[controls.length - 2]
      if (!control || (!reverse && !control.hasAttribute('data-sh-copy'))) throw Error('Tab fixture needs a copy control')
      control.focus({ preventScroll: true })
      return { index, row: Number(row.dataset.shN) }
    }, backwards)
    const activeInRow = () => page.evaluate(() => {
      const active = document.activeElement
      return { index: Number(active.closest('[data-sh-n]')?.dataset.shN), tag: active.tagName, sku: active.hasAttribute('data-open-url') }
    })
    const forward = await focusEdge(false)
    await page.keyboard.press('Tab')
    assert.deepEqual(await activeInRow(), { index: forward.row, tag: 'BUTTON', sku: true })
    await page.keyboard.press('Tab')
    assert.deepEqual(await activeInRow(), { index: forward.index, tag: 'TR', sku: false })
    const back = await focusEdge(true)
    await page.keyboard.press('Shift+Tab')
    assert.deepEqual(await activeInRow(), { index: back.index, tag: 'BUTTON', sku: true })
    filtered.tab = [forward.index, back.index]
  }

  await page.evaluate(() => {
    const app = window.go.main.App, original = sh.v
    const build = (cabinet) => ({
      ...original, path: cabinet, file: `Ozon · ${cabinet}`, counts: {}, problems: [],
      total: { ordered: 24, orderedSum: 4800, buyout: 0.8, boughtOut: 18, cancel: 0, cancelled: 0, refuse: 0, refused: 0, stock: 15 },
      from: '2026-12-01', to: '2026-12-24', windowFrom: '2026-12-01', windowTo: '2026-12-24', periodDays: 24,
      products: original.products.slice(1, 4).map((p, i) => ({
        ...p, name: `${cabinet} · ${p.name}`, article: 'FIX-' + i, profit: 900,
        money: { units: 2, total: 900, sales: 1000, commission: 100, delivery: 0, partners: 0, other: 0, cost: 0, unitCost: 0, hasCost: false },
      })),
    })
    const accounts = ['primary', 'other'].map((id) => ({ id, name: id, kind: 'ozon', enabled: true }))
    window.fixtureMarkets = { calls: [], report: build }
    app.Connections = async () => accounts
    app.MarketsOzon = async (id) => {
      fixtureMarkets.calls.push(['load', id])
      return build(id)
    }
    app.MarketsOzonPeriod = (id) => {
      fixtureMarkets.calls.push(['period', id])
      return new Promise((resolve) => { fixtureMarkets.finish = resolve })
    }
    app.MarketsSetCost = async (id, article, raw) => {
      fixtureMarkets.calls.push(['cost', id, article, raw])
      if (raw === '65') return new Promise((resolve) => { fixtureMarkets.finishCost = resolve })
      return Number(raw)
    }
    shRenderCabinets(accounts, 'primary')
  })
  await page.locator('#sh-ozon').click()
  await page.waitForFunction(() => !sh.loading && sh.v.path === 'primary')
  const row = page.locator('#sh-table tbody tr[data-sh-n="0"]')
  await row.click()
  const input = page.locator('#sh-card input[data-sh-cost]')
  await input.fill('50')
  await page.evaluate(() => {
    const input = document.querySelector('#sh-card input[data-sh-cost]'), query = document.querySelector('#sh-q')
    const totals = document.querySelector('#sh-kpis').textContent
    const report = JSON.stringify(sh.v)
    const calls = fixtureMarkets.calls.length
    input.focus()
    query.value = sh.v.products[0].sku
    query.dispatchEvent(new InputEvent('input', { bubbles: true }))
    if (document.activeElement !== input || input.value !== '50' || !input.isConnected) throw Error('search lost cost draft')
    if (JSON.stringify(sh.v) !== report || document.querySelector('#sh-kpis').textContent !== totals) throw Error('search mutated totals')
    if (fixtureMarkets.calls.length !== calls) throw Error('search called Seller')
  })
  await input.press('Tab')
  await page.waitForFunction(() => sh.v.products[0].profit === 800)
  const profit = await page.evaluate(() => {
    const headings = [...document.querySelector('#sh-table').tHead.rows[0].cells]
    const index = headings.findIndex((cell) => cell.querySelector('[data-sh-sort="profit"]'))
    return document.querySelector('#sh-table [data-sh-n="0"]').cells[index].textContent
  })
  assert.ok(profit.includes('800'), profit)

  await input.fill('65')
  await page.evaluate(() => {
    const field = document.querySelector('#sh-card input[data-sh-cost]')
    field.dispatchEvent(new Event('change', { bubbles: true }))
  })
  await page.waitForFunction(() => !!fixtureMarkets.finishCost)
  await input.fill('90')
  await page.evaluate(() => fixtureMarkets.finishCost(65))
  await page.waitForFunction(() => sh.v.products[0].profit === 770)
  assert.equal(await input.inputValue(), '90')
  assert.equal(await page.locator('#sh-card form[data-sh-unit] input[name="cost"]').inputValue(), '65')
  await page.waitForFunction(() => document.querySelector('#sh-card [data-sh-money]').textContent.includes('770'))
  // Return to the value at focus. This blur should need no second save.
  await input.fill('50')
  await page.locator('#sh-q').focus()
  await page.waitForFunction(() => document.querySelector('#sh-card input[data-sh-cost]')?.value === '65')

  await page.evaluate(() => { window.fixtureMarkets.stale = shPeriod('2026-12-23', '2026-12-24') })
  await page.waitForFunction(() => !!fixtureMarkets.finish)
  await page.locator('#sh-cab').selectOption('other')
  await page.locator('#sh-ozon').click()
  await page.waitForFunction(() => !sh.loading && sh.v.path === 'other' && document.querySelector('#sh-card h3')?.textContent.startsWith('other'))
  const seller = await page.evaluate(async () => {
    fixtureMarkets.finish(fixtureMarkets.report('primary'))
    await fixtureMarkets.stale
    if (sh.v.path !== 'other' || sh.v.products[0].profit !== 900) throw Error('stale period or cost leaked into selected seller')
    const active = document.querySelector(`#sh-table [data-sh-n="${sh.sel}"]`)
    if (!active?.textContent.includes('other') || !document.querySelector('#sh-card h3')?.textContent.includes('other'))
      throw Error('old seller rows or detail: ' + JSON.stringify({ selection: sh.sel, query: sh.q, row: active?.textContent, title: document.querySelector('#sh-card h3')?.textContent, first: document.querySelector('#sh-table tbody tr:not([hidden])')?.cells[0].textContent }))
    return { path: sh.v.path, calls: fixtureMarkets.calls }
  })
  assert.deepEqual(seller.calls, [
    ['load', 'primary'],
    ['cost', 'primary', 'FIX-0', '50'],
    ['cost', 'primary', 'FIX-0', '65'],
    ['period', 'primary'],
    ['load', 'other'],
  ])
  return { navigation, filtered, profit, repeatedCost: 770, unitCost: 65, seller }
}

async function main() {
  const browser = await chromium.launch({
    headless: process.env.HEADED !== '1',
    executablePath: process.env.DVK_CHROMIUM_BIN,
  })
  try {
    console.log(JSON.stringify(await run(await browser.newPage())))
  } finally {
    await browser.close()
  }
}
main().catch((err) => {
  console.error(err)
  process.exitCode = 1
})
