import type { CredentialKind } from './types'

export const CREDENTIAL_KINDS: CredentialKind[] = ['generic', 'git', 'slack', 'webhook', 'mlflow']

/** The kinds an alert rule can notify through. */
export const NOTIFICATION_CREDENTIAL_KINDS: CredentialKind[] = ['slack', 'webhook']

export const KIND_LABELS: Record<CredentialKind, string> = {
  generic: 'Generic',
  git: 'Git',
  slack: 'Slack',
  webhook: 'Webhook',
  mlflow: 'MLflow',
}
