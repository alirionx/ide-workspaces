import '@fontsource-variable/inter';
import { createPinia } from 'pinia';
import { createApp } from 'vue';
import App from './App.vue';
import { setUnauthorizedHandler } from './api/client';
import { vuetify } from './plugins/vuetify';
import { router } from './router';
import { useAuthStore } from './stores/auth';
import './styles.css';

const pinia = createPinia();
createApp(App).use(pinia).use(router).use(vuetify).mount('#app');

// A session that ended elsewhere (sign out everywhere, disabled, expired) leads to the sign-in.
setUnauthorizedHandler(() => {
  useAuthStore(pinia).forget();
  const current = router.currentRoute.value;
  if (!current.meta.public) {
    void router.push({ name: 'login', query: { next: current.fullPath } });
  }
});
