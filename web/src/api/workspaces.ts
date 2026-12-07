// Workspace API of the signed-in user (FP-5).
import { getJSON, request } from './client';

export interface Resources {
  cpu: string;
  memory: string;
  storage: string;
}

export interface Template {
  name: string;
  displayName: string;
  description?: string;
  image: string;
  defaults: Resources;
  limits: Resources;
}

export type Phase = 'Pending' | 'Starting' | 'Running' | 'Stopping' | 'Stopped' | 'Failed';

export interface Condition {
  type: string;
  status: 'True' | 'False' | 'Unknown';
  reason?: string;
  message?: string;
}

export interface Workspace {
  name: string;
  template: string;
  image: string;
  running: boolean;
  resources: Resources;
  gitRepo?: string;
  phase: Phase;
  host: string;
  url: string;
  updateAvailable: boolean;
  deleting: boolean;
  conditions: Condition[];
  createdAt: string;
  // Only in the details of one workspace: false when its home volume cannot grow.
  storageExpandable?: boolean;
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
  adoptVolume?: boolean;
}

export interface UpdateWorkspaceRequest {
  running?: boolean;
  cpu?: string;
  memory?: string;
  storage?: string;
  template?: string;
  image?: string;
  gitRepo?: string;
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

const path = (name: string) => `/api/workspaces/${encodeURIComponent(name)}`;
const dryRun = (preview: boolean) => (preview ? '?dryRun=true' : '');

export const workspacesApi = {
  templates: () => getJSON<Template[]>('/api/templates'),
  list: () => getJSON<Workspace[]>('/api/workspaces'),
  get: (name: string) => getJSON<Workspace>(path(name)),
  preview: (req: CreateWorkspaceRequest) =>
    request<Preview>('POST', `/api/workspaces${dryRun(true)}`, req),
  create: (req: CreateWorkspaceRequest) => request<Workspace>('POST', '/api/workspaces', req),
  previewUpdate: (name: string, req: UpdateWorkspaceRequest) =>
    request<Preview>('PATCH', `${path(name)}${dryRun(true)}`, req),
  update: (name: string, req: UpdateWorkspaceRequest) =>
    request<Workspace>('PATCH', path(name), req),
  restart: (name: string) => request<Workspace>('POST', `${path(name)}/restart`),
  remove: (name: string, deleteData: boolean) =>
    request<void>('DELETE', `${path(name)}${deleteData ? '?deleteData=true' : ''}`),
  diagnostics: (name: string) => getJSON<Diagnostics>(`${path(name)}/diagnostics`),
  yaml: (name: string) => getJSON<YamlDocument[]>(`${path(name)}/yaml`),
  volumes: () => getJSON<Volume[]>('/api/volumes'),
  removeVolume: (name: string) =>
    request<void>('DELETE', `/api/volumes/${encodeURIComponent(name)}`),
};

// The server-sent events of GET /api/events (FP5-F-10).
export const eventsPath = '/api/events';
