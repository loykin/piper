// uploads feature types

// An upload is the folder uploads/<name>/ of the project's store. A
// ModelService names it with model.from_upload.
export interface Upload {
  project_id: string
  name: string
  file_count: number
  size_bytes: number
  modified_at: string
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
