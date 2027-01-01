import { defineConfig } from 'vitest/config';
import react from '@vitejs/plugin-react';

export default defineConfig({
  base: process.env.VITE_BASE_PATH || '/ops/',
  plugins: [react()],
  server: {
    host: true,
    port: 5176,
    proxy: {
      '/ops/api': {
        target: 'http://127.0.0.1:8091',
        changeOrigin: true,
      },
      '/platform/v1': {
        target: 'http://127.0.0.1:8091',
        changeOrigin: true,
      },
      '/catalog/v1': {
        target: 'http://127.0.0.1:8091',
        changeOrigin: true,
      },
      '/healthz': {
        target: 'http://127.0.0.1:8091',
        changeOrigin: true,
      },
    },
  },
  test: {
    environment: 'jsdom',
    globals: true,
    setupFiles: ['./src/test/setup.ts'],
    css: true,
    testTimeout: 20000,
  },
});
