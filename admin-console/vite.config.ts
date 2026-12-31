import { defineConfig } from 'vitest/config';
import react from '@vitejs/plugin-react';

export default defineConfig({
  base: process.env.VITE_BASE_PATH || '/hub/',
  plugins: [react()],
  server: {
    host: true,
    port: 5175,
    proxy: {
      '/hub/api': {
        target: 'http://127.0.0.1:8090',
        changeOrigin: true,
      },
      '/control/v1': {
        target: 'http://127.0.0.1:8090',
        changeOrigin: true,
      },
      '/api/v1/auth': {
        target: 'http://127.0.0.1:8090',
        changeOrigin: true,
      },
      '/ops/api': {
        target: 'http://127.0.0.1:8091',
        changeOrigin: true,
        rewrite: (path) => path.replace(/^\/ops\/api/, ''),
      },
    },
  },
  test: {
    environment: 'jsdom',
    globals: true,
    setupFiles: ['./src/test/setup.ts'],
    css: false,
    testTimeout: 20000,
  },
});
