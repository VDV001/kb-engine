import { readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'

const code = readFileSync('../desktop/frontend/marketdraft.js', 'utf8')

function sources() {
  return new Function(code + '\nreturn { draftReadSources, draftEditSources, draftUpsertAnalog, draftFormatSources }')()
}

describe('Источники черновика Ozon', () => {
  it('переносит старые источники, сохраняет ручной текст и заменяет аналог по SKU', () => {
    const { draftReadSources, draftUpsertAnalog, draftFormatSources } = sources()
    const legacy = 'Аналог MPStats — Старая карточка · SKU: 42 · https://www.ozon.ru/product/42/'
    const manual = 'Проверенный источник https://example.com/item'
    const original = draftReadSources({ references: `${manual}\n\n${legacy}\nЗаметка владельца` })
    expect(draftFormatSources(original)).toBe(`${manual}\n\n${legacy}\nЗаметка владельца`)
    const item = { sku: '0042', title: 'Новая карточка', seller: 'Магазин', price: 500, photos: 4 }
    const updated = draftUpsertAnalog(draftUpsertAnalog(original, item, 'Одежда'), item, 'Одежда')
    expect(updated.filter(entry => entry.analog)).toHaveLength(1)
    expect(draftFormatSources(updated)).toContain('Цена: 500 ₽')
    expect(draftFormatSources(updated)).toContain('Фото: 4')
    expect(draftFormatSources(updated)).toContain(`${manual}\n\n`)
    expect(draftFormatSources(updated)).toContain('Заметка владельца')
    expect(draftFormatSources(draftReadSources({ sources: JSON.parse(JSON.stringify(updated)) }))).toBe(draftFormatSources(updated))
  })

  it('сохраняет ручные изменения и удаление автоматически добавленного источника', () => {
    const { draftEditSources, draftUpsertAnalog, draftFormatSources } = sources()
    let entries = draftUpsertAnalog([{ text: 'Ручная заметка' }], { sku: '42', title: 'Аналог', price: 500 }, '')
    entries = draftEditSources(draftFormatSources(entries).replace('Ручная заметка', 'Уточнённая заметка'), entries)
    expect(entries[1].analog.price).toBe(500)
    expect(draftEditSources('Уточнённая заметка', entries)).toEqual([{ text: 'Уточнённая заметка' }])
  })
})
