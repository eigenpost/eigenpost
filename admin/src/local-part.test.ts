import { describe, expect, it } from 'vitest'
import { validLocalPart } from './local-part'

describe('validLocalPart', () => {
  it.each(['al.ice', "o'brien+tag", 'a'.repeat(64)])('takes %s', (name) => {
    expect(validLocalPart(name)).toBe(true)
  })

  it.each([
    ['a space', 'al ice'],
    ['an @', 'alice@example.org'],
    ['a leading dot', '.alice'],
    ['a double dot', 'al..ice'],
    ['65 characters', 'a'.repeat(65)],
  ])('refuses a name with %s', (_, name) => {
    expect(validLocalPart(name)).toBe(false)
  })
})
