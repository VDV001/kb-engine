// @vitest-environment jsdom
import { readFileSync } from 'node:fs'
import { describe, expect, it, vi } from 'vitest'

describe.each(['template.html', 'index.html'])('Architecture map %s', (file) => {
  it('displays step metadata as literal text and retains hover highlighting', () => {
    const page = readFileSync(`../docs/architecture-map/${file}`, 'utf8')
    const start = page.indexOf('function renderSteps(')
    const end = page.indexOf('function highlight(', start)
    expect(start).toBeGreaterThanOrEqual(0)
    expect(end).toBeGreaterThan(start)
    const map = document.implementation.createHTMLDocument('')
    const title = map.createElement('h3')
    title.id = 'stepTitle'
    const host = map.createElement('div')
    host.id = 'steps'
    map.body.append(title, host)
    const highlight = vi.fn()
    const escape = (value) => {
      const text = map.createElement('span')
      text.textContent = value
      return text.innerHTML
    }
    const render = new Function('document', 'byId', 'highlight', 'esc',
      page.slice(start, end) + '\nreturn renderSteps')
    const renderSteps = render(map, { from: { title: 'Start & overview' } }, highlight, escape)

    renderSteps({ title: 'A < B', steps: [
      { n: '2 &lt; 3', from: 'from', to: 'unknown', call: 'Read <value>', detail: 'Literal & text', source: 'code.go:1', unverified: true },
    ] })

    const step = host.querySelector('.step')
    expect(title.textContent).toBe('A < B')
    expect(step.dataset.step).toBe('2 &lt; 3')
    expect(step.querySelector('.num').textContent).toBe('2 &lt; 3')
    expect(step.querySelector('.route').textContent).toBe('Start & overview → unknown')
    expect(step.querySelector('.call').textContent).toBe('Read <value>')
    expect(step.querySelector('.src').textContent).toBe('code.go:1')
    expect(step.classList.contains('unver')).toBe(true)
    step.dispatchEvent(new MouseEvent('mouseenter'))
    step.dispatchEvent(new MouseEvent('mouseleave'))
    expect(highlight.mock.calls).toEqual([['2 &lt; 3', true], ['2 &lt; 3', false]])
  })
})
