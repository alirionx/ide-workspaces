// Workspace API of the signed-in user (FP-5), and of any user for admins (FP-8).
import { getJSON, request } from './client';

export interface Resources {
  cpu: string;
  memory: string;
  storage: string;
}

// The fixed resources of the Docker sidecar (FP12-F-01).
export interface DockerResources {
  cpu: string;
  memory: string;
}

// When the workspaces of a template stop without use, in minutes (FP7-F-01).
export interface IdleTimeout {
  // Copied into new workspaces.
  defaultMinutes: number;
  // The longest time users may choose; with it they cannot switch it off.
  maxMinutes?: number;
}

export interface Template {
  name: string;
  displayName: string;
  description?: string;
  image: string;
  defaults: Resources;
  limits: Resources;
  // Set when the template's workspaces run Docker (FP12-F-01).
  docker?: DockerResources;
  // Set when the template stops unused workspaces (FP7-F-01).
  idleTimeout?: IdleTimeout;
  // Refused for new workspaces and template switches (FP8-F-09).
  deprecated: boolean;
}

export type Phase =
  'Pending' | 'Restoring' | 'Starting' | 'Running' | 'Stopping' | 'Stopped' | 'Failed';

// When a workspace is backed up, in UTC; off removes the schedule (FP14-F-07).
export interface BackupSchedule {
  frequency: 'off' | 'daily' | 'weekly';
  hour: number;
  // 0 (Sunday) to 6 (Saturday), for weekly backups.
  weekday: number;
}

export interface BackupSummary {
  // A backup waits or runs.
  active: boolean;
  nextAt?: string;
  lastSuccessAt?: string;
  // Unset after a later success.
  lastFailureAt?: string;
  lastFailureMessage?: string;
}

export interface Condition {
  type: string;
  status: 'True' | 'False' | 'Unknown';
  reason?: string;
  message?: string;
}

// The idle shutdown of a workspace (FP7-F-14).
export interface Idle {
  // The time that applies, at most the template's maximum; 0 for none.
  timeoutMinutes: number;
  // Set while the workspace is stopped because nobody used it.
  stoppedAt?: string;
  stoppedAfterMinutes?: number;
  // Why the last use is unknown; the workspace keeps running meanwhile.
  message?: string;
}

export interface Workspace {
  owner: string;
  name: string;
  template: string;
  image: string;
  running: boolean;
  resources: Resources;
  gitRepo?: string;
  // Applied once at the first start; read-only afterwards (FP12-F-07).
  dotfilesRepo?: string;
  // Set when the workspace runs Docker (FP12-F-02).
  docker?: DockerResources;
  phase: Phase;
  host: string;
  url: string;
  // The address of a port in the workspace, with "{port}" in place of the port (FP10-F-09).
  portUrlTemplate: string;
  updateAvailable: boolean;
  // The workspace's template is deprecated (FP8-F-09).
  templateDeprecated: boolean;
  deleting: boolean;
  conditions: Condition[];
  createdAt: string;
  // Only in the details of one workspace: false when its home volume cannot grow.
  storageExpandable?: boolean;
  backupSchedule?: BackupSchedule;
  backup?: BackupSummary;
  // The backup the workspace was created from, and the progress (FP14-F-10).
  restoreFrom?: string;
  restore?: { phase: 'Running' | 'Completed' | 'Failed'; message?: string };
  // The workspace's own time without use, 0 for never (FP7-F-02).
  idleTimeoutMinutes: number;
  idle?: Idle;
}

export interface Volume {
  name: string;
  size: string;
  storageClass?: string;
  retainedAt?: string;
}

export interface Preview {
  workspace: Workspace;
  before?: string;
  after: string;
  retainedVolume?: Volume;
}

export interface CreateWorkspaceRequest {
  name: string;
  template: string;
  cpu?: string;
  memory?: string;
  storage?: string;
  gitRepo?: string;
  // Prefilled with the owner's setting (FP12-F-08).
  dotfilesRepo?: string;
  adoptVolume?: boolean;
  // The name of a completed backup (FP14-F-10).
  restoreFrom?: string;
  // Left out: the template's default; 0: never (FP7-F-02).
  idleTimeoutMinutes?: number;
}

export interface UpdateWorkspaceRequest {
  running?: boolean;
  cpu?: string;
  memory?: string;
  storage?: string;
  template?: string;
  image?: string;
  gitRepo?: string;
  backupSchedule?: BackupSchedule;
  // 0: never (FP7-F-02).
  idleTimeoutMinutes?: number;
}

export interface WorkspaceEvent {
  type: string;
  reason: string;
  message: string;
  object: string;
  count: number;
  lastSeen: string;
}

export interface ContainerLog {
  pod: string;
  container: string;
  init: boolean;
  log: string;
  error?: string;
}

export interface Diagnostics {
  events: WorkspaceEvent[];
  logs: ContainerLog[];
}

export interface YamlDocument {
  kind: string;
  name: string;
  yaml: string;
}

const dryRun = (preview: boolean) => (preview ? '?dryRun=true' : '');

// workspacesApiFor returns the workspace API of the signed-in user, or with an owner that of the
// owner through the admin routes (FP8-F-01); the server checks the admin role.
export function workspacesApiFor(owner?: string) {
  const base = owner ? `/api/admin/users/${encodeURIComponent(owner)}` : '/api';
  const path = (name: string) => `${base}/workspaces/${encodeURIComponent(name)}`;
  return {
    list: () => getJSON<Workspace[]>(`${base}/workspaces`),
    get: (name: string) => getJSON<Workspace>(path(name)),
    preview: (req: CreateWorkspaceRequest) =>
      request<Preview>('POST', `${base}/workspaces${dryRun(true)}`, req),
    create: (req: CreateWorkspaceRequest) => request<Workspace>('POST', `${base}/workspaces`, req),
    previewUpdate: (name: string, req: UpdateWorkspaceRequest) =>
      request<Preview>('PATCH', `${path(name)}${dryRun(true)}`, req),
    update: (name: string, req: UpdateWorkspaceRequest) =>
      request<Workspace>('PATCH', path(name), req),
    restart: (name: string) => request<Workspace>('POST', `${path(name)}/restart`),
    remove: (name: string, deleteData: boolean) =>
      request<void>('DELETE', `${path(name)}${deleteData ? '?deleteData=true' : ''}`),
    diagnostics: (name: string) => getJSON<Diagnostics>(`${path(name)}/diagnostics`),
    yaml: (name: string) => getJSON<YamlDocument[]>(`${path(name)}/yaml`),
    volumes: () => getJSON<Volume[]>(`${base}/volumes`),
    removeVolume: (name: string) =>
      request<void>('DELETE', `${base}/volumes/${encodeURIComponent(name)}`),
  };
}

export const workspacesApi = {
  templates: () => getJSON<Template[]>('/api/templates'),
  ...workspacesApiFor(),
};

// The workspaces of all users, for admins (FP8-F-02).
export const adminWorkspacesApi = {
  list: () => getJSON<Workspace[]>('/api/admin/workspaces'),
};

// The server-sent events of GET /api/events (FP5-F-10) and GET /api/admin/events (FP8-F-02).
export const eventsPath = '/api/events';
export const adminEventsPath = '/api/admin/events';
