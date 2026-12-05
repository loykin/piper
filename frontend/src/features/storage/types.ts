// storage feature types

export interface StorageConfig {
  url: string
  disabled: boolean
  token: string
  credentialRef?: string
}

export interface StorageSettingsView {
  config: StorageConfig
  effective: {
    status: 'enabled' | 'disabled' | 'unavailable'
    backend?: string
    reason?: string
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
