/**
 * The command menu, on Ctrl+K (⌘K on a Mac) or the search button at the top of the sidebar: go to any page, any
 * domain or one of its pages, any brand or one of its pages, any mailbox by its address, or anyone who has signed
 * in. Mailboxes (one request per domain), brands and people are fetched when the menu first opens, and kept until
 * the page reloads.
 */
import { useEffect, useMemo, useState } from 'react'
import { useNavigate } from 'react-router'
import { GlobeIcon, InboxIcon, PaletteIcon, SearchIcon, UserIcon } from 'lucide-react'
import { listBrands, listMailboxes, listUsers } from '@eigenpost/api'
import { Button } from '@eigenpost/ui/components/button'
import {
  Command,
  CommandCollection,
  CommandDialog,
  CommandEmpty,
  CommandGroup,
  CommandGroupLabel,
  CommandInput,
  CommandItem,
  CommandList,
  CommandShortcut,
} from '@eigenpost/ui/components/command'
import type { LucideIcon } from 'lucide-react'
import { BRAND_MENU, DOMAIN_PAGES, SECTIONS } from '@/section-list'
import { domainPath, mailboxPath, useDomains } from '@/domains-state'
import { brandPath } from '@/brand-pages'
import { useAdminLoad } from '@/use-admin'
import { useT } from '@/i18n'
import { useBundled } from '@/app-info-state'

interface Entry {
  id: string
  label: string
  to: string
  icon: LucideIcon
  /** Why it can't be opened here. */
  unavailable?: string
}

interface Group {
  value: string
  label: string
  items: Entry[]
}

const IS_MAC = typeof navigator !== 'undefined' && /mac|iphone|ipad/i.test(navigator.platform || navigator.userAgent)

/** Every mailbox address of every domain, once the menu has been opened. */
function useAllMailboxes(wanted: boolean, domains: string[]): Entry[] {
  const [entries, setEntries] = useState<Entry[]>([])
  const key = domains.join(',')
  useEffect(() => {
    if (!wanted || key === '') return
    let current = true
    const list = key.split(',')
    Promise.allSettled(list.map((domain) => listMailboxes(domain).then((found) => ({ domain, found })))).then((results) => {
      if (!current) return
      const next: Entry[] = []
      for (const result of results) {
        if (result.status === 'rejected') {
          console.warn('Loading mailboxes for the command menu failed', result.reason)
          continue
        }
        for (const mailbox of result.value.found) {
          next.push({
            id: `mailbox:${mailbox.address}`,
            label: mailbox.address,
            to: mailboxPath(mailbox.address),
            icon: InboxIcon,
          })
        }
      }
      setEntries(next)
    })
    return () => {
      current = false
    }
  }, [wanted, key])
  return entries
}

/** The search button, at the top of the sidebar: full width, or an icon when the sidebar shows icons only. */
export function CommandMenu({ iconOnly = false }: { iconOnly?: boolean }) {
  const t = useT()
  const navigate = useNavigate()
  const [open, setOpen] = useState(false)
  const [opened, setOpened] = useState(false)
  const { data } = useDomains()
  const bundled = useBundled()
  const domains = useMemo(() => (data ?? []).map((item) => item.domain), [data])
  // Without a mail server of its own there are no mailboxes to go to.
  const mailboxes = useAllMailboxes(opened, bundled === false ? [] : domains)
  const brands = useAdminLoad(opened ? listBrands : null)
  const people = useAdminLoad(opened ? listUsers : null)

  useEffect(() => {
    function onKeyDown(event: KeyboardEvent) {
      if (event.key.toLowerCase() === 'k' && (event.metaKey || event.ctrlKey) && !event.altKey && !event.shiftKey) {
        event.preventDefault()
        setOpened(true)
        setOpen((value) => !value)
      }
    }
    window.addEventListener('keydown', onKeyDown)
    return () => window.removeEventListener('keydown', onKeyDown)
  }, [])

  const groups: Group[] = [
    {
      value: 'pages',
      label: t('admin.command.pages'),
      items: SECTIONS.map((section) => ({
        id: `page:${section.path}`,
        label: t(section.label),
        to: `/${section.path}`,
        icon: section.icon,
        unavailable: section.bundledOnly && bundled === false ? t('admin.bundledOnly') : undefined,
      })),
    },
    {
      value: 'domains',
      label: t('admin.section.domains'),
      items: domains.flatMap((domain) => [
        { id: `domain:${domain}`, label: domain, to: domainPath(domain), icon: GlobeIcon },
        ...DOMAIN_PAGES.filter((page) => page.path !== '').map((page) => ({
          id: `domain:${domain}:${page.path}`,
          label: t('admin.command.domainPage', { domain, page: t(page.label) }),
          to: domainPath(domain, page.path),
          icon: page.icon,
          unavailable: page.bundledOnly && bundled === false ? t('admin.bundledOnly') : undefined,
        })),
      ]),
    },
    {
      value: 'brands',
      label: t('admin.section.brands'),
      items: (brands.data ?? []).flatMap((brand) => [
        { id: `brand:${brand.id}`, label: brand.name, to: brandPath(brand.id), icon: PaletteIcon },
        ...BRAND_MENU.filter((page) => page.path !== '').map((page) => ({
          id: `brand:${brand.id}:${page.path}`,
          label: t('admin.command.brandPage', { brand: brand.name, page: t(page.label) }),
          to: brandPath(brand.id, page.path),
          icon: page.icon,
        })),
      ]),
    },
    { value: 'mailboxes', label: t('admin.section.mailboxes'), items: mailboxes },
    {
      value: 'people',
      label: t('admin.page.people'),
      items: (people.data ?? []).map((user) => ({ id: `person:${user.id}`, label: user.address, to: `/people?q=${encodeURIComponent(user.address)}`, icon: UserIcon })),
    },
  ].filter((group) => group.items.length > 0)

  function go(entry: Entry) {
    setOpen(false)
    void navigate(entry.to)
  }

  return (
    <>
      <Button
        type="button"
        variant="outline"
        size="sm"
        aria-label={t('admin.command.open')}
        aria-keyshortcuts={IS_MAC ? 'Meta+K' : 'Control+K'}
        className={iconOnly ? 'size-8 justify-center p-0 text-muted-foreground' : 'w-full justify-start gap-2 text-muted-foreground pointer-coarse:h-11'}
        onClick={() => {
          setOpened(true)
          setOpen(true)
        }}
      >
        <SearchIcon data-icon="inline-start" />
        {!iconOnly && <span>{t('admin.command.search')}</span>}
        {!iconOnly && <CommandShortcut className="ms-auto">{IS_MAC ? '⌘K' : 'Ctrl K'}</CommandShortcut>}
      </Button>
      <CommandDialog open={open} onOpenChange={setOpen} label={t('admin.command.label')}>
        <Command open inline autoHighlight="always" keepHighlight items={groups} itemToStringValue={(item: Entry) => item.label}>
          <CommandInput aria-label={t('admin.command.search')} placeholder={t('admin.command.search')} />
          <CommandEmpty>{t('admin.command.noMatch')}</CommandEmpty>
          <CommandList>
            {(group: Group) => (
              <CommandGroup key={group.value} items={group.items}>
                <CommandGroupLabel>{group.label}</CommandGroupLabel>
                <CommandCollection>
                  {(entry: Entry) => (
                    <CommandItem key={entry.id} value={entry} disabled={entry.unavailable !== undefined} onClick={() => go(entry)}>
                      <entry.icon aria-hidden="true" />
                      <span className="min-w-0 truncate">{entry.label}</span>
                      {entry.unavailable !== undefined && (
                        <span className="ms-auto shrink-0 text-xs text-muted-foreground">{entry.unavailable}</span>
                      )}
                    </CommandItem>
                  )}
                </CommandCollection>
              </CommandGroup>
            )}
          </CommandList>
        </Command>
      </CommandDialog>
    </>
  )
}
