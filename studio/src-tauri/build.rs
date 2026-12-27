use std::env;
use std::fs;
use std::path::PathBuf;
use std::process::Command;

fn ensure_sidecar_binary() {
    let target = env::var("TARGET").unwrap_or_else(|_| "x86_64-unknown-linux-gnu".to_string());
    let manifest_dir = PathBuf::from(env::var("CARGO_MANIFEST_DIR").unwrap_or_else(|_| ".".to_string()));
    let bin_dir = manifest_dir.join("binaries");
    let ext = if target.contains("windows") { ".exe" } else { "" };
    let sidecar_path = bin_dir.join(format!("fde-cli-{target}{ext}"));

    if sidecar_path.exists() {
        return;
    }

    let _ = fs::create_dir_all(&bin_dir);

    // Attempt to compile the real Go `fde-cli` sidecar from `../../hub/cmd/fde-cli` if available.
    let hub_dir = manifest_dir.join("..").join("..").join("hub");
    if hub_dir.join("go.mod").is_file() {
        if let Ok(status) = Command::new("go")
            .args(["build", "-o", &sidecar_path.to_string_lossy(), "./cmd/fde-cli"])
            .current_dir(&hub_dir)
            .status()
        {
            if status.success() && sidecar_path.exists() {
                return;
            }
        }
    }

    // Fallback stub so `cargo test` / `cargo check` still succeeds in environments without Go.
    let _ = fs::write(&sidecar_path, b"#!/bin/sh\necho 'fde-cli placeholder' >&2\nexit 1\n");
}

fn main() {
    ensure_sidecar_binary();
    tauri_build::build()
}
