import { useEffect } from 'react'
import {
  AlertDialog, AlertDialogAction, AlertDialogCancel, AlertDialogContent, AlertDialogDescription,
  AlertDialogFooter, AlertDialogHeader, AlertDialogTitle,
} from '@/components/ui/alert-dialog'
import { useLeaveBlocker } from '@/lib/router'

/**
 * Asks before another page replaces this one while `unsaved`; the browser asks
 * in its own words before the tab closes or reloads.
 */
export function LeaveDialog({ unsaved, what }: { unsaved: boolean; /** What is lost, e.g. "the changes to the charts". */ what: string }) {
  const blocker = useLeaveBlocker(unsaved)
  const { reset } = blocker
  // Saved while the question is open: there is nothing left to ask.
  useEffect(() => { if (!unsaved) reset?.() }, [unsaved, reset])
  return (
    <AlertDialog open={blocker.status === 'blocked'} onOpenChange={open => { if (!open) blocker.reset?.() }}>
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>Leave without saving?</AlertDialogTitle>
          <AlertDialogDescription>Leaving discards {what}.</AlertDialogDescription>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel>Keep Editing</AlertDialogCancel>
          <AlertDialogAction variant="destructive" onClick={() => blocker.proceed?.()}>Leave</AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )
}
