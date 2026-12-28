import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';

export default defineConfig({
  base: process.env.VITE_BASE_PATH || '/h5/',
  plugins: [react()],
  server: {
    port: 5178,
  },
  build: {
    outDir: 'dist',
    sourcemap: true,
    rollupOptions: {
      input: {
        main: decodeURIComponent(new URL('./index.html', import.meta.url).pathname),
        mcpApp: decodeURIComponent(new URL('./mcp-app.html', import.meta.url).pathname),
      },
    },
  },
});
