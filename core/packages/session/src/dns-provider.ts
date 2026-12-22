/** The DNS providers whose records Eigenpost can set, as the admin app and setup ask for one. */
import type { DnsFields, DnsProvider } from '@eigenpost/api/types'
import type { TranslationKey } from '@eigenpost/i18n'

export type Provider = Exclude<DnsProvider, ''>

export interface ProviderField {
  name: string
  label: TranslationKey
  initial: string
  /** Its default suits nearly everyone. */
  more?: true
}

/** Each provider's brand, plain fields with their defaults, and what its one secret is called. The one
 * without a brand is any other provider that takes RFC 2136 updates. */
export const PROVIDERS: Record<Provider, { brand?: string; fields: ProviderField[]; secret: TranslationKey }> = {
  cloudflare: { brand: 'Cloudflare', fields: [], secret: 'shell.dns.token' },
  hetzner: { brand: 'Hetzner Cloud', fields: [], secret: 'shell.dns.token' },
  route53: {
    brand: 'Amazon Route 53',
    fields: [
      { name: 'accessKeyId', label: 'shell.dns.accessKeyId', initial: '' },
      { name: 'region', label: 'shell.dns.region', initial: 'us-east-1', more: true },
    ],
    secret: 'shell.dns.secretAccessKey',
  },
  digitalocean: { brand: 'DigitalOcean', fields: [], secret: 'shell.dns.token' },
  desec: { brand: 'deSEC', fields: [], secret: 'shell.dns.token' },
  rfc2136: {
    fields: [
      { name: 'server', label: 'shell.dns.server', initial: '' },
      { name: 'keyName', label: 'shell.dns.keyName', initial: '' },
      { name: 'keyAlgorithm', label: 'shell.dns.keyAlgorithm', initial: 'hmac-sha256', more: true },
    ],
    secret: 'shell.dns.tsigKey',
  },
}

/** Why a provider didn't take the secret, in the words both apps share. */
export const PROBLEM_TEXT = {
  token: 'shell.dns.tokenRefused',
  unreachable: 'shell.dns.unreachable',
} as const satisfies Record<string, TranslationKey>

export const PROVIDER_ORDER = Object.keys(PROVIDERS) as Provider[]

export function isProvider(value: unknown): value is Provider {
  return typeof value === 'string' && Object.hasOwn(PROVIDERS, value)
}

/** A provider's fields at their defaults. */
export function initialFields(provider: Provider): DnsFields {
  return Object.fromEntries(PROVIDERS[provider].fields.map((field) => [field.name, field.initial]))
}
