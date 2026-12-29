// Template administration for admins (FP8-F-07 to FP8-F-09).
import { getJSON, request } from './client';
import type { DockerResources, IdleTimeout, Resources, Template } from './workspaces';

export interface EnvVar {
  name: string;
  value: string;
}

export interface AdminTemplate extends Template {
  env: EnvVar[];
  // A template of the chart's values: read-only here (FP8-F-08).
  managedByHelm: boolean;
  // The number of workspaces that use the template.
  workspaces: number;
  createdAt: string;
  // The image repository whose pull credentials the image needs (FP11-F-06).
  imageRepository?: string;
}

// On update, fields left out stay unchanged; create needs all but description, env and deprecated.
export interface TemplateRequest {
  name?: string;
  displayName?: string;
  description?: string;
  image?: string;
  defaults?: Resources;
  limits?: Resources;
  env?: EnvVar[];
  deprecated?: boolean;
  // "" removes the link to an image repository.
  imageRepository?: string;
  // Enables Docker with the sidecar's resources; null removes it (FP12-F-01).
  docker?: DockerResources | null;
  // Stops unused workspaces; null removes it (FP7-F-01).
  idleTimeout?: IdleTimeout | null;
}

const path = (name: string) => `/api/admin/templates/${encodeURIComponent(name)}`;

export const templatesApi = {
  list: () => getJSON<AdminTemplate[]>('/api/admin/templates'),
  create: (req: TemplateRequest) => request<AdminTemplate>('POST', '/api/admin/templates', req),
  update: (name: string, req: TemplateRequest) => request<AdminTemplate>('PATCH', path(name), req),
  remove: (name: string) => request<void>('DELETE', path(name)),
};
