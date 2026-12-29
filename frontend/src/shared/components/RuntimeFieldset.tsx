import type { ReactNode } from 'react'
import { FormField, Select, SelectTrigger, SelectContent, SelectItem, SelectValue } from '@loykin/designkit'
import { Input } from '@/components/ui/input'
import type { RuntimeFields } from '@/shared/workloadForm'

const RESOURCES = [
  { field: 'k8sCPU', id: 'cpu', label: 'CPU', noun: 'CPU', example: '2' },
  { field: 'k8sMemory', id: 'memory', label: 'Memory', noun: 'memory', example: '4Gi' },
  { field: 'k8sGPU', id: 'gpu', label: 'GPU', noun: 'GPU', example: '1' },
] as const

/**
 * The image and Kubernetes fields the owned `runtime` has: none on baremetal,
 * the image on docker. `children` are Kubernetes fields of one form alone,
 * placed after Namespace.
 */
export function RuntimeFieldset({ idPrefix, runtime, value, imageError, onChange, children }: {
  idPrefix: string
  runtime: string
  value: RuntimeFields
  imageError?: string
  onChange: (changes: Partial<RuntimeFields>) => void
  children?: ReactNode
}) {
  if (runtime === 'baremetal') return null
  return (
    <>
      <FormField label="Container Image" htmlFor={`${idPrefix}-image`} error={imageError}>
        <Input
          id={`${idPrefix}-image`}
          className="h-8 text-sm"
          value={value.image}
          onChange={e => onChange({ image: e.target.value })}
          placeholder="registry/image:tag"
          aria-invalid={!!imageError}
        />
      </FormField>
      {runtime === 'k8s' && (
        <>
          <div className="grid grid-cols-1 gap-3 md:grid-cols-3">
            <FormField label="Namespace" htmlFor={`${idPrefix}-k8s-namespace`}>
              <Input id={`${idPrefix}-k8s-namespace`} className="h-8 text-sm" value={value.k8sNamespace} onChange={e => onChange({ k8sNamespace: e.target.value })} placeholder="default" />
            </FormField>
            {children}
            <FormField label="Image Pull Policy" htmlFor={`${idPrefix}-k8s-pull-policy`}>
              <Select value={value.k8sImagePullPolicy} onValueChange={v => onChange({ k8sImagePullPolicy: v ?? '' })}>
                <SelectTrigger id={`${idPrefix}-k8s-pull-policy`} size="sm" className="h-8 text-sm"><SelectValue /></SelectTrigger>
                <SelectContent>
                  <SelectItem value="Always">Always</SelectItem>
                  <SelectItem value="IfNotPresent">IfNotPresent</SelectItem>
                  <SelectItem value="Never">Never</SelectItem>
                </SelectContent>
              </Select>
            </FormField>
          </div>
          <div className="grid grid-cols-1 gap-3 md:grid-cols-3">
            {RESOURCES.map(({ field, id, label, noun, example }) => (
              <FormField key={field} label={label} htmlFor={`${idPrefix}-k8s-${id}`} helperText={`Optional — example only, leave blank to omit a ${noun} request.`}>
                <Input id={`${idPrefix}-k8s-${id}`} className="h-8 text-sm placeholder:italic" value={value[field]} onChange={e => onChange({ [field]: e.target.value })} placeholder={example} />
              </FormField>
            ))}
          </div>
        </>
      )}
    </>
  )
}
