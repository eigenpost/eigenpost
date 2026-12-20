/** A folder's own icon, and the dialog that picks it. */
import { useId } from 'react'
import { FolderIcon } from 'lucide-react'
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@eigenpost/ui/components/dialog'
import { useT } from '@/i18n'
import { FOLDER_ICON_NAMES, FOLDER_ICONS, isFolderIcon } from '@/lib/folder-icons'

/** A name this build doesn't have, from a newer one, shows as the plain folder. */
export function OwnFolderIcon({ icon }: { icon: string | undefined }) {
  const Icon = isFolderIcon(icon) ? FOLDER_ICONS[icon].Icon : FolderIcon
  return <Icon />
}

/** A pick applies at once, so there is nothing to save. */
export function FolderIconDialog({
  folder,
  icon,
  onChange,
  onClose,
}: {
  /** The folder's shown name; `null` is closed. */
  folder: string | null
  icon: string | undefined
  /** `null` is the plain folder. */
  onChange: (icon: string | null) => void
  onClose: () => void
}) {
  const t = useT()
  const group = useId()
  const current = isFolderIcon(icon) ? icon : 'folder'
  const title = t('shell.folderIcon.title', { folder: folder ?? '' })
  return (
    <Dialog open={folder !== null} onOpenChange={(open) => !open && onClose()}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle className="truncate pe-8 leading-normal">{title}</DialogTitle>
        </DialogHeader>
        <div role="radiogroup" aria-label={title} className="grid grid-cols-[repeat(auto-fill,minmax(2.25rem,1fr))] justify-items-center gap-1 pointer-coarse:grid-cols-[repeat(auto-fill,minmax(2.75rem,1fr))]">
          {FOLDER_ICON_NAMES.map((name) => {
            const label = t(FOLDER_ICONS[name].label)
            return (
              <label
                key={name}
                title={label}
                className="flex size-9 cursor-pointer items-center justify-center rounded-md text-muted-foreground hover:bg-muted hover:text-foreground has-checked:bg-primary has-checked:text-primary-foreground has-focus-visible:outline-2 has-focus-visible:outline-offset-2 has-focus-visible:outline-ring pointer-coarse:size-11 [&_svg]:size-4"
              >
                <input
                  type="radio"
                  name={group}
                  aria-label={label}
                  checked={name === current}
                  onChange={() => onChange(name === 'folder' ? null : name)}
                  className="sr-only"
                />
                <OwnFolderIcon icon={name} />
              </label>
            )
          })}
        </div>
      </DialogContent>
    </Dialog>
  )
}
