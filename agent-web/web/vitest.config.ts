import { defineConfig } from 'vitest/config';
import react from '@vitejs/plugin-react';

const fromHere = (rel: string) => new URL(rel, import.meta.url).pathname;

export default defineConfig({
  plugins: [react()],
  resolve: {
    alias: {
      '@fde/a2ui-kit/styles.css': fromHere('../../packages/a2ui-kit/src/styles/a2ui.css'),
      '@fde/a2ui-kit': fromHere('../../packages/a2ui-kit/src/index.ts'),
      'react/jsx-runtime': fromHere('./node_modules/react/jsx-runtime.js'),
      'react/jsx-dev-runtime': fromHere('./node_modules/react/jsx-dev-runtime.js'),
      'react-dom': fromHere('./node_modules/react-dom'),
      react: fromHere('./node_modules/react'),
      '@testing-library/react': fromHere('./node_modules/@testing-library/react'),
    },
    dedupe: ['react', 'react-dom'],
  },
  server: {
    fs: {
      allow: [fromHere('../..')],
    },
  },
  test: {
    environment: 'jsdom',
    globals: true,
    setupFiles: ['./src/test/setup.ts'],
    css: false,
    include: ['src/**/*.test.{ts,tsx}', '../../packages/a2ui-kit/src/**/*.test.{ts,tsx}'],
  },
});
