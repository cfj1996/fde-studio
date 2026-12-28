import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';

export default defineConfig({
  base: process.env.VITE_BASE_PATH || '/agent/',
  plugins: [react()],
  server: {
    port: 5177,
    proxy: {
      '/agent/api': {
        target: 'http://127.0.0.1:8092',
        changeOrigin: true,
      },
      '/api/v1': {
        target: 'http://127.0.0.1:8092',
        changeOrigin: true,
      },
    },
  },
  build: {
    outDir: 'dist',
    sourcemap: true,
  },
});
