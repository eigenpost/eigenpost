/** A folder's icon, and the dialog that picks it. */
import { useContext, useId, useState, type FormEvent, type ReactNode } from 'react'
import {
  ArchiveIcon,
  CalendarClockIcon,
  FileTextIcon,
  FolderIcon as PlainFolderIcon,
  InboxIcon,
  SearchIcon,
  SendIcon,
  ShieldAlertIcon,
  Trash2Icon,
  type LucideIcon,
} from 'lucide-react'
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@eigenpost/ui/components/dialog'
import { InputGroup, InputGroupAddon, InputGroupInput } from '@eigenpost/ui/components/input-group'
import type { Folder } from '@eigenpost/api/types'
import { PreferencesContext } from '@/context/preferences-context'
import { useT } from '@/i18n'
import { FOLDER_ICONS, findFolderIcons, folderIconLabel, isFolderIcon, suggestFolderIcons } from '@/lib/folder-icons'
import { folderDisplayName, folderRole, type FolderRole } from '@/lib/folder-role'
import { folderIconsOf } from '@/lib/preferences'

const ROLE_ICONS: Partial<Record<FolderRole, LucideIcon>> = {
  inbox: InboxIcon,
  sent: SendIcon,
  drafts: FileTextIcon,
  scheduled: CalendarClockIcon,
  trash: Trash2Icon,
  junk: ShieldAlertIcon,
  archive: ArchiveIcon,
}

type NamedFolder = Pick<Folder, 'name' | 'attributes'>

function defaultIcon(folder: NamedFolder): LucideIcon {
  const role = folderRole(folder.name, folder.attributes)
  return (role && ROLE_ICONS[role]) ?? PlainFolderIcon
}

/** The icon the person chose, else the folder's own. */
export function FolderIcon({ accountId, folder }: { accountId: string; folder: NamedFolder }) {
  const preferences = useContext(PreferencesContext)
  const chosen = preferences ? new Map(Object.entries(folderIconsOf(preferences.preferences, accountId))).get(folder.name) : undefined
  // A name this build doesn't have, from a newer one, shows as the default.
  const Icon = isFolderIcon(chosen) ? FOLDER_ICONS[chosen].Icon : defaultIcon(folder)
  return <Icon aria-hidden="true" />
}

/** A pick applies at once, so there is nothing to save. */
export function FolderIconDialog({
  open,
  onOpenChange,
  accountId,
  folder,
  icon,
  onChange,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  accountId: string
  folder: Folder | null
  icon: string | undefined
  /** `null` is the folder's own. */
  onChange: (icon: string | null) => void
}) {
  return (
    <Dialog open={open && folder !== null} onOpenChange={onOpenChange}>
      <DialogContent>{folder && <Picker accountId={accountId} folder={folder} icon={icon} onChange={onChange} />}</DialogContent>
    </Dialog>
  )
}

function Picker({
  accountId,
  folder,
  icon,
  onChange,
}: {
  accountId: string
  folder: Folder
  icon: string | undefined
  onChange: (icon: string | null) => void
}) {
  const t = useT()
  const [query, setQuery] = useState('')
  const Default = defaultIcon(folder)
  const label = folderDisplayName(folder.name, folderRole(folder.name, folder.attributes))
  const choice = (name: ReturnType<typeof findFolderIcons>[number]) => {
    const { Icon } = FOLDER_ICONS[name]
    return { value: name as string | null, label: folderIconLabel(name), icon: <Icon /> }
  }
  // The folder's own icon is the first choice, not one of the others too.
  const others = (names: ReturnType<typeof findFolderIcons>) => names.filter((name) => FOLDER_ICONS[name].Icon !== Default).map(choice)
  const searching = query.trim() !== ''
  const found = others(findFolderIcons(query))
  const suggested = searching ? [] : others(suggestFolderIcons(label))
  const all = searching ? found : [{ value: null, label: t('shell.folderIcon.default'), icon: <Default /> }, ...found]
  const picks = { value: isFolderIcon(icon) ? icon : null, onChange }

  function pickFirst(event: FormEvent) {
    event.preventDefault()
    if (searching && found.length > 0) onChange(found[0].value)
  }

  return (
    <>
      <DialogHeader>
        <DialogTitle className="flex items-center gap-2 pe-8 leading-normal [&_svg]:size-4 [&_svg]:shrink-0">
          <FolderIcon accountId={accountId} folder={folder} />
          <span className="truncate">{t('shell.folderIcon.title', { folder: label })}</span>
        </DialogTitle>
      </DialogHeader>
      <form role="search" onSubmit={pickFirst}>
        <InputGroup className="pointer-coarse:h-11">
          <InputGroupAddon>
            <SearchIcon />
          </InputGroupAddon>
          <InputGroupInput
            type="search"
            autoComplete="off"
            aria-label={t('shell.folderIcon.search')}
            placeholder={t('shell.folderIcon.search')}
            value={query}
            onChange={(event) => setQuery(event.target.value)}
          />
        </InputGroup>
      </form>
      {/* One height, so the dialog holds still while the search narrows. */}
      <div className="-mx-4 flex h-72 flex-col gap-4 overflow-y-auto overscroll-contain px-4 py-1">
        <p role="status" className={found.length > 0 ? 'sr-only' : 'text-sm text-muted-foreground'}>
          {searching && found.length === 0 ? t('shell.folderIcon.none') : ''}
        </p>
        {suggested.length > 0 && <Choices title={t('shell.folderIcon.suggested')} choices={suggested} {...picks} />}
        {all.length > 0 && <Choices title={searching ? t('shell.folderIcon.results') : t('shell.folderIcon.all')} choices={all} {...picks} />}
      </div>
    </>
  )
}

function Choices({
  title,
  choices,
  value,
  onChange,
}: {
  title: string
  choices: { value: string | null; label: string; icon: ReactNode }[]
  value: string | null
  onChange: (value: string | null) => void
}) {
  const id = useId()
  return (
    <div role="radiogroup" aria-labelledby={id} className="flex flex-col gap-1.5">
      <span id={id} className="text-xs font-medium text-muted-foreground">
        {title}
      </span>
      <div className="grid grid-cols-[repeat(auto-fill,minmax(2.25rem,1fr))] justify-items-center gap-1 pointer-coarse:grid-cols-[repeat(auto-fill,minmax(2.75rem,1fr))]">
        {choices.map((choice) => (
          <label
            key={choice.value ?? ''}
            title={choice.label}
            className="relative flex size-9 cursor-pointer items-center justify-center rounded-md text-muted-foreground hover:bg-muted hover:text-foreground has-checked:bg-primary has-checked:text-primary-foreground has-focus-visible:outline-2 has-focus-visible:outline-offset-1 has-focus-visible:outline-ring pointer-coarse:size-11 [&_svg]:size-4"
          >
            <input
              type="radio"
              name={id}
              aria-label={choice.label}
              checked={choice.value === value}
              onChange={() => onChange(choice.value)}
              className="sr-only"
            />
            {choice.icon}
          </label>
        ))}
      </div>
    </div>
  )
}
