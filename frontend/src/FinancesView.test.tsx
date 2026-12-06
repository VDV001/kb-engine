// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { useState } from 'react'
import type { Finances } from './api'
import { FinancesView } from './FinancesView'

const calls = vi.hoisted(() => ({ add: vi.fn(), read: vi.fn() }))

const engine = vi.hoisted(() => ({
  value: {
    version: '0.9.0',
    commit: 'abc1234',
    built: '2026-08-12T00:00:00Z',
    sources: [{ flag: 'ledger', connected: false }],
  } as unknown,
}))

const emptySummary = {
  expenseCount: 0,
  expenses: '0.00',
  incomeCount: 0,
  income: '0.00',
  net: '0.00',
  byCategory: [],
  byAccount: [],
  byPlace: [],
  bySource: [],
  incomeBySource: [],
  bySubcategory: [],
  byMonth: [],
  byDay: [],
}

vi.mock('./api', () => ({
  api: {
    engine: async () => engine.value,
    financeSummary: async () => emptySummary,
    addTransaction: calls.add,
    finances: calls.read,
  },
}))

afterEach(cleanup)

// «Данных нет» и «данные не читаются» — разные ответы, и до этого они
// сливались в один экран с ложной инструкцией: владелец читал «запустите с
// --ledger и --from» при обоих уже переданных флагах и шел добавлять то, что
// стоит. Причина (одна негодная строка журнала) видна только в терминале, где
// висит serve.
describe('FinancesView — пустой экран объясняет причину', () => {
  it('журнал не прочитан: не советует флаги, отсылает к терминалу', async () => {
    engine.value = { sources: [{ flag: 'ledger', connected: true }] }
    render(<FinancesView finances={null} masked={false} />)

    expect(await screen.findByText(/не прочитан|не читается/i)).toBeTruthy()
    expect(screen.queryByText(/запустите serve с флагами/i)).toBeNull()
  })

  // В окне DVK причина приходит от прокси словами: ее и показываем, а не
  // «смотрите терминал serve», которого у человека в окне нет.
  it('журнал не прочитан, причина известна: показывает ее и что сделать', async () => {
    engine.value = { sources: [{ flag: 'ledger', connected: true }] }
    render(<FinancesView finances={null} financesError={'нет связи с сервером\nЧто сделать: проверьте адрес и VPN'} masked={false} />)

    const shown = await screen.findByText(/нет связи с сервером/)
    expect(shown.textContent).toContain('Что сделать: проверьте адрес и VPN')
    expect(screen.queryByText(/в терминале/i)).toBeNull()
  })

  it('леджер не подключен: называет флаги', async () => {
    engine.value = { sources: [{ flag: 'ledger', connected: false }] }
    render(<FinancesView finances={{ transactions: [], accounts: [] }} masked={false} />)

    expect(await screen.findByText(/--ledger/)).toBeTruthy()
  })

  // Третье состояние, которого прежде не существовало: файл передан, прочитан
  // и пуст. Совет добавить флаги здесь так же неверен, как и при отказе.
  it('леджер подключен и пуст: не советует флаги', async () => {
    engine.value = { sources: [{ flag: 'ledger', connected: true }] }
    render(<FinancesView finances={{ transactions: [], accounts: [] }} masked={false} />)

    expect(await screen.findByText(/пока пуст/i)).toBeTruthy()
    expect(screen.queryByText(/--ledger/)).toBeNull()
  })

  // Старая сборка сервера не сообщает о своих источниках. Выдуманная причина
  // хуже отсутствия причины, поэтому здесь остается прежний текст.
  it('сборка о источниках не сообщает: прежний текст', async () => {
    engine.value = { version: '0.9.0' }
    render(<FinancesView finances={{ transactions: [], accounts: [] }} masked={false} />)

    expect(await screen.findByText(/--ledger/)).toBeTruthy()
  })
})


it('сообщает об отсутствии подтверждённой записи и повторяет только чтение', async () => {
  engine.value = { sources: [{ flag: 'ledger', connected: true }] }
  const empty = { transactions: [], accounts: [] }
  const saved = { id: 'saved', date: '2026-12-06', amount: '1.25' }
  calls.add.mockReset().mockResolvedValueOnce(saved)
  calls.read.mockReset().mockResolvedValueOnce(empty).mockResolvedValueOnce({
    accounts: [], transactions: [{ ...saved, kind: 'expense', category: 'Еда' }],
  })
  render(<FinancesView finances={empty} masked={false} />)
  fireEvent.click(screen.getByRole('button', { name: 'Операция' }))
  fireEvent.change(screen.getByLabelText('Сумма'), { target: { value: '1.25' } })
  fireEvent.change(screen.getByLabelText('Категория'), { target: { value: 'Еда' } })
  fireEvent.click(screen.getByRole('button', { name: 'Записать' }))
  expect(await screen.findByText(/сервер принял операцию, но журнал пока её не показывает/i)).toBeTruthy()
  fireEvent.click(screen.getByRole('button', { name: 'Перечитать журнал' }))
  expect(await screen.findByText(/первая операция в журнале/)).toBeTruthy()
  expect(screen.queryByText(/сервер принял операцию, но журнал пока её не показывает/i)).toBeNull()
  expect(calls.add).toHaveBeenCalledTimes(1)
  expect(calls.read).toHaveBeenCalledTimes(2)
})


it('передаёт подтверждённое чтение окну, чтобы журнал сохранился при смене вкладки', async () => {
  engine.value = { sources: [{ flag: 'ledger', connected: true }] }
  const saved = { id: 'persisted', date: '2026-12-06', amount: '2.50' }
  calls.add.mockReset().mockResolvedValueOnce(saved)
  calls.read.mockReset().mockResolvedValueOnce({
    accounts: [], transactions: [{ ...saved, kind: 'expense', category: 'Еда' }],
  })
  function Window() {
    const [open, setOpen] = useState(true)
    const [journal, setJournal] = useState<Finances>({ accounts: [], transactions: [] })
    return <>
      <button type="button" onClick={() => setOpen(!open)}>Сменить вкладку</button>
      {open && <FinancesView finances={journal} masked={false} onJournalRead={setJournal} />}
    </>
  }
  render(<Window />)
  fireEvent.click(screen.getByRole('button', { name: 'Операция' }))
  fireEvent.change(screen.getByLabelText('Сумма'), { target: { value: '2.50' } })
  fireEvent.change(screen.getByLabelText('Категория'), { target: { value: 'Еда' } })
  fireEvent.click(screen.getByRole('button', { name: 'Записать' }))
  expect(await screen.findByText('Записано: первая операция в журнале')).toBeTruthy()
  fireEvent.click(screen.getByRole('button', { name: 'Сменить вкладку' }))
  fireEvent.click(screen.getByRole('button', { name: 'Сменить вкладку' }))
  expect(screen.queryByText(/журнал подключен и пока пуст/i)).toBeNull()
  expect(screen.getByRole('heading', { name: 'Журнал записей' })).toBeTruthy()
})
