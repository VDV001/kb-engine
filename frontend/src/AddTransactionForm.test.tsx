// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { AddError } from './api'
import { AddTransactionForm } from './AddTransactionForm'

const add = vi.hoisted(() => vi.fn())
vi.mock('./api', async (orig) => ({ ...(await orig<typeof import('./api')>()), api: { addTransaction: add } }))

beforeEach(() => add.mockReset())
afterEach(cleanup)

function fill(label: RegExp, value: string) {
  fireEvent.change(screen.getByLabelText(label), { target: { value } })
}

describe('AddTransactionForm', () => {
  it('без суммы запрос не уходит', async () => {
    render(<AddTransactionForm transactions={[]} accounts={[]} today="2026-11-06" onAdded={() => {}} />)
    fireEvent.click(screen.getByRole('button', { name: /записать/i }))
    expect(await screen.findByText(/введите сумму/i)).toBeTruthy()
    expect(add).not.toHaveBeenCalled()
  })

  it('показывает только рубль, доллар и евро в заданном порядке', () => {
    render(<AddTransactionForm transactions={[]} accounts={[]} today="2026-11-06" onAdded={() => {}} />)
    const currency = screen.getByRole('combobox', { name: 'Валюта' }) as HTMLSelectElement
    expect([...currency.options].map((option) => [option.value, option.text])).toEqual([
      ['RUB', 'Рубль'], ['USD', 'Доллар США'], ['EUR', 'Евро'],
    ])
    expect(currency.value).toBe('RUB')
  })

  it('записывает и сообщает, что записано, с поправками сервера', async () => {
    add.mockResolvedValue({ id: '01A', date: '2026-11-06', amount: '418.50', corrections: [{ field: 'place', typed: 'кб', used: 'К&Б' }] })
    const onAdded = vi.fn()
    render(<AddTransactionForm transactions={[]} accounts={[]} today="2026-11-06" onAdded={onAdded} />)
    fill(/сумма/i, '418,50')
    fill(/место/i, 'кб')
    fill(/^категория$/i, 'Еда')
    fireEvent.click(screen.getByRole('button', { name: /записать/i }))

    expect(await screen.findByText(/записано/i)).toBeTruthy()
    expect(screen.getByText(/К&Б/)).toBeTruthy()
    expect(add).toHaveBeenCalledWith(expect.objectContaining({ kind: 'expense', amount: '418,50', place: 'кб', date: '2026-11-06' }))
    expect(onAdded).toHaveBeenCalledTimes(1)
    expect((screen.getByLabelText(/сумма/i) as HTMLInputElement).value).toBe('') // готово к следующей
  })

  it('блокирует буквы, лишние копейки и ноль, не теряя поля', async () => {
    render(<AddTransactionForm transactions={[]} accounts={[]} today="2026-11-06" onAdded={() => {}} />)
    fill(/^категория$/i, 'Еда')
    fill(/место/i, 'Тестовый магазин')
    for (const amount of ['12а,50', '12,555', '0.00']) {
      fill(/^сумма$/i, amount)
      fireEvent.click(screen.getByRole('button', { name: /записать/i }))
      expect(await screen.findByRole('alert')).toBeTruthy()
      const input = screen.getByLabelText(/^сумма$/i) as HTMLInputElement
      expect(input.getAttribute('aria-invalid')).toBe('true')
      expect(input.value).toBe(amount)
      expect(document.activeElement).toBe(input)
    }
    expect((screen.getByLabelText('Место') as HTMLInputElement).value).toBe('Тестовый магазин')
    expect(add).not.toHaveBeenCalled()
  })

  it('предлагает подкатегории выбранной группы и сохраняет варианты из журнала', () => {
    render(<AddTransactionForm transactions={[
      { id: '1', date: '2026-11-06', kind: 'expense', amount: '1', category: 'Еда', subcategory: 'Оптовый магазин' },
      { id: '2', date: '2026-11-06', kind: 'expense', amount: '1', category: 'Ремонт и строительство', subcategory: 'Доска на заказ' },
    ]} accounts={[]} today="2026-11-06" onAdded={() => {}} />)
    const subcategory = screen.getByRole('combobox', { name: 'Подкатегория' }) as HTMLSelectElement
    expect(subcategory.disabled).toBe(true)
    fill(/^категория$/i, 'Еда')
    expect(within(subcategory).getByRole('option', { name: 'Оптовый магазин' })).toBeTruthy()
    fill(/^подкатегория$/i, 'Оптовый магазин')
    fill(/^категория$/i, 'Ремонт и строительство')
    expect(subcategory.value).toBe('')
    expect(within(subcategory).getByRole('option', { name: 'Доска на заказ' })).toBeTruthy()
    expect(within(subcategory).queryByRole('option', { name: 'Оптовый магазин' })).toBeNull()
  })

  it('сохраняет доход с собственной категорией и подкатегорией и принимает центы', async () => {
    add.mockResolvedValue({ id: '01I', date: '2026-11-06', amount: '19.99' })
    render(<AddTransactionForm transactions={[]} accounts={[]} today="2026-11-06" onAdded={() => {}} />)
    fireEvent.click(screen.getByRole('radio', { name: 'Доход' }))
    expect(screen.queryByLabelText('Место')).toBeNull()
    expect(screen.queryByLabelText('Счет')).toBeNull()
    fill(/^категория$/i, 'Работа')
    fill(/^подкатегория$/i, 'Премия')
    fill(/^сумма$/i, '19.99')
    fill(/^валюта$/i, 'USD')
    fireEvent.click(screen.getByRole('button', { name: /записать/i }))
    expect(await screen.findByRole('status')).toBeTruthy()
    expect(add).toHaveBeenCalledWith(expect.objectContaining({ kind: 'income', amount: '19.99', currency: 'USD', source: 'Работа → Премия' }))
  })

  it('берет валюту известного счета и объясняет несовпадение до записи', async () => {
    render(<AddTransactionForm transactions={[]} accounts={[
      { bank: 'Счет в долларах', balance: '0', updated: '', currency: 'USD' },
    ]} today="2026-11-06" onAdded={() => {}} />)
    fill(/^сумма$/i, '1,50')
    fill(/^категория$/i, 'Еда')
    fill(/^счет$/i, 'Счет в долларах')
    expect((screen.getByLabelText('Валюта') as HTMLSelectElement).value).toBe('USD')
    fill(/^валюта$/i, 'EUR')
    fireEvent.click(screen.getByRole('button', { name: /записать/i }))
    expect((await screen.findByRole('alert')).textContent).toContain('Валюта счёта — USD')
    expect(add).not.toHaveBeenCalled()
    fireEvent.click(screen.getByRole('radio', { name: 'Доход' }))
    fireEvent.click(screen.getByRole('radio', { name: 'Расход' }))
    expect((screen.getByLabelText('Валюта') as HTMLSelectElement).value).toBe('USD')
  })

  it('повтор: показывает найденную запись и пишет только по явной кнопке', async () => {
    add.mockRejectedValueOnce(new AddError(409, 'repeat: 2026-11-06 418.50 Такси'))
    add.mockResolvedValueOnce({ id: '01B', date: '2026-11-06', amount: '418.50' })
    render(<AddTransactionForm transactions={[]} accounts={[]} today="2026-11-06" onAdded={() => {}} />)
    fill(/сумма/i, '418,50')
    fill(/^категория$/i, 'Еда')
    fireEvent.click(screen.getByRole('button', { name: /записать/i }))

    expect(await screen.findByText(/уже есть/i)).toBeTruthy()
    expect(add).toHaveBeenCalledTimes(1)
    fireEvent.click(screen.getByRole('button', { name: /все равно записать/i }))
    expect(await screen.findByText(/записано/i)).toBeTruthy()
    expect(add).toHaveBeenLastCalledWith(expect.objectContaining({ force: true }))
  })
})
