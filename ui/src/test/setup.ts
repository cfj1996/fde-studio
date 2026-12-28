import '@testing-library/jest-dom/vitest';
import { cleanup } from '@testing-library/react';
import { afterEach, beforeEach } from 'vitest';

beforeEach(() => {
  // Existing unit tests assert against the original English copy.
  window.localStorage.setItem('fde.locale', 'en-US');
});

afterEach(() => {
  cleanup();
});
