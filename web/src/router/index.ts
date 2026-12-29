import { createRouter, createWebHistory, type Router } from 'vue-router';
import { useAuthStore } from '../stores/auth';
import WorkspacesView from '../views/WorkspacesView.vue';
import { guard, safeNext, serverRoute } from './guard';

declare module 'vue-router' {
  interface RouteMeta {
    // Reachable without a session.
    public?: boolean;
    // Only for admins.
    admin?: boolean;
    // Only for admins and image maintainers.
    images?: boolean;
  }
}

export const router = createRouter({
  history: createWebHistory(),
  routes: [
    { path: '/', name: 'home', component: WorkspacesView },
    {
      path: '/login',
      name: 'login',
      component: () => import('../views/LoginView.vue'),
      meta: { public: true },
    },
    {
      path: '/onboarding',
      name: 'onboarding',
      component: () => import('../views/OnboardingView.vue'),
      meta: { public: true },
    },
    {
      path: '/backups',
      name: 'backups',
      component: () => import('../views/BackupsView.vue'),
    },
    {
      path: '/account',
      name: 'account',
      component: () => import('../views/AccountView.vue'),
    },
    {
      path: '/account/password',
      name: 'change-password',
      component: () => import('../views/ChangePasswordView.vue'),
    },
    {
      path: '/start/:owner/:name',
      name: 'start',
      component: () => import('../views/StartView.vue'),
      props: true,
    },
    {
      path: '/admin/workspaces',
      name: 'all-workspaces',
      component: () => import('../views/AdminWorkspacesView.vue'),
      meta: { admin: true },
    },
    {
      path: '/admin/templates',
      name: 'templates',
      component: () => import('../views/TemplatesView.vue'),
      meta: { admin: true },
    },
    {
      path: '/images',
      name: 'image-repos',
      component: () => import('../views/ImageReposView.vue'),
      meta: { images: true },
    },
    {
      path: '/images/:repo',
      name: 'image-repo',
      component: () => import('../views/ImageRepoView.vue'),
      meta: { images: true },
      props: true,
    },
    {
      path: '/admin/users',
      name: 'users',
      component: () => import('../views/UsersView.vue'),
      meta: { admin: true },
    },
    {
      path: '/admin/settings',
      name: 'settings',
      component: () => import('../views/SettingsView.vue'),
      meta: { admin: true },
    },
    {
      path: '/:pathMatch(.*)*',
      name: 'not-found',
      component: () => import('../views/NotFoundView.vue'),
    },
  ],
});

router.beforeEach(async (to) => {
  const auth = useAuthStore();
  return guard(to, await auth.load());
});

// goNext continues to the target of a sign-in: SPA routes through the router, server routes such
// as /auth/workspace as a full page load.
export async function goNext(r: Router, next: unknown): Promise<void> {
  const target = safeNext(next);
  if (serverRoute(target)) {
    globalThis.location.assign(target);
    return;
  }
  await r.replace(target);
}
