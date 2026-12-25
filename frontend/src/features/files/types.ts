/** One row of a project folder; `path` is relative to the project and a folder's ends in "/". */
export interface FileEntry {
  path: string
  is_dir: boolean
  /** A folder's size and time are the total and the newest of what is in it. */
  size: number
  modified_at: string
  /** The pipeline, upload or template version an id folder belongs to. */
  label: string
  /** The id folder belongs to nothing any more. */
  unused: boolean
}
