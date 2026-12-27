/// <reference types="vite/client" />

interface ImportMetaEnv {
  readonly VITE_HUB_CONTROL_URL?: string;
  readonly VITE_HUB_CONTROL_MODE?: string;
}

interface ImportMeta {
  readonly env: ImportMetaEnv;
}
