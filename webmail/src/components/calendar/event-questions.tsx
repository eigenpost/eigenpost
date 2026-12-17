/**
 * What is asked before an event changes, wherever it is changed from (the editor, a drag, a
 * right-click): which occurrences of a repeating event a change or delete covers, and whether to
 * delete a single one.
 */
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@eigenpost/ui/components/alert-dialog'
import { useT } from '@/i18n'

export function ScopeQuestion({
  asking,
  onAnswer,
  onCancel,
}: {
  asking: 'save' | 'delete' | null
  onAnswer: (scope: 'this' | 'all') => void
  onCancel: () => void
}) {
  const t = useT()
  return (
    <AlertDialog open={asking !== null} onOpenChange={(open) => !open && onCancel()}>
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>{asking === 'delete' ? t('calendar.scope.deleteTitle') : t('calendar.scope.saveTitle')}</AlertDialogTitle>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel>{t('common.cancel')}</AlertDialogCancel>
          <AlertDialogAction variant={asking === 'delete' ? 'destructive' : 'outline'} onClick={() => onAnswer('this')}>
            {t('calendar.scope.thisEvent')}
          </AlertDialogAction>
          <AlertDialogAction variant={asking === 'delete' ? 'destructive' : 'default'} onClick={() => onAnswer('all')}>
            {t('calendar.scope.allEvents')}
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )
}

export function DeleteQuestion({ open, onConfirm, onCancel }: { open: boolean; onConfirm: () => void; onCancel: () => void }) {
  const t = useT()
  return (
    <AlertDialog open={open} onOpenChange={(next) => !next && onCancel()}>
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>{t('calendar.editor.deleteTitle')}</AlertDialogTitle>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel>{t('common.cancel')}</AlertDialogCancel>
          <AlertDialogAction variant="destructive" onClick={onConfirm}>
            {t('common.delete')}
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )
}
