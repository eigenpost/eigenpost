/** The names setup takes: a mail domain and an address at one. */
const DOMAIN = /^(?=.{1,253}$)([a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z][a-z0-9-]*[a-z0-9]$/

export function isHostName(value: string): boolean {
  return DOMAIN.test(value)
}

export function isAddress(value: string): boolean {
  const at = value.lastIndexOf('@')
  return /^[^\s@]+$/.test(value.slice(0, at)) && DOMAIN.test(value.slice(at + 1))
}
