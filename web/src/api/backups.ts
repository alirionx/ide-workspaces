// Backups of home volumes to the user's S3 bucket (FP-14, ADR-0022). The API never returns the
// keys; the generated encryption password comes once, with the response that creates the target.
import { getJSON, request } from './client';

export interface BackupTarget {
  endpoint: string;
  region?: string;
  bucket: string;
  prefix: string;
  // CA certificates (PEM) of an endpoint with a private CA.
  caCertificate?: string;
  updatedAt: string;
  phase: 'Checking' | 'Ready' | 'Failed';
  message?: string;
  checkedAt?: string;
}

export interface BackupTargetState {
  // False while the installation has no backup credential namespace.
  enabled: boolean;
  target: BackupTarget | null;
  // The generated encryption password, only when the target was just created (FP14-F-02).
  password?: string;
}

export interface PutBackupTargetRequest {
  endpoint: string;
  region: string;
  bucket: string;
  prefix: string;
  // Empty keys keep the stored ones of an existing target.
  accessKey: string;
  secretKey: string;
  // Connects an existing repository (FP14-F-04); empty generates one for a new target.
  password: string;
  // Empty removes the stored one.
  caCertificate: string;
}

export interface Backup {
  name: string;
  workspace: string;
  workspaceExists: boolean;
  trigger: 'manual' | 'scheduled';
  phase: 'Pending' | 'Running' | 'Completed' | 'Failed';
  snapshotId?: string;
  // Bytes in the home volume, without what the backup leaves out.
  size: number;
  createdAt: string;
  startedAt?: string;
  endedAt?: string;
  message?: string;
  deleting: boolean;
}

export interface Backups extends BackupTargetState {
  backups: Backup[];
}

const targetPath = '/api/me/backup-target';

export const backupsApi = {
  target: () => getJSON<BackupTargetState>(targetPath),
  putTarget: (req: PutBackupTargetRequest) => request<BackupTargetState>('PUT', targetPath, req),
  removeTarget: () => request<void>('DELETE', targetPath),
  list: () => getJSON<Backups>('/api/backups'),
  create: (workspace: string) => request<Backup>('POST', '/api/backups', { workspace }),
  remove: (name: string) => request<void>('DELETE', `/api/backups/${encodeURIComponent(name)}`),
  // Admins see the backups of a user read-only (FP14-F-12).
  listOf: (username: string) =>
    getJSON<Backups>(`/api/admin/users/${encodeURIComponent(username)}/backups`),
};
