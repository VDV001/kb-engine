import { useMemo, useRef, useState } from 'react'
import { AddError, api } from './api'
import type { Account, Transaction, TransactionAdded } from './api'
import { addFailure, emptyAddForm, suggestions, toAddRequest } from './financeAdd'
import type { AddForm } from './financeAdd'
import { financeCategoryChoices } from './financeCategories'

const FIELD_NAME: Record<string, string> = {
  place: 'место', category: 'категория', subcategory: 'подкатегория', source: 'источник', account: 'счет',
}

const inputClass = 'label w-full rounded border border-outline-variant bg-surface px-3 py-1.5 text-xs'

const currencies = [
  ['RUB', 'Рубль'],
  ['USD', 'Доллар США'],
  ['EUR', 'Евро'],
] as const

const supportsCurrency = (value: string) => currencies.some(([code]) => code === value)

const amountPattern = '-?[0-9]+([.,][0-9]{1,2})?'
const numericAmount = new RegExp(`^${amountPattern}$`)

/**
 * Форма операции в «Финансах» (#435): то же, что kbengine fin add. Подсказки
 * полей — из журнала, правила записи — у сервера. «Такая запись уже есть» —
 * не ошибка, а вопрос: повтор пишется только по явной кнопке.
 */
export function AddTransactionForm({
  transactions,
  accounts,
  today,
  onAdded,
}: {
  transactions: Transaction[]
  accounts: Account[]
  today: string
  onAdded: (added: TransactionAdded) => void
}) {
  const [form, setForm] = useState<AddForm>(() => emptyAddForm(today))
  const [busy, setBusy] = useState(false)
  const [failure, setFailure] = useState<(ReturnType<typeof addFailure> & { field?: 'amount' | 'currency' | 'category' }) | null>(null)
  const [done, setDone] = useState<TransactionAdded | null>(null)
  const hints = useMemo(() => suggestions(transactions), [transactions])
  const categories = useMemo(() => financeCategoryChoices(form.kind, transactions), [form.kind, transactions])
  const expense = form.kind === 'expense'
  const categoryKey = expense ? 'category' : 'incomeCategory'
  const subcategoryKey = expense ? 'subcategory' : 'incomeSubcategory'
  const amountField = useRef<HTMLInputElement>(null)
  const accountCurrency = (name: string) => {
    const account = accounts.find((item) => item.bank.trim().toLowerCase() === name.trim().toLowerCase())
    return account ? (account.currency || 'RUB').toUpperCase() : undefined
  }
  const set = (k: keyof AddForm) => (e: { target: { value: string } }) => {
    const value = e.target.value
    setForm((f) => {
      if (k === 'account') {
        const currency = accountCurrency(value)
        if (currency && supportsCurrency(currency)) return { ...f, account: value, currency }
      }
      if (k === categoryKey) return { ...f, [k]: value, [subcategoryKey]: '' }
      return { ...f, [k]: value }
    })
    setFailure(null)
  }

  const changeKind = (kind: AddForm['kind']) => {
    setForm((f) => {
      if (f.kind === kind) return f
      const currency = kind === 'expense' ? accountCurrency(f.account) : undefined
      return { ...f, kind, currency: currency && supportsCurrency(currency) ? currency : f.currency }
    })
    setFailure(null)
  }

  async function submit(force: boolean) {
    if (busy) return
    const amount = form.amount.trim()
    if (!numericAmount.test(amount) || !/[1-9]/.test(amount)) {
      setFailure({ kind: 'bad', field: 'amount', message: amount
        ? 'Введите ненулевую сумму цифрами. Дробная часть — до двух знаков, например 125,50.'
        : 'Введите сумму' })
      amountField.current?.focus()
      return
    }
    if (expense && !form.category) {
      setFailure({ kind: 'bad', field: 'category', message: 'Выберите категорию расхода' })
      return
    }
    const expectedCurrency = expense ? accountCurrency(form.account) : undefined
    if (expectedCurrency && form.currency !== expectedCurrency) {
      setFailure({ kind: 'bad', field: 'currency', message: supportsCurrency(expectedCurrency)
        ? `Валюта счёта — ${expectedCurrency}. Выберите соответствующую валюту или другой счёт.`
        : `Валюта счёта — ${expectedCurrency}. В форме доступны рубли, доллары США и евро. Выберите другой счёт.` })
      return
    }
    setBusy(true)
    setDone(null)
    try {
      const tz = Intl.DateTimeFormat().resolvedOptions().timeZone
      const added = await api.addTransaction(toAddRequest(form, tz, force))
      setDone(added)
      setFailure(null)
      // Дата, вид, счет и валюта остаются: подряд обычно вносят несколько
      // операций одного дня с одного счета.
      setForm((f) => ({ ...f, amount: '', place: '', description: '', [f.kind === 'expense' ? 'subcategory' : 'incomeSubcategory']: '' }))
      onAdded(added)
    } catch (e) {
      setFailure(e instanceof AddError ? addFailure(e.status, e.text) : { kind: 'server', message: String(e) })
    } finally {
      setBusy(false)
    }
  }

  const field = (k: keyof AddForm, label: string, list?: string[], type = 'text', placeholder?: string) => (
    <label className="block">
      <span id={`add-${k}-label`} className="label mb-1 block text-[10px] opacity-60">{label}</span>
      <input
        type={type}
        value={form[k]}
        onChange={set(k)}
        list={list?.length ? `add-${k}` : undefined}
        ref={k === 'amount' ? amountField : undefined}
        inputMode={k === 'amount' ? 'decimal' : undefined}
        required={k === 'amount'}
        pattern={k === 'amount' ? amountPattern : undefined}
        aria-labelledby={`add-${k}-label`}
        aria-invalid={failure?.field === k ? true : undefined}
        aria-describedby={failure?.field === k ? `add-${k}-error` : undefined}
        placeholder={placeholder}
        className={inputClass}
      />
      {failure?.field === k && (
        <span id={`add-${k}-error`} role="alert" className="mt-1 block text-xs text-error">{failure.message}</span>
      )}
      {list && list.length > 0 && (
        <datalist id={`add-${k}`}>
          {list.slice(0, 50).map((v) => (
            <option key={v} value={v} />
          ))}
        </datalist>
      )}
    </label>
  )

  const select = (key: keyof AddForm, label: string, options: readonly (readonly [string, string])[], disabled = false) => {
    const failed = failure?.field === key || (failure?.field === 'category' && key === categoryKey)
    return (
      <label className="block min-w-0">
        <span id={`add-${key}-label`} className="label mb-1 block text-[10px] opacity-60">{label}</span>
        <select
          className={inputClass}
          value={form[key]}
          onChange={set(key)}
          disabled={disabled}
          required={key === 'currency' || (expense && key === categoryKey)}
          aria-labelledby={`add-${key}-label`}
          aria-invalid={failed || undefined}
          aria-describedby={failed ? `add-${key}-error` : undefined}
        >
          {options.map(([value, name]) => <option key={value} value={value}>{name}</option>)}
        </select>
        {failed && <span id={`add-${key}-error`} role="alert" className="mt-1 block text-xs text-error">{failure?.message}</span>}
      </label>
    )
  }

  return (
    <form
      className="mb-6 rounded-lg bg-surface-low p-4"
      noValidate
      onSubmit={(e) => {
        e.preventDefault()
        void submit(false)
      }}
    >
      <div className="mb-4 flex gap-2" role="radiogroup" aria-label="Вид операции">
        {(['expense', 'income'] as const).map((k) => (
          <button
            key={k}
            type="button"
            role="radio"
            aria-checked={form.kind === k}
            onClick={() => changeKind(k)}
            className={`label rounded-full px-3 py-1 text-xs ${
              form.kind === k ? 'bg-secondary text-white' : 'bg-surface-high text-on-surface-variant'
            }`}
          >
            {k === 'expense' ? 'Расход' : 'Доход'}
          </button>
        ))}
      </div>
      <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-4">
        {field('amount', 'Сумма')}
        {field('date', 'Дата', undefined, 'date')}
        {select('currency', 'Валюта', currencies)}
        {expense && field('account', 'Счет', accounts.map((a) => a.bank))}
        {select(categoryKey, 'Категория', [['', 'Выберите категорию'], ...Array.from(categories.keys(), (category) => [category, category] as const)])}
        {select(subcategoryKey, 'Подкатегория', [['', 'Без подкатегории'], ...Array.from(categories.get(form[categoryKey]) ?? [], (subcategory) => [subcategory, subcategory] as const)], !form[categoryKey])}
        {expense && field('place', 'Место', hints.places)}
        {field('description', 'Описание')}
      </div>
      <div className="mt-4 flex flex-wrap items-center gap-3">
        <button type="submit" disabled={busy} className="label bg-primary px-4 py-2 text-xs text-on-primary disabled:opacity-50">
          {busy ? 'Записываю…' : 'Записать'}
        </button>
        {failure?.kind === 'repeat' && (
          <button
            type="button"
            disabled={busy}
            onClick={() => void submit(true)}
            className="label bg-surface-high px-4 py-2 text-xs disabled:opacity-50"
          >
            Все равно записать
          </button>
        )}
        {failure && !failure.field && (
          <p role="alert" className="label text-xs whitespace-pre-line text-error">
            {failure.message}
          </p>
        )}
        {done && !failure && (
          <p role="status" className="label text-xs text-on-surface-variant">
            Записано: {done.date} · <span className="privacy-mask">{done.amount}</span>
            {done.corrections?.map((c) => (
              <span key={c.field}>
                {' '}· {FIELD_NAME[c.field] ?? c.field}: «{c.typed}» → «{c.used}»
              </span>
            ))}
            {done.warnings?.map((w) => (
              <span key={w} className="block">
                {w}
              </span>
            ))}
          </p>
        )}
      </div>
    </form>
  )
}
