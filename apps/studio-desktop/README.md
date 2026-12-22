# FDE Studio Desktop (`@fde/studio-desktop`)

FDE Studio Desktop is a React + Vite frontend packaged with **Tauri v2** for macOS, Windows, and Linux. It runs seamlessly in both browser preview mode (Vite) and native desktop mode (Tauri v2).

## Prerequisites

### All Platforms
- **Node.js** 20+ and **pnpm** 9+
- **Rust** toolchain (`rustup`, `cargo`, `rustc` 1.77+) — required only for `tauri dev` / `tauri build`

### Platform-Specific System Dependencies (for Tauri Desktop Builds)
- **macOS**: Xcode Command Line Tools (`xcode-select --install`)
- **Windows**: Microsoft C++ Build Tools (Desktop development with C++) and Microsoft Edge WebView2
- **Linux (Debian / Ubuntu)**:
  ```bash
  sudo apt-get update
  sudo apt-get install -y \
    libwebkit2gtk-4.1-dev \
    build-essential \
    curl \
    wget \
    file \
    libxdo-dev \
    libssl-dev \
    libayatana-appindicator3-dev \
    librsvg2-dev
  ```

## Running the App

### 1. Browser Preview (Vite)
Runs the Studio UI directly in a browser without requiring Rust or WebKitGTK. Service URLs automatically fall back to local defaults (`http://localhost:4001`, `http://localhost:4003`, `http://localhost:4004`).

```bash
pnpm --filter @fde/studio-desktop dev
```

Open `http://localhost:5173`.

### 2. Native Desktop Development (Tauri v2)
Launches the Vite dev server and opens the native Tauri desktop window:

```bash
pnpm --filter @fde/studio-desktop tauri dev
```

### 3. Production Desktop Installer Build (macOS / Windows / Linux)
Builds the frontend bundle and compiles native platform installers (`.dmg`/`.app`, `.msi`/`.exe`, `.deb`/`.AppImage`):

```bash
pnpm --filter @fde/studio-desktop tauri build
```

## Runtime Configuration (Environment Variables)

When launched through the Tauri desktop shell, the Rust backend exposes a `get_runtime_config` IPC command that reads optional environment variables and passes them to the frontend on startup:

| Variable | Default | Description |
| --- | --- | --- |
| `AUTH_CENTER_URL` | `http://localhost:4001` | Auth & Kill-Switch service base URL |
| `APPROVAL_CENTER_URL` | `http://localhost:4003` | Approval Center service base URL |
| `STUDIO_API_URL` | `http://localhost:4004` | Studio API service base URL |

In browser preview mode, `src/tauri-bridge.ts` detects that `__TAURI_INTERNALS__` is absent and falls back to the same default URLs with `platform: "web"`.

## Verification Commands

```bash
pnpm --filter @fde/studio-desktop test
pnpm --filter @fde/studio-desktop typecheck
pnpm --filter @fde/studio-desktop build
```

For Rust unit tests (requires platform WebView/GTK libraries):

```bash
cargo test --manifest-path apps/studio-desktop/src-tauri/Cargo.toml
```
