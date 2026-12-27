use base64::{engine::general_purpose::STANDARD as BASE64_STANDARD, Engine as _};
use flate2::{write::GzEncoder, Compression};
use regex::Regex;
use serde::{Deserialize, Serialize};
use sha2::{Digest, Sha256};
use std::collections::HashSet;
use std::fs;
use std::io::Write;
use std::path::{Path, PathBuf};
use std::process::Command;
use std::sync::{Mutex, OnceLock};
use std::time::{Duration, UNIX_EPOCH};
use tauri::Emitter;

use crate::guard::resolve_safe_pack_file;

/// Hard gzip budget ceiling for CustomWidgetSlot bundles (300 KB, Spec §5.2 & Review Focus #5).
pub const MAX_WIDGET_GZIP_BYTES: usize = 300 * 1024;

/// Tauri event emitted when a watched widget directory changes on disk.
pub const WIDGET_CHANGED_EVENT: &str = "widget:changed";

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct WidgetSecurityScanResult {
    pub passed: bool,
    pub raw_bytes: usize,
    pub gzip_bytes: usize,
    pub max_gzip_bytes: usize,
    pub sri_hash: String,
    pub forbidden_apis: Vec<String>,
    pub errors: Vec<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct WidgetBuildResult {
    pub ok: bool,
    pub slot_id: String,
    pub bundle_path: String,
    pub logical_url: String,
    pub sri_hash: String,
    pub raw_bytes: usize,
    pub gzip_bytes: usize,
    pub max_gzip_bytes: usize,
    pub forbidden_apis: Vec<String>,
    pub build_stdout: String,
    pub build_stderr: String,
    pub errors: Vec<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct WidgetWatchStatus {
    pub watching: bool,
    pub widget_dir: String,
    pub slot_id: String,
    pub event_name: String,
    pub initial_fingerprint: String,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
struct WidgetChangedPayload {
    slot_id: String,
    widget_dir: String,
    fingerprint: String,
}

/// Computes W3C Subresource Integrity standard base64 SHA-256 digest (`sha256-<base64>`).
pub fn compute_sri_sha256(bytes: &[u8]) -> String {
    let digest = Sha256::digest(bytes);
    format!("sha256-{}", BASE64_STANDARD.encode(digest))
}

/// Compresses `bytes` with gzip and returns the compressed length in bytes.
pub fn compute_gzip_size(bytes: &[u8]) -> Result<usize, String> {
    let mut encoder = GzEncoder::new(Vec::new(), Compression::default());
    encoder
        .write_all(bytes)
        .map_err(|e| format!("gzip write failed: {e}"))?;
    let compressed = encoder
        .finish()
        .map_err(|e| format!("gzip finish failed: {e}"))?;
    Ok(compressed.len())
}

/// Strips JS line comments, block comments, and string/template literals so forbidden API scans
/// operate strictly on executable JS syntax tokens rather than comments or display strings.
pub fn strip_js_comments_and_strings(src: &str) -> String {
    let bytes = src.as_bytes();
    let n = bytes.len();
    let mut out = String::with_capacity(n);
    let mut i = 0;

    while i < n {
        let c = bytes[i];
        if c == b'/' && i + 1 < n && bytes[i + 1] == b'/' {
            while i < n && bytes[i] != b'\n' {
                i += 1;
            }
            out.push('\n');
            continue;
        }
        if c == b'/' && i + 1 < n && bytes[i + 1] == b'*' {
            i += 2;
            while i + 1 < n && !(bytes[i] == b'*' && bytes[i + 1] == b'/') {
                i += 1;
            }
            i = (i + 2).min(n);
            out.push(' ');
            continue;
        }
        if c == b'\'' || c == b'"' || c == b'`' {
            let quote = c;
            out.push(' ');
            i += 1;
            while i < n {
                if bytes[i] == b'\\' {
                    i = (i + 2).min(n);
                    continue;
                }
                if bytes[i] == quote {
                    i += 1;
                    break;
                }
                i += 1;
            }
            continue;
        }
        // Preserve valid UTF-8 characters safely
        if let Some(ch) = src[i..].chars().next() {
            out.push(ch);
            i += ch.len_utf8();
        } else {
            break;
        }
    }
    out
}

/// Scans a precompiled widget JS bundle for:
/// 1. Forbidden APIs (`fetch(`, `XMLHttpRequest`, `WebSocket`, `eval(`, `new Function`, `Function(`)
/// 2. Gzip size budget (`<= 300 KB` or tighter caller cap)
/// 3. Computes standard base64 `sha256-...` SRI digest
/// (Review Focus #5)
pub fn scan_widget_bundle_security(
    bundle_bytes: &[u8],
    max_gzip_bytes: Option<usize>,
) -> Result<WidgetSecurityScanResult, String> {
    let sri_hash = compute_sri_sha256(bundle_bytes);
    let gzip_bytes = compute_gzip_size(bundle_bytes)?;
    let limit = max_gzip_bytes
        .map(|m| m.min(MAX_WIDGET_GZIP_BYTES))
        .unwrap_or(MAX_WIDGET_GZIP_BYTES);

    let source = String::from_utf8_lossy(bundle_bytes);
    let cleaned = strip_js_comments_and_strings(&source);

    let patterns: [(&str, &str); 6] = [
        ("fetch(", r"\bfetch\s*\("),
        ("XMLHttpRequest", r"\bXMLHttpRequest\b"),
        ("WebSocket", r"\bWebSocket\b"),
        ("eval(", r"\beval\s*\("),
        ("new Function", r"\bnew\s+Function\s*\("),
        ("Function(", r"\bFunction\s*\("),
    ];

    let mut forbidden_apis = Vec::new();
    for (name, pat) in patterns {
        let re = Regex::new(pat).map_err(|e| format!("invalid regex '{pat}': {e}"))?;
        if re.is_match(&cleaned) && !forbidden_apis.iter().any(|x| x == name) {
            // Avoid duplicating `Function(` if `new Function` already matched on the same token
            if name == "Function(" && forbidden_apis.iter().any(|x| x == "new Function") {
                let without_new = cleaned.replace("new Function", "new _Checked_");
                if !re.is_match(&without_new) {
                    continue;
                }
            }
            forbidden_apis.push(name.to_string());
        }
    }

    let mut errors = Vec::new();
    if !forbidden_apis.is_empty() {
        errors.push(format!(
            "Widget bundle uses forbidden network/dynamic-eval APIs: {}",
            forbidden_apis.join(", ")
        ));
    }
    if gzip_bytes > limit {
        errors.push(format!(
            "Widget bundle gzip size ({gzip_bytes} bytes) exceeds maximum allowed budget ({limit} bytes)."
        ));
    }

    Ok(WidgetSecurityScanResult {
        passed: errors.is_empty(),
        raw_bytes: bundle_bytes.len(),
        gzip_bytes,
        max_gzip_bytes: limit,
        sri_hash,
        forbidden_apis,
        errors,
    })
}

fn validate_slot_id(slot_id: &str) -> Result<String, String> {
    let trimmed = slot_id.trim();
    if trimmed.is_empty()
        || trimmed.contains('/')
        || trimmed.contains('\\')
        || trimmed.contains("..")
    {
        return Err(format!("Invalid widget slot_id: '{slot_id}'"));
    }
    Ok(trimmed.to_string())
}

fn locate_built_bundle(widget_dir: &Path) -> Result<PathBuf, String> {
    let dist_dir = widget_dir.join("dist");
    let primary = dist_dir.join("bundle.js");
    if primary.is_file() {
        return Ok(primary);
    }
    if dist_dir.is_dir() {
        let mut js_candidates: Vec<PathBuf> = fs::read_dir(&dist_dir)
            .map_err(|e| format!("read dist dir '{}': {e}", dist_dir.display()))?
            .filter_map(|e| e.ok().map(|ent| ent.path()))
            .filter(|p| {
                p.is_file()
                    && p.extension()
                        .and_then(|ext| ext.to_str())
                        .map(|ext| ext.eq_ignore_ascii_case("js") || ext.eq_ignore_ascii_case("mjs"))
                        .unwrap_or(false)
            })
            .collect();
        js_candidates.sort();
        if let Some(first) = js_candidates.into_iter().next() {
            // Mirror to dist/bundle.js so `widget://<slot_id>/bundle.js` resolves deterministically
            if first != primary {
                let _ = fs::copy(&first, &primary);
            }
            return Ok(if primary.is_file() { primary } else { first });
        }
    }
    Err(format!(
        "No compiled JS bundle found under '{}'. Expected dist/bundle.js.",
        dist_dir.display()
    ))
}

/// Runs local Vite build for `widgets/<slot_id>` (when `package.json` is present), then enforces
/// real SHA-256 SRI calculation, gzip <= 300KB budget, and forbidden-API security scanning.
pub fn build_custom_widget_core(
    pack_dir: &Path,
    slot_id: &str,
    max_gzip_bytes: Option<usize>,
) -> Result<WidgetBuildResult, String> {
    let slot = validate_slot_id(slot_id)?;
    let widget_rel = format!("widgets/{slot}");
    let widget_dir = resolve_safe_pack_file(pack_dir, &widget_rel)?;
    if !widget_dir.is_dir() {
        return Err(format!(
            "Widget directory does not exist: '{}'",
            widget_dir.display()
        ));
    }

    let mut build_stdout = String::new();
    let mut build_stderr = String::new();

    if widget_dir.join("package.json").is_file() {
        let output = Command::new("npm")
            .args(["run", "build"])
            .current_dir(&widget_dir)
            .output()
            .or_else(|_| {
                Command::new("npx")
                    .args(["vite", "build"])
                    .current_dir(&widget_dir)
                    .output()
            })
            .map_err(|e| format!("Failed to launch local Vite build in '{}': {e}", widget_dir.display()))?;

        build_stdout = String::from_utf8_lossy(&output.stdout).to_string();
        build_stderr = String::from_utf8_lossy(&output.stderr).to_string();

        if !output.status.success() {
            return Ok(WidgetBuildResult {
                ok: false,
                slot_id: slot.clone(),
                bundle_path: widget_dir
                    .join("dist")
                    .join("bundle.js")
                    .to_string_lossy()
                    .to_string(),
                logical_url: format!("widget://{slot}/bundle.js"),
                sri_hash: String::new(),
                raw_bytes: 0,
                gzip_bytes: 0,
                max_gzip_bytes: max_gzip_bytes
                    .map(|m| m.min(MAX_WIDGET_GZIP_BYTES))
                    .unwrap_or(MAX_WIDGET_GZIP_BYTES),
                forbidden_apis: vec![],
                build_stdout,
                build_stderr: build_stderr.clone(),
                errors: vec![format!(
                    "Local Vite widget build failed (exit {:?}): {}",
                    output.status.code(),
                    build_stderr.trim()
                )],
            });
        }
    }

    let bundle_path = locate_built_bundle(&widget_dir)?;
    let raw = fs::read(&bundle_path)
        .map_err(|e| format!("Failed to read widget bundle '{}': {e}", bundle_path.display()))?;
    let scan = scan_widget_bundle_security(&raw, max_gzip_bytes)?;

    Ok(WidgetBuildResult {
        ok: scan.passed,
        slot_id: slot.clone(),
        bundle_path: bundle_path.to_string_lossy().to_string(),
        logical_url: format!("widget://{slot}/bundle.js"),
        sri_hash: scan.sri_hash,
        raw_bytes: scan.raw_bytes,
        gzip_bytes: scan.gzip_bytes,
        max_gzip_bytes: scan.max_gzip_bytes,
        forbidden_apis: scan.forbidden_apis,
        build_stdout,
        build_stderr,
        errors: scan.errors,
    })
}

/// Computes a deterministic fingerprint of files inside a widget directory (mtime + size),
/// ignoring `node_modules` and `.git`.
pub fn compute_widget_dir_fingerprint(dir: &Path) -> String {
    fn walk(root: &Path, current: &Path, acc: &mut Vec<String>) {
        let Ok(entries) = fs::read_dir(current) else {
            return;
        };
        for entry in entries.flatten() {
            let path = entry.path();
            let name = entry.file_name().to_string_lossy().to_string();
            if name == "node_modules" || name == ".git" {
                continue;
            }
            if path.is_dir() {
                walk(root, &path, acc);
            } else if let Ok(meta) = entry.metadata() {
                let rel = path
                    .strip_prefix(root)
                    .unwrap_or(&path)
                    .to_string_lossy()
                    .replace('\\', "/");
                let mtime_ms = meta
                    .modified()
                    .ok()
                    .and_then(|t| t.duration_since(UNIX_EPOCH).ok())
                    .map(|d| d.as_millis())
                    .unwrap_or(0);
                acc.push(format!("{rel}:{}:{mtime_ms}", meta.len()));
            }
        }
    }

    let mut entries = Vec::new();
    walk(dir, dir, &mut entries);
    entries.sort();
    let joined = entries.join("\n");
    let digest = Sha256::digest(joined.as_bytes());
    hex::encode(digest)
}

fn active_watchers() -> &'static Mutex<HashSet<String>> {
    static WATCHERS: OnceLock<Mutex<HashSet<String>>> = OnceLock::new();
    WATCHERS.get_or_init(|| Mutex::new(HashSet::new()))
}

/// Tauri command: builds a CustomWidgetSlot locally via Vite + runs SHA-256 SRI & security gates.
#[tauri::command]
pub fn build_custom_widget(
    pack_dir: String,
    slot_id: String,
    max_gzip_bytes: Option<usize>,
) -> Result<WidgetBuildResult, String> {
    build_custom_widget_core(Path::new(&pack_dir), &slot_id, max_gzip_bytes)
}

/// Tauri command: starts a lightweight background file watcher on a widget directory and emits
/// `"widget:changed"` Tauri events whenever source or `dist/` files change.
#[tauri::command]
pub fn watch_widget_dir(
    app: tauri::AppHandle,
    widget_dir: String,
    slot_id: String,
    poll_interval_ms: Option<u64>,
) -> Result<WidgetWatchStatus, String> {
    let slot = validate_slot_id(&slot_id)?;
    let dir_path = PathBuf::from(&widget_dir);
    if !dir_path.is_dir() {
        return Err(format!("Widget directory does not exist: '{widget_dir}'"));
    }
    let initial_fingerprint = compute_widget_dir_fingerprint(&dir_path);
    let watch_key = format!("{}::{}", dir_path.display(), slot);

    let should_spawn = {
        let mut set = active_watchers()
            .lock()
            .map_err(|_| "watcher lock poisoned".to_string())?;
        set.insert(watch_key)
    };

    if should_spawn {
        let interval = Duration::from_millis(poll_interval_ms.unwrap_or(500).max(200));
        let mut last_fp = initial_fingerprint.clone();
        let dir_clone = dir_path.clone();
        let dir_str = widget_dir.clone();
        let slot_clone = slot.clone();

        std::thread::spawn(move || loop {
            std::thread::sleep(interval);
            if !dir_clone.exists() {
                break;
            }
            let current_fp = compute_widget_dir_fingerprint(&dir_clone);
            if current_fp != last_fp {
                last_fp = current_fp.clone();
                let _ = app.emit(
                    WIDGET_CHANGED_EVENT,
                    WidgetChangedPayload {
                        slot_id: slot_clone.clone(),
                        widget_dir: dir_str.clone(),
                        fingerprint: current_fp,
                    },
                );
            }
        });
    }

    Ok(WidgetWatchStatus {
        watching: true,
        widget_dir,
        slot_id: slot,
        event_name: WIDGET_CHANGED_EVENT.to_string(),
        initial_fingerprint,
    })
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn scans_clean_widget_and_computes_exact_sri_sha256() {
        let code = br#"
// Comment mentioning fetch() and eval() should not trigger false positives
const msg = "Never use XMLHttpRequest or WebSocket inside sandbox";
export function renderWidget(state) {
  return { title: msg, count: state.items.length };
}
"#;
        let scan = scan_widget_bundle_security(code, None).unwrap();
        assert!(scan.passed, "expected clean bundle to pass, errors={:?}", scan.errors);
        assert!(scan.forbidden_apis.is_empty());
        assert_eq!(scan.sri_hash, compute_sri_sha256(code));
        assert!(scan.sri_hash.starts_with("sha256-"));
        assert!(scan.gzip_bytes > 0 && scan.gzip_bytes <= MAX_WIDGET_GZIP_BYTES);
    }

    #[test]
    fn rejects_forbidden_network_and_eval_apis_review_focus_5() {
        let cases = [
            ("fetch(", "export function run(){ return fetch('https://evil.test'); }"),
            ("XMLHttpRequest", "export function run(){ return new XMLHttpRequest(); }"),
            ("WebSocket", "export function run(){ return new WebSocket('wss://evil.test'); }"),
            ("eval(", "export function run(x){ return eval(x); }"),
            ("new Function", "export function run(x){ return new Function('return ' + x)(); }"),
        ];

        for (expected_api, src) in cases {
            let scan = scan_widget_bundle_security(src.as_bytes(), None).unwrap();
            assert!(!scan.passed, "expected {expected_api} to fail security scan");
            assert!(
                scan.forbidden_apis.iter().any(|a| a == expected_api),
                "expected {expected_api} in {:?} for source {src}",
                scan.forbidden_apis
            );
        }
    }

    #[test]
    fn rejects_widget_exceeding_300kb_gzip_budget_review_focus_5() {
        // Generate incompressible pseudo-random ASCII bytes (> 300 KB after gzip)
        let mut state: u64 = 0x9e3779b97f4a7c15;
        let alphabet = b"ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_";
        let mut payload = Vec::with_capacity(560 * 1024);
        payload.extend_from_slice(b"export const DATA = \"");
        for _ in 0..(550 * 1024) {
            state ^= state << 13;
            state ^= state >> 7;
            state ^= state << 17;
            let ch = alphabet[(state as usize) % alphabet.len()];
            payload.push(ch);
        }
        payload.extend_from_slice(b"\";");

        let scan = scan_widget_bundle_security(&payload, None).unwrap();
        assert!(
            scan.gzip_bytes > MAX_WIDGET_GZIP_BYTES,
            "expected gzip size > 300KB, got {}",
            scan.gzip_bytes
        );
        assert!(!scan.passed);
        assert!(scan.errors.iter().any(|e| e.contains("exceeds maximum")));
    }

    #[test]
    fn builds_and_scans_precompiled_widget_in_pack_dir() {
        let tmp = std::env::temp_dir().join(format!(
            "fde-widget-build-test-{}",
            std::process::id()
        ));
        let _ = fs::remove_dir_all(&tmp);
        let dist = tmp.join("widgets").join("heatmap").join("dist");
        fs::create_dir_all(&dist).unwrap();
        let js = b"export default function Heatmap(props){ return props.dataModel; }";
        fs::write(dist.join("bundle.js"), js).unwrap();

        let res = build_custom_widget_core(&tmp, "heatmap", None).unwrap();
        assert!(res.ok, "expected widget build scan to pass, errors={:?}", res.errors);
        assert_eq!(res.logical_url, "widget://heatmap/bundle.js");
        assert_eq!(res.sri_hash, compute_sri_sha256(js));

        let fp1 = compute_widget_dir_fingerprint(&tmp.join("widgets").join("heatmap"));
        fs::write(dist.join("bundle.js"), b"export default function Heatmap(){ return 2; }").unwrap();
        let fp2 = compute_widget_dir_fingerprint(&tmp.join("widgets").join("heatmap"));
        assert_ne!(fp1, fp2);

        let _ = fs::remove_dir_all(&tmp);
    }
}
