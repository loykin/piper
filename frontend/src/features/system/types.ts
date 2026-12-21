export interface SystemSettings {
  runtime: {
    type: 'baremetal' | 'docker' | 'k8s'
    /** k8s only: runtime.namespaces, the namespaces workloads may use. */
    namespaces?: string[]
  }
  /** The Member's integrations.* config switches, under the same names. */
  integrations: {
    mlflow: {
      /** integrations.mlflow.enabled: off, integrations are saved but nothing is exported. */
      enabled: boolean
    }
  }
}
