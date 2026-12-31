/**
 * Compile-time contract between the hand-written feature types and the
 * types generated from docs/reference/openapi.yaml (`pnpm gen:api`).
 *
 * The spec marks few fields required, so features keep their own stricter
 * types. Each type that mirrors a `components.schemas` entry must still
 * match it both ways, or `tsc` fails naming the fields:
 *   - undocumented: a local key the schema lacks;
 *   - missing: a schema property the local type lacks;
 *   - mismatched: a shared key whose types differ. Optionality and null are
 *     ignored (the local type may be stricter); enums, element types and
 *     nested objects are compared in full.
 *
 * Every request and response body is a components.schemas entry
 * (TestOpenAPIBodiesAreComponentSchemas on the server), so every feature type
 * that a feature api.ts sends or reads as a body is listed here. Types that
 * are not listed are UI-only (form drafts, filters, select items, merged
 * view models). The error body needs no row: lib/api.ts parses it as the
 * generated `Error` schema itself (`ErrorBody`).
 */
import type { components } from '@/lib/openapi.gen'
import type {
  AddProjectMemberRequest, CreateUserRequest, ResetPasswordRequest, UpdateUserRequest, MemberCandidate, ProjectMember, ProjectRole,
  UpdateProjectMemberRequest, User, UserMembership,
} from '@/features/access/types'
import type { AgentToken, AgentTokenCreated, CreateAgentTokenRequest } from '@/features/agent-tokens/types'
import type { AlertRule, CreateAlertRuleRequest, PatchAlertRuleRequest } from '@/features/alerting/types'
import type { ArtifactStoreStatus, BackendHealth, MemberBackends, StatsStatus } from '@/features/backends/types'
import type { AuthCapabilities, AuthUser, BootstrapStatus, ChangePasswordRequest, LoginRequest, SessionUser } from '@/features/auth/types'
import type {
  CreateCredentialRequest, Credential, PatchCredentialRequest, RotateCredentialRequest,
  TestCredentialRequest, TestCredentialResult,
} from '@/features/credentials/types'
import type { FederationMember, MemberConnection } from '@/features/federation/types'
import type { LogLine } from '@/features/log-viewer/types'
import type {
  MLflowIntegration, MLflowIntegrationDetail, MLflowIntegrationRequest, MLflowRunLink, MLflowTestResult,
} from '@/features/mlflow/types'
import type {
  ExecutionPolicyChange, ExecutionPolicySetting, NotebookExecution, NotebookExecutionCell, NotebookExecutionCells, NotebookOutput,
} from '@/features/notebook-executions/types'
import type { CreateNotebookRequest, NotebookHistory, NotebookServer, NotebookVolume } from '@/features/notebooks/types'
import type {
  CreatePipelineRequest, PipelineTemplate, TriggerRunRequest,
} from '@/features/pipelines/types'
import type { CreateProjectRequest, Project } from '@/features/projects/types'
import type { AgentRunRequest } from '@/features/run-requests/types'
import type {
  ExperimentChart, ExperimentChartLayout, ExperimentCharts, ExperimentSummary, PatchRunRequest, Run, RunCreated, RunDetail, RunRetention,
  RunMetric, RunStatus, SaveExperimentChartsRequest, Step, StepInput, StepArtifacts, SweepRequest, SweepResponse, SweepTrial,
} from '@/features/runs/types'
import type { PutRetentionRequest, Retention, RetentionPass, RetentionPreview } from '@/features/retention/types'
import type {
  BackfillRequest, BackfillResponse, CreateScheduleOptions, DeployTemplateRequest, NextRuns, PatchScheduleRequest,
  Schedule, ScheduleCreated,
} from '@/features/schedules/types'
import type { CreateServiceRequest, Service, ServiceHistory } from '@/features/serving/types'
import type { CreateTensorBoardRequest, TensorBoard } from '@/features/tensorboard/types'
import type { HistoryEntry } from '@/shared/history'
import type { FileEntry } from '@/features/files/types'
import type { Upload, UploadDetail, UploadFile } from '@/features/uploads/types'
import type { SystemSettings } from '@/features/system/types'

type Schemas = components['schemas']

/** Strips optionality and null at every depth, so only shapes compare. */
type Shape<T> = T extends readonly (infer E)[]
  ? Shape<NonNullable<E>>[]
  : T extends object
    ? { [K in keyof T]-?: Shape<NonNullable<T[K]>> }
    : T

type Same<A, B> = [A] extends [B] ? ([B] extends [A] ? true : false) : false

type Mismatched<L, S> = {
  [K in keyof L & keyof S]-?: Same<Shape<NonNullable<L[K]>>, Shape<NonNullable<S[K]>>> extends true ? never : K
}[keyof L & keyof S]

/** `true`, or an object naming the drift (a type error in Check). */
type Mirrors<Local, Name extends keyof Schemas> =
  [Exclude<keyof Local, keyof Schemas[Name]>] extends [never]
    ? [Exclude<keyof Schemas[Name], keyof Local>] extends [never]
      ? [Mismatched<Local, Schemas[Name]>] extends [never]
        ? true
        : { mismatched: Mismatched<Local, Schemas[Name]> }
      : { missing: Exclude<keyof Schemas[Name], keyof Local> }
    : { undocumented: Exclude<keyof Local, keyof Schemas[Name]> }

/** For a schema that is not an object (an enum). */
type MirrorsValue<Local, Name extends keyof Schemas> =
  Same<Local, Schemas[Name]> extends true ? true : { mismatched: [Local, Schemas[Name]] }

/** Fails to compile, naming the drift, unless `T` is `true`. */
type Check<T extends true> = T

export type OpenAPIContract = [
  // access, auth
  Check<Mirrors<AuthCapabilities, 'Capabilities'>>,
  Check<Mirrors<BootstrapStatus, 'BootstrapStatus'>>,
  Check<Mirrors<SessionUser, 'SessionUser'>>,
  Check<Mirrors<User, 'User'>>,
  Check<Mirrors<AuthUser, 'User'>>,
  Check<Mirrors<LoginRequest, 'Credentials'>>,
  Check<Mirrors<CreateUserRequest, 'CreateUserRequest'>>,
  Check<Mirrors<UpdateUserRequest, 'UpdateUserRequest'>>,
  Check<Mirrors<ResetPasswordRequest, 'ResetPasswordRequest'>>,
  Check<Mirrors<ChangePasswordRequest, 'ChangePasswordRequest'>>,
  Check<MirrorsValue<ProjectRole, 'ProjectRole'>>,
  Check<Mirrors<ProjectMember, 'ProjectMember'>>,
  Check<Mirrors<MemberCandidate, 'MemberCandidate'>>,
  Check<Mirrors<AddProjectMemberRequest, 'AddProjectMemberRequest'>>,
  Check<Mirrors<UpdateProjectMemberRequest, 'UpdateProjectMemberRequest'>>,
  Check<Mirrors<UserMembership, 'UserMembership'>>,
  // agent tokens
  Check<Mirrors<AgentToken, 'AgentToken'>>,
  Check<Mirrors<AgentTokenCreated, 'AgentTokenCreated'>>,
  Check<Mirrors<CreateAgentTokenRequest, 'CreateAgentTokenRequest'>>,
  // alerting
  Check<Mirrors<AlertRule, 'AlertRule'>>,
  Check<Mirrors<CreateAlertRuleRequest, 'CreateAlertRuleRequest'>>,
  Check<Mirrors<PatchAlertRuleRequest, 'PatchAlertRuleRequest'>>,
  // credentials
  Check<Mirrors<Credential, 'Credential'>>,
  Check<Mirrors<CreateCredentialRequest, 'CreateCredentialRequest'>>,
  Check<Mirrors<RotateCredentialRequest, 'RotateCredentialRequest'>>,
  Check<Mirrors<PatchCredentialRequest, 'PatchCredentialRequest'>>,
  Check<Mirrors<TestCredentialRequest, 'TestCredentialRequest'>>,
  Check<Mirrors<TestCredentialResult, 'TestCredentialResult'>>,
  // federation
  Check<Mirrors<FederationMember, 'FederationMember'>>,
  Check<MirrorsValue<MemberConnection, 'MemberConnection'>>,
  // mlflow
  Check<Mirrors<MLflowIntegration, 'MlflowIntegration'>>,
  Check<Mirrors<MLflowIntegrationDetail, 'MlflowIntegrationDetail'>>,
  Check<Mirrors<MLflowIntegrationRequest, 'CreateOrUpdateMlflowIntegrationRequest'>>,
  Check<Mirrors<MLflowTestResult, 'MlflowConnectionTestResult'>>,
  Check<Mirrors<MLflowRunLink, 'MlflowRunLink'>>,
  // notebooks, executions
  Check<Mirrors<NotebookServer, 'NotebookServer'>>,
  Check<Mirrors<CreateNotebookRequest, 'CreateNotebookRequest'>>,
  Check<Mirrors<HistoryEntry, 'HistoryEntry'>>,
  Check<Mirrors<NotebookHistory, 'NotebookHistory'>>,
  Check<Mirrors<NotebookVolume, 'NotebookVolume'>>,
  Check<Mirrors<AgentRunRequest, 'AgentRunRequest'>>,
  Check<Mirrors<NotebookExecution, 'NotebookExecution'>>,
  Check<Mirrors<NotebookExecutionCells, 'NotebookExecutionCells'>>,
  Check<Mirrors<NotebookExecutionCell, 'NotebookExecutionCell'>>,
  Check<Mirrors<NotebookOutput, 'NotebookOutput'>>,
  Check<Mirrors<ExecutionPolicySetting, 'NotebookExecutionPolicy'>>,
  Check<Mirrors<ExecutionPolicyChange, 'NotebookExecutionPolicyChange'>>,
  // pipelines, projects
  Check<Mirrors<PipelineTemplate, 'PipelineTemplate'>>,
  Check<Mirrors<CreatePipelineRequest, 'SubmitPipelineTemplateRequest'>>,
  Check<Mirrors<TriggerRunRequest, 'RunPipelineTemplateRequest'>>,
  Check<Mirrors<Project, 'Project'>>,
  Check<Mirrors<CreateProjectRequest, 'CreateProjectRequest'>>,
  // runs
  Check<Mirrors<StepInput, 'StepInput'>>,
  Check<Mirrors<Run, 'Run'>>,
  Check<Mirrors<RunDetail, 'RunDetail'>>,
  Check<Mirrors<RunRetention, 'RunRetention'>>,
  Check<Mirrors<Retention, 'Retention'>>,
  Check<Mirrors<RetentionPass, 'RetentionPass'>>,
  Check<Mirrors<RetentionPreview, 'RetentionPreview'>>,
  Check<Mirrors<PutRetentionRequest, 'PutRetentionRequest'>>,
  Check<Mirrors<PatchRunRequest, 'PatchRunRequest'>>,
  Check<Mirrors<RunCreated, 'RunCreated'>>,
  Check<Mirrors<RunStatus, 'RunStatus'>>,
  Check<Mirrors<Step, 'Step'>>,
  Check<Mirrors<LogLine, 'LogLine'>>,
  Check<Mirrors<RunMetric, 'RunMetric'>>,
  Check<Mirrors<ExperimentSummary, 'ExperimentSummary'>>,
  Check<Mirrors<ExperimentCharts, 'ExperimentCharts'>>,
  Check<Mirrors<ExperimentChart, 'ExperimentChart'>>,
  Check<Mirrors<ExperimentChartLayout, 'ExperimentChartLayout'>>,
  Check<Mirrors<SaveExperimentChartsRequest, 'SaveExperimentChartsRequest'>>,
  Check<Mirrors<SweepTrial, 'SweepTrial'>>,
  Check<Mirrors<SweepRequest, 'SweepRequest'>>,
  Check<Mirrors<SweepResponse, 'SweepResponse'>>,
  Check<Mirrors<StepArtifacts, 'StepArtifacts'>>,
  // schedules
  Check<Mirrors<Schedule, 'Schedule'>>,
  Check<Mirrors<CreateScheduleOptions, 'CreateScheduleRequest'>>,
  Check<Mirrors<ScheduleCreated, 'ScheduleCreated'>>,
  Check<Mirrors<NextRuns, 'NextRuns'>>,
  Check<Mirrors<PatchScheduleRequest, 'PatchScheduleRequest'>>,
  Check<Mirrors<BackfillRequest, 'BackfillRequest'>>,
  Check<Mirrors<BackfillResponse, 'BackfillResponse'>>,
  Check<Mirrors<DeployTemplateRequest, 'DeployPipelineTemplateRequest'>>,
  // serving
  Check<Mirrors<Service, 'Service'>>,
  Check<Mirrors<CreateServiceRequest, 'CreateServiceRequest'>>,
  Check<Mirrors<ServiceHistory, 'ServiceHistory'>>,
  Check<Mirrors<TensorBoard, 'TensorBoard'>>,
  Check<Mirrors<CreateTensorBoardRequest, 'CreateTensorBoardRequest'>>,
  // storage, system, backends
  Check<Mirrors<FileEntry, 'FileEntry'>>,
  Check<Mirrors<Upload, 'Upload'>>,
  Check<Mirrors<UploadDetail, 'UploadDetail'>>,
  Check<Mirrors<UploadFile, 'UploadFile'>>,
  Check<Mirrors<SystemSettings, 'SystemSettings'>>,
  Check<Mirrors<MemberBackends, 'MemberBackends'>>,
  Check<Mirrors<ArtifactStoreStatus, 'ArtifactStoreStatus'>>,
  Check<Mirrors<StatsStatus, 'StatsStatus'>>,
  Check<Mirrors<BackendHealth, 'BackendHealth'>>,
]
