use ignore::WalkBuilder;
use reqwest::blocking::Client;
use std::fs;
use std::path::Path;
use std::time::Duration;

use super::types::{LocalPathInspection, SourceInspectLocalPathsResponse};

pub fn is_http_url(raw: &str) -> bool {
    let trimmed = raw.trim().to_ascii_lowercase();
    trimmed.starts_with("http://") || trimmed.starts_with("https://")
}

pub fn fetch_remote_url_bytes(
    url: &str,
    options: &serde_json::Value,
) -> Result<Vec<u8>, String> {
    let trimmed = url.trim();
    if !is_http_url(trimmed) {
        return Err(format!("Unsupported remote URL scheme: '{trimmed}'"));
    }
    let client = Client::builder()
        .timeout(Duration::from_secs(15))
        .build()
        .map_err(|e| format!("build HTTP client: {e}"))?;

    let mut req = client.get(trimmed);
    if let Some(tok) = options
        .get("bearerToken")
        .and_then(|v| v.as_str())
        .map(str::trim)
        .filter(|s| !s.is_empty())
    {
        req = req.bearer_auth(tok);
    }
    if let Some(hdrs) = options.get("headers").and_then(|v| v.as_object()) {
        for (k, v) in hdrs {
            if let Some(val_str) = v.as_str() {
                if !k.trim().is_empty() {
                    req = req.header(k.trim(), val_str);
                }
            }
        }
    }

    let resp = req
        .send()
        .map_err(|e| format!("HTTP GET '{trimmed}' failed: {e}"))?;
    let status = resp.status();
    if !status.is_success() {
        let body = resp.text().unwrap_or_default();
        return Err(format!(
            "Remote source '{trimmed}' returned HTTP {}: {}",
            status.as_u16(),
            body.chars().take(200).collect::<String>().trim()
        ));
    }
    let bytes = resp
        .bytes()
        .map_err(|e| format!("read remote response body from '{trimmed}': {e}"))?;
    Ok(bytes.to_vec())
}

pub fn fetch_remote_url_text(url: &str, options: &serde_json::Value) -> Result<String, String> {
    let bytes = fetch_remote_url_bytes(url, options)?;
    Ok(String::from_utf8_lossy(&bytes).to_string())
}

pub fn inspect_local_paths_core(
    paths: &[String],
) -> Result<SourceInspectLocalPathsResponse, String> {
    let mut items = Vec::with_capacity(paths.len());

    for raw in paths {
        let trimmed = raw.trim();
        if trimmed.is_empty() {
            continue;
        }
        let p = Path::new(trimmed);
        let meta = fs::metadata(p)
            .map_err(|e| format!("Cannot inspect local path '{trimmed}': {e}"))?;
        let name = p
            .file_name()
            .and_then(|n| n.to_str())
            .filter(|s| !s.is_empty())
            .unwrap_or(trimmed)
            .to_string();

        if meta.is_dir() {
            let mut count = 0usize;
            let mut capped = false;
            let walker = WalkBuilder::new(p)
                .standard_filters(true)
                .git_ignore(true)
                .git_global(false)
                .require_git(false)
                .build();
            for entry in walker.flatten() {
                if entry.file_type().map(|ft| ft.is_file()).unwrap_or(false) {
                    count += 1;
                    if count >= 5000 {
                        capped = true;
                        break;
                    }
                }
            }
            let summary = if capped {
                "本地目录 · 5000+ 个文件（含代码/OpenAPI/文档）".to_string()
            } else {
                format!("本地目录 · {count} 个文件（含代码/OpenAPI/文档）")
            };
            items.push(LocalPathInspection {
                path: trimmed.to_string(),
                name,
                is_dir: true,
                detected_kind: "code_repo".to_string(),
                summary,
            });
            continue;
        }

        let ext = p
            .extension()
            .and_then(|e| e.to_str())
            .unwrap_or("")
            .to_ascii_lowercase();
        let size_kb = (meta.len() + 1023) / 1024;

        let (detected_kind, summary) = match ext.as_str() {
            "yaml" | "yml" | "json" => {
                let sample = fs::read(p)
                    .ok()
                    .map(|b| {
                        let slice = &b[..b.len().min(8192)];
                        String::from_utf8_lossy(slice).to_ascii_lowercase()
                    })
                    .unwrap_or_default();
                if sample.contains("openapi") || sample.contains("swagger") {
                    (
                        "openapi".to_string(),
                        format!("OpenAPI / Swagger 规范 ({size_kb} KB)"),
                    )
                } else {
                    (
                        "doc_file".to_string(),
                        format!("结构化文本/配置文件 ({size_kb} KB)"),
                    )
                }
            }
            "md" | "pdf" | "txt" | "csv" | "docx" | "xlsx" => (
                "doc_file".to_string(),
                format!("{} 文档 ({size_kb} KB)", ext.to_ascii_uppercase()),
            ),
            "png" | "jpg" | "jpeg" | "webp" | "svg" => (
                "image".to_string(),
                format!("{} 图片资料 ({size_kb} KB)", ext.to_ascii_uppercase()),
            ),
            _ => ("doc_file".to_string(), format!("本地文件 ({size_kb} KB)")),
        };

        items.push(LocalPathInspection {
            path: trimmed.to_string(),
            name,
            is_dir: false,
            detected_kind,
            summary,
        });
    }

    Ok(SourceInspectLocalPathsResponse { items })
}
