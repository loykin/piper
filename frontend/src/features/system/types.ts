export interface SystemSettings {
  artifact_store: {
    backend: 'file' | 's3' | 'http' | 'https'
  }
  runtime: {
    type: '' | 'baremetal' | 'docker' | 'k8s'
    /** k8s only: runtime.namespaces, the namespaces workloads may use. */
    namespaces?: string[]
  }
}
