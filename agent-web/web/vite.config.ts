import { defineConfig, loadEnv } from 'vite';
import react from '@vitejs/plugin-react';

const fromHere = (rel: string) =>
  decodeURIComponent(new URL(rel, import.meta.url).pathname).replace(/^\/([A-Za-z]:\/)/, '$1');

export default defineConfig(({ mode }) => {
  const env = loadEnv(mode, '.', '');
  return {
    base: env.VITE_BASE_PATH || '/agent/',
    plugins: [react()],
    resolve: {
      alias: {
        '@fde/a2ui-kit/styles.css': fromHere('../../packages/a2ui-kit/src/styles/a2ui.css'),
        '@fde/a2ui-kit': fromHere('../../packages/a2ui-kit/src/index.ts'),
        'react/jsx-runtime': fromHere('./node_modules/react/jsx-runtime.js'),
        'react/jsx-dev-runtime': fromHere('./node_modules/react/jsx-dev-runtime.js'),
        'react-dom': fromHere('./node_modules/react-dom'),
        react: fromHere('./node_modules/react'),
      },
      dedupe: ['react', 'react-dom'],
    },
    server: {
      port: 5177,
      fs: {
        allow: [fromHere('../..')],
      },
      proxy: {
        '/agent/api': {
          target: 'http://127.0.0.1:8092',
          changeOrigin: true,
        },
        '/api/v1': {
          target: 'http://127.0.0.1:8092',
          changeOrigin: true,
        },
        '/api/v2/agent': {
          target: 'http://127.0.0.1:8092',
          changeOrigin: true,
        },
      },
    },
    build: {
      outDir: 'dist',
      sourcemap: true,
    },
  };
});
