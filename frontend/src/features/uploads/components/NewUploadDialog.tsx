import { useRef, useState } from 'react'
import { FileUp, FolderOpen, Upload } from 'lucide-react'
import { FormField } from '@loykin/designkit'
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { useCreateUpload } from '@/features/uploads/hooks'
import type { UploadFileInput } from '@/features/uploads/types'
import { errorMessage, fmtBytes } from '@/lib/format'
import { DialogSubmitFooter } from '@/shared/components/DialogSubmitFooter'

// ── New Upload ──────────────────────────────────────────────────────────────
// An upload is a named, write-once folder (docs/design/project-isolation.md
// §2.1): one request creates it and nothing changes it afterwards. The
// dialog collects a name and either a folder (each file keeps its path
// inside the folder) or loose files. A taken name answers 409, whose message
// is shown as the upload error.

// Mirrors serve.go's maxBlobRequestBodyBytes — the request body cap. A
// client-side estimate only; the server response is the source of truth.
const MAX_UPLOAD_BYTES = 4 * 1024 * 1024 * 1024

// The server's upload name rule (internal/upload.ValidateName).
const NAME_RULE = /^[a-z0-9][a-z0-9._-]{0,127}$/

// A folder pick reports "<folder>/<path>" in webkitRelativePath; the upload
// is the folder itself, so the folder's own name is dropped.
function pickedFiles(list: FileList | null): UploadFileInput[] {
  return Array.from(list ?? []).map(file => {
    const rel = file.webkitRelativePath
    const path = rel ? rel.split('/').slice(1).join('/') : file.name
    return { file, path: path || file.name }
  })
}

// Inputs can't type the non-standard folder-pick attribute.
const folderPickProps = { webkitdirectory: '', directory: '' } as Record<string, string>

export function NewUploadDialog({ open, onOpenChange }: { open: boolean; onOpenChange: (open: boolean) => void }) {
  const createUpload = useCreateUpload()
  const [name, setName] = useState('')
  const [files, setFiles] = useState<UploadFileInput[]>([])
  const folderInputRef = useRef<HTMLInputElement>(null)
  const fileInputRef = useRef<HTMLInputElement>(null)
  const totalBytes = files.reduce((sum, f) => sum + f.file.size, 0)
  const tooLarge = totalBytes > MAX_UPLOAD_BYTES
  const nameInvalid = name !== '' && !NAME_RULE.test(name)

  function handleOpenChange(next: boolean) {
    if (!next) {
      setName('')
      setFiles([])
      createUpload.reset()
      if (folderInputRef.current) folderInputRef.current.value = ''
      if (fileInputRef.current) fileInputRef.current.value = ''
    }
    onOpenChange(next)
  }

  function handleSubmit() {
    // A failure (including the 409 for a taken name) is shown below via
    // createUpload.error.
    createUpload.mutate({ name, files }, { onSuccess: () => handleOpenChange(false) })
  }

  return (
    <Dialog open={open} onOpenChange={handleOpenChange}>
      <DialogContent className="max-w-md">
        <DialogHeader>
          <DialogTitle>Upload Model</DialogTitle>
        </DialogHeader>
        <div className="space-y-4">
          <FormField
            label="Name"
            htmlFor="upload-name"
            helperText="Lowercase letters, digits, '.', '_' and '-'. A service's YAML names it with from_upload. A model can't be changed after it is uploaded."
          >
            <Input
              id="upload-name"
              value={name}
              onChange={e => setName(e.target.value)}
              placeholder="resnet50-v1"
              aria-invalid={nameInvalid}
            />
          </FormField>

          <FormField label="Files" htmlFor="upload-folder">
            <Input
              ref={folderInputRef}
              id="upload-folder"
              type="file"
              multiple
              className="hidden"
              {...folderPickProps}
              onChange={e => setFiles(pickedFiles(e.target.files))}
            />
            <Input
              ref={fileInputRef}
              id="upload-files"
              type="file"
              multiple
              className="hidden"
              onChange={e => setFiles(pickedFiles(e.target.files))}
            />
            <div className="flex flex-wrap items-center gap-2">
              <Button type="button" variant="outline" size="sm" onClick={() => folderInputRef.current?.click()}>
                <FolderOpen className="mr-2 size-4" />
                Choose Folder
              </Button>
              <Button type="button" variant="outline" size="sm" onClick={() => fileInputRef.current?.click()}>
                <FileUp className="mr-2 size-4" />
                Choose Files
              </Button>
              <span className="text-sm text-muted-foreground">
                {files.length === 0
                  ? 'Nothing chosen'
                  : `${files.length} file${files.length === 1 ? '' : 's'}, ${fmtBytes(totalBytes)}`}
              </span>
            </div>
          </FormField>

          {nameInvalid && (
            <p className="text-sm text-destructive">
              Use 1–128 lowercase letters, digits, '.', '_' or '-', starting with a letter or digit.
            </p>
          )}
          {tooLarge && (
            <p className="text-sm text-destructive">
              {fmtBytes(totalBytes)} exceeds the {fmtBytes(MAX_UPLOAD_BYTES)} upload limit.
            </p>
          )}
          {createUpload.isError && (
            <p className="text-sm text-destructive">
              {errorMessage(createUpload.error, 'Upload failed.')}
            </p>
          )}
        </div>
        <DialogSubmitFooter
          verb="Upload"
          noun="Model"
          icon={<Upload />}
          pending={createUpload.isPending}
          disabled={!NAME_RULE.test(name) || files.length === 0 || tooLarge}
          onCancel={() => handleOpenChange(false)}
          onSubmit={handleSubmit}
        />
      </DialogContent>
    </Dialog>
  )
}
