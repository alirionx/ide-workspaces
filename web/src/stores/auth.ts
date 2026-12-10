import { defineStore } from 'pinia';
import { computed, ref } from 'vue';
import { authApi, type AuthConfig, type Me, type UpdateMeRequest } from '../api/auth';
import { ApiError, setCsrfToken } from '../api/client';

// The signed-in user (FP4-F-13). The session itself is an HttpOnly cookie; the app only knows
// who is signed in and the CSRF token for writes.
export const useAuthStore = defineStore('auth', () => {
  const me = ref<Me | null>(null);
  const config = ref<AuthConfig>({ oidc: false });
  const loaded = ref(false);

  const isAdmin = computed(() => me.value?.role === 'admin');
  // Admins and image maintainers manage images (FP11-F-01).
  const canManageImages = computed(() => isAdmin.value || me.value?.role === 'image-maintainer');

  function setMe(value: Me | null): void {
    me.value = value;
    setCsrfToken(value?.csrfToken ?? '');
  }

  // load asks the server who is signed in; once per page load unless forced.
  async function load(force = false): Promise<Me | null> {
    if (loaded.value && !force) return me.value;
    try {
      setMe(await authApi.me());
    } catch (e) {
      if (!(e instanceof ApiError && e.status === 401)) throw e;
      setMe(null);
    }
    loaded.value = true;
    return me.value;
  }

  async function loadConfig(): Promise<void> {
    config.value = await authApi.config();
  }

  async function login(username: string, password: string): Promise<Me> {
    const result = await authApi.login(username, password);
    setMe(result);
    loaded.value = true;
    return result;
  }

  async function changePassword(currentPassword: string, newPassword: string): Promise<Me> {
    const result = await authApi.changePassword(currentPassword, newPassword);
    setMe(result);
    return result;
  }

  // updateSettings changes the own settings (FP12-F-08).
  async function updateSettings(req: UpdateMeRequest): Promise<Me> {
    const result = await authApi.updateMe(req);
    setMe(result);
    return result;
  }

  async function logout(): Promise<void> {
    try {
      await authApi.logout();
    } finally {
      setMe(null);
    }
  }

  async function logoutEverywhere(): Promise<void> {
    await authApi.logoutEverywhere();
    setMe(null);
  }

  // forget drops the local state after the server refused the session.
  function forget(): void {
    setMe(null);
    loaded.value = true;
  }

  return {
    me,
    config,
    loaded,
    isAdmin,
    canManageImages,
    setMe,
    load,
    loadConfig,
    login,
    changePassword,
    updateSettings,
    logout,
    logoutEverywhere,
    forget,
  };
});
