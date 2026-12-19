// storage feature types

// The Member's storage: block without its secrets: url is redacted and the
// bearer token is reported only as set or not.
export interface StorageConfigView {
  url: string
  token_set: boolean
  credentialRef: string
}

export interface StorageSettingsView {
  config: StorageConfigView
  // The store the Member is running with; url is redacted, and is
  // file://<server.data_dir>/store for the built-in store.
  effective: {
    backend: 'file' | 's3' | 'http' | 'https'
    url: string
  }
}

// An upload is a named, write-once folder of files in a project. A
// ModelService names it with model.from_upload.
export interface Upload {
  project_id: string
  id: string
  name: string
  file_count: number
  size_bytes: number
  created_by: string
  created_at: string
}

export interface UploadFile {
  // The file's path inside the upload folder.
  path: string
  size: number
}

export interface UploadDetail extends Upload {
  files: UploadFile[]
}

// One file picked for a new upload: path is its path inside the upload
// (webkitRelativePath for a folder pick, the file name otherwise).
export interface UploadFileInput {
  file: File
  path: string
}
