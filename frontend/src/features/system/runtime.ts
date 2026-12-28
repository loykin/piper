const RUNTIME_LABELS: Record<string, string> = {
  baremetal: 'Bare metal',
  docker: 'Docker',
  k8s: 'Kubernetes',
}

/** Display name of a Member's runtime.type ('' while it is not known). */
export function runtimeLabel(runtime: string): string {
  return RUNTIME_LABELS[runtime] ?? runtime
}
