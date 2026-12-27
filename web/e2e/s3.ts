import { kubectl } from './kube';

// The S3 server of the backup flow (FP14-F-14).
export interface S3Target {
  endpoint: string;
  region: string;
  bucket: string;
  accessKey: string;
  secretKey: string;
  // The server of `make s3-up`: at a private address that only backup Jobs may reach.
  local: boolean;
}

// s3Target reads the target from E2E_S3_ENDPOINT, _REGION, _BUCKET, _ACCESS_KEY and _SECRET_KEY, or
// from the Secret s3-test of `make s3-up`; undefined without either. In CI a missing server fails.
export function s3Target(): S3Target | undefined {
  const env = (key: string) => process.env[`E2E_S3_${key}`] ?? '';
  if (env('ENDPOINT')) {
    return {
      endpoint: env('ENDPOINT'),
      region: env('REGION'),
      bucket: env('BUCKET'),
      accessKey: env('ACCESS_KEY'),
      secretKey: env('SECRET_KEY'),
      local: false,
    };
  }
  const secret = kubectl(
    '-n',
    'ide-workspaces-system',
    'get',
    'secret',
    's3-test',
    '--ignore-not-found',
    '-o',
    'json',
  );
  if (!secret) {
    if (process.env.CI) throw new Error('the Secret s3-test is missing; run make s3-up first');
    return undefined;
  }
  const { data } = JSON.parse(secret) as { data: Record<string, string> };
  const value = (key: string) => Buffer.from(data[key] ?? '', 'base64').toString();
  return {
    endpoint: value('endpoint'),
    region: '',
    bucket: value('bucket'),
    accessKey: value('access-key'),
    secretKey: value('secret-key'),
    local: true,
  };
}
