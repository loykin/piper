/** One row of a project folder; `path` is relative to the project and a folder's ends in "/". */
export interface FileEntry {
  path: string
  is_dir: boolean
  /** Only a file has a size and a time. */
  size: number
  modified_at?: string
}
