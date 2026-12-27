import { defineConfig } from 'vitest/config';
import react from '@vitejs/plugin-react';

export default defineConfig({
  plugins: [react()],
  server: {
    port: 5176,
    proxy: {
      '/platform/v1': {
        target: 'http://localhost:8090',
        changeOrigin: true,
      },
      '/catalog/v1': {
        target: 'http://localhost:8090',
        changeOrigin: true,
      },
      '/healthz': {
        target: 'http://localhost:8090',
        changeOrigin: true,
      },
    },
  },
  test: {
    environment: 'jsdom',
    globals: true,
    setupFiles: ['./src/test/setup.ts'],
    css: true,
  },
});
