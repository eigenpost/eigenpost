/** Choosing a DNS provider, and one of its plain fields. */
import type { ReactNode } from 'react'
import { useT } from '@eigenpost/i18n'
import { Input } from '@eigenpost/ui/components/input'
import { Label } from '@eigenpost/ui/components/label'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@eigenpost/ui/components/select'
import { PROVIDERS, PROVIDER_ORDER, isProvider, type Provider, type ProviderField } from './dns-provider'

const KEY_ALGORITHMS = ['hmac-sha256', 'hmac-sha512', 'hmac-sha384', 'hmac-sha224', 'hmac-sha1'].map((value) => ({ value, label: value }))

export function DnsProviderSelect({ id, value, disabled, onChange }: { id: string; value: Provider; disabled?: boolean; onChange: (value: Provider) => void }) {
  const t = useT()
  const items = PROVIDER_ORDER.map((provider) => ({ value: provider, label: PROVIDERS[provider].brand ?? t('shell.dns.other') }))
  return (
    <div className="flex min-w-0 flex-col gap-1.5">
      <Label htmlFor={id}>{t('shell.dns.provider')}</Label>
      <Select
        value={value}
        items={items}
        disabled={disabled}
        onValueChange={(next) => {
          if (isProvider(next) && next !== value) onChange(next)
        }}
      >
        <SelectTrigger id={id} className="w-full">
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          {items.map((choice) => (
            <SelectItem key={choice.value} value={choice.value}>
              {choice.label}
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
    </div>
  )
}

export function DnsFieldInput({
  id,
  spec,
  value,
  disabled,
  invalid,
  describedBy,
  onChange,
  children,
}: {
  id: string
  spec: ProviderField
  value: string
  disabled?: boolean
  invalid: boolean
  describedBy?: string
  onChange: (value: string) => void
  /** Why it is refused, under it. */
  children?: ReactNode
}) {
  const t = useT()
  return (
    <div className="flex min-w-0 flex-col gap-1.5">
      <Label htmlFor={id}>{t(spec.label)}</Label>
      {spec.name === 'keyAlgorithm' ? (
        <Select
          value={value}
          items={KEY_ALGORITHMS}
          disabled={disabled}
          onValueChange={(next) => {
            if (typeof next === 'string') onChange(next)
          }}
        >
          <SelectTrigger id={id} className="w-full" aria-invalid={invalid} aria-describedby={describedBy}>
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            {KEY_ALGORITHMS.map((choice) => (
              <SelectItem key={choice.value} value={choice.value}>
                {choice.label}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      ) : (
        <Input
          id={id}
          dir="ltr"
          autoComplete="off"
          spellCheck={false}
          value={value}
          disabled={disabled}
          aria-invalid={invalid}
          aria-describedby={describedBy}
          onChange={(event) => onChange(event.target.value)}
        />
      )}
      {children}
    </div>
  )
}
