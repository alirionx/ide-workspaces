// Sign-in, session and onboarding endpoints (FP4-F-13).
import { getJSON, request } from './client';

// image-maintainer manages image repositories and images (FP11-F-01).
export type Role = 'user' | 'admin' | 'image-maintainer';
export type AuthType = 'local' | 'oidc';

export interface Me {
  username: string;
  displayName?: string;
  email?: string;
  role: Role;
  authType: AuthType;
  mustChangePassword: boolean;
  // Applied once to each new workspace; prefilled in the create wizard (FP12-F-08).
  dotfilesRepo?: string;
  csrfToken: string;
}

// The own settings of PATCH /api/me; fields left out stay unchanged (FP12-F-08).
export interface UpdateMeRequest {
  // "" removes it.
  dotfilesRepo?: string;
}

export interface AuthConfig {
  oidc: boolean;
  oidcName?: string;
}

export interface OnboardingInfo {
  proposedUsername: string;
  email?: string;
  displayName?: string;
}

export interface OnboardingResult {
  me: Me;
  next: string;
}

const quiet = { allowUnauthorized: true };

export const authApi = {
  config: () => getJSON<AuthConfig>('/api/auth/config', quiet),
  me: () => getJSON<Me>('/api/me', quiet),
  login: (username: string, password: string) =>
    request<Me>('POST', '/api/auth/login', { username, password }, quiet),
  logout: () => request<void>('POST', '/api/auth/logout', undefined, quiet),
  logoutEverywhere: () => request<void>('POST', '/api/auth/logout-everywhere'),
  updateMe: (req: UpdateMeRequest) => request<Me>('PATCH', '/api/me', req),
  changePassword: (currentPassword: string, newPassword: string) =>
    request<Me>('POST', '/api/auth/password', { currentPassword, newPassword }),
  onboardingInfo: () => getJSON<OnboardingInfo>('/api/onboarding', quiet),
  onboard: (username: string) =>
    request<OnboardingResult>('POST', '/api/onboarding', { username }, quiet),
};

// oidcLoginURL starts the OIDC sign-in; the server sends the browser back to next.
export function oidcLoginURL(next: string): string {
  return '/auth/oidc/login?' + new URLSearchParams({ next }).toString();
}
