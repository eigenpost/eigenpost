import { describe, expect, it } from 'vitest'
import { isTrusted, type TrustedSendersState } from '@/context/trusted-senders-context'

const list = (...addresses: string[]): TrustedSendersState => ({ status: 'ready', senders: addresses.map((address) => ({ address })) })

describe('isTrusted', () => {
  it.each([
    ['@example.test', 'jobalerts-noreply@example.test', true, true],
    ['@example.test', 'news@email.example.test', true, true],
    ['@example.test', 'a@example.test', false, false],
    ['@example.test', 'a@notexample.test', true, false],
    ['bob@example.com', 'bob@example.com', false, true],
    ['bob@example.com', 'eve@example.com', true, false],
  ])('%s, sender %s, verified %s: %s', (entry, sender, verified, want) => {
    expect(isTrusted(list(entry), sender, verified)).toBe(want)
  })

  it('trusts nobody while the list loads', () => {
    expect(isTrusted({ status: 'loading' }, 'bob@example.com', true)).toBe(false)
  })
})
