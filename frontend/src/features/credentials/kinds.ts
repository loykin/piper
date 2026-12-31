import type { CredentialKind } from './types'

/**
 * The kinds a project credential can be created as. s3 credentials are
 * system-scoped (managed on the Backends page), so no project form offers it.
 */
export type ProjectCredentialKind = Exclude<CredentialKind, 's3'>

export const PROJECT_CREDENTIAL_KINDS: ProjectCredentialKind[] = ['generic', 'git', 'slack', 'webhook', 'mlflow']

/** The kinds an alert rule can notify through. */
export const NOTIFICATION_CREDENTIAL_KINDS: ProjectCredentialKind[] = ['slack', 'webhook']

export const KIND_LABELS: Record<ProjectCredentialKind, string> = {
  generic: 'Generic',
  git: 'Git',
  slack: 'Slack',
  webhook: 'Webhook',
  mlflow: 'MLflow',
}
