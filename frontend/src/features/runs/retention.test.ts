import { expect, it } from 'vitest'
import { filesDeletedText, retentionText } from './retention'

const at = '2026-03-03T12:00:00Z'

it('tells what becomes of a run', () => {
  expect(retentionText({})).toBeUndefined()
  expect(retentionText({ files_at: at, run_at: at })).toMatch(/^Files are deleted on .*2026.*\. The run is deleted on .*2026.*\.$/)
  expect(retentionText({ held_by: 'newest', run_at: at })).toContain('newest success')
})

it('tells deleted files from none', () => {
  expect(filesDeletedText({})).toBeUndefined()
  expect(filesDeletedText({ deletion: 'files' })).toContain('being deleted')
  expect(filesDeletedText({ deletion: 'files_done', files_deleted_at: at })).toContain('were deleted on')
})
