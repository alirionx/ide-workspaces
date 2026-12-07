import vue from '@vitejs/plugin-vue';
import { defineConfig } from 'vite';
import vuetify from 'vite-plugin-vuetify';

// In development the Go web UI runs on :8080 (make run-webui); Vite serves the SPA with hot reload
// and proxies the API and the sign-in redirects (/auth) to it. The web UI needs
// --extra-origins=http://localhost:5173 to accept writes from the dev server.
const backendUrl = process.env.BACKEND_URL ?? 'http://localhost:8080';

export default defineConfig({
  plugins: [vue(), vuetify({ autoImport: true })],
  server: {
    port: 5173,
    proxy: {
      '/api': { target: backendUrl, changeOrigin: false },
      '/auth': { target: backendUrl, changeOrigin: false },
    },
  },
  // web/dist is embedded into the Go binary (web/embed.go). public/.gitkeep is copied into it, so
  // the placeholder survives emptyOutDir and the embed pattern stays valid.
  // Monaco (YAML view and diffs, about 2.8 MB) is its own chunk, loaded only when a preview or the
  // YAML view opens; the warning limit is raised so that it does not hide new large chunks.
  build: { outDir: 'dist', emptyOutDir: true, chunkSizeWarningLimit: 3000 },
});
