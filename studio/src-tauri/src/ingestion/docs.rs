use sha2::{Digest, Sha256};
use std::fs;
use std::path::Path;

use super::{
    fetch_remote_url_bytes, is_http_url, ExtractedFact, ExtractionContext, JobControl,
    SourceExtractor,
};

pub struct DocsExtractor;

fn slugify(s: &str) -> String {
    let mut out = String::new();
    for ch in s.chars() {
        if ch.is_alphanumeric() {
            for lower in ch.to_lowercase() {
                out.push(lower);
            }
        } else if ch == ' ' || ch == '-' || ch == '_' {
            if !out.ends_with('-') {
                out.push('-');
            }
        }
    }
    let trimmed = out.trim_matches('-');
    if trimmed.is_empty() {
        "section".to_string()
    } else {
        trimmed.chars().take(40).collect()
    }
}

pub fn extract_markdown_from_str(
    source_id: &str,
    file_label: &str,
    content: &str,
    control: &JobControl,
    on_progress: &mut dyn FnMut(usize, usize, &str),
) -> Result<Vec<ExtractedFact>, String> {
    struct SectionBuf {
        heading: String,
        start_line: usize,
        lines: Vec<String>,
    }

    let mut sections: Vec<SectionBuf> = Vec::new();
    let mut current = SectionBuf {
        heading: file_label.trim_end_matches(".md").to_string(),
        start_line: 1,
        lines: Vec::new(),
    };

    for (idx, line) in content.lines().enumerate() {
        let trimmed = line.trim_start();
        if trimmed.starts_with('#') {
            let heading_text = trimmed.trim_start_matches('#').trim();
            if !heading_text.is_empty() {
                if !current.lines.is_empty() {
                    sections.push(current);
                }
                current = SectionBuf {
                    heading: heading_text.to_string(),
                    start_line: idx + 1,
                    lines: Vec::new(),
                };
                continue;
            }
        }
        current.lines.push(line.to_string());
    }
    if !current.lines.is_empty() || sections.is_empty() {
        sections.push(current);
    }

    let total = sections.len().max(1);
    let mut facts = Vec::new();
    let file_slug = slugify(file_label);

    for (i, sec) in sections.into_iter().enumerate() {
        control.check_point()?;
        let body = sec.lines.join("\n").trim().to_string();
        if body.is_empty() {
            continue;
        }
        let has_markdown_table = sec
            .lines
            .iter()
            .filter(|l| l.trim().starts_with('|') && l.trim().ends_with('|'))
            .count()
            >= 2;
        let fact_type = if has_markdown_table {
            "table_dict"
        } else {
            "rule_chunk"
        };
        let slug = slugify(&sec.heading);
        let anchor = format!("{file_label}#{slug}:L{}", sec.start_line);
        let digest = hex::encode(Sha256::digest(
            format!("{}|{}|{}", sec.heading, fact_type, body).as_bytes(),
        ));
        let fact_id = format!("doc:{source_id}:{file_slug}:{slug}:{}", i + 1);

        facts.push(ExtractedFact {
            fact_id,
            fact_type: fact_type.to_string(),
            title: sec.heading.clone(),
            anchor: Some(anchor),
            digest,
            payload_json: serde_json::json!({
                "heading": sec.heading,
                "content": body,
                "startLine": sec.start_line,
                "isTable": has_markdown_table
            }),
            domain_hint: "rules".to_string(),
            body_for_fts: format!("{} {}", sec.heading, body),
        });
        on_progress(i + 1, total, &sec.heading);
    }
    Ok(facts)
}

/// Pure-Rust deterministic PDF text-chunk extractor: parses PDF literal text operators `(...) Tj/TJ`
/// grouped by `/Type /Page` markers so PDF SOP/rule documents chunk cleanly with `page:N` anchors.
fn extract_pdf_chunks(
    source_id: &str,
    file_label: &str,
    raw_bytes: &[u8],
    control: &JobControl,
    on_progress: &mut dyn FnMut(usize, usize, &str),
) -> Result<Vec<ExtractedFact>, String> {
    let text_lossy = String::from_utf8_lossy(raw_bytes);
    let raw_pages: Vec<&str> = text_lossy.split("/Type /Page").collect();
    let page_segments: Vec<&str> = if raw_pages.len() > 1 {
        raw_pages.into_iter().skip(1).collect()
    } else {
        vec![text_lossy.as_ref()]
    };

    let total = page_segments.len().max(1);
    let mut facts = Vec::new();

    for (idx, seg) in page_segments.iter().enumerate() {
        control.check_point()?;
        let page_num = idx + 1;
        let mut extracted_runs = Vec::new();
        let bytes = seg.as_bytes();
        let mut i = 0;
        while i < bytes.len() {
            if bytes[i] == b'(' {
                i += 1;
                let mut depth = 1usize;
                let mut buf = Vec::new();
                while i < bytes.len() && depth > 0 {
                    let b = bytes[i];
                    if b == b'\\' && i + 1 < bytes.len() {
                        buf.push(bytes[i + 1]);
                        i += 2;
                        continue;
                    }
                    if b == b'(' {
                        depth += 1;
                    } else if b == b')' {
                        depth -= 1;
                        if depth == 0 {
                            i += 1;
                            break;
                        }
                    }
                    buf.push(b);
                    i += 1;
                }
                let run = String::from_utf8_lossy(&buf).trim().to_string();
                if run.len() >= 2 && run.chars().any(|c| c.is_alphanumeric()) {
                    extracted_runs.push(run);
                }
            } else {
                i += 1;
            }
        }

        let page_text = if extracted_runs.is_empty() {
            seg.lines()
                .map(str::trim)
                .filter(|l| {
                    !l.is_empty()
                        && !l.starts_with('%')
                        && !l.starts_with("obj")
                        && !l.starts_with("endobj")
                        && !l.starts_with("stream")
                        && !l.starts_with("endstream")
                })
                .collect::<Vec<_>>()
                .join(" ")
        } else {
            extracted_runs.join(" ")
        };

        let trimmed = page_text.trim();
        if trimmed.is_empty() {
            continue;
        }

        let digest = hex::encode(Sha256::digest(trimmed.as_bytes()));
        let title = format!("{file_label} (Page {page_num})");
        let anchor = format!("{file_label}#page:{page_num}");
        facts.push(ExtractedFact {
            fact_id: format!("pdf:{source_id}:page:{page_num}"),
            fact_type: "rule_chunk".to_string(),
            title: title.clone(),
            anchor: Some(anchor),
            digest,
            payload_json: serde_json::json!({
                "page": page_num,
                "content": trimmed
            }),
            domain_hint: "rules".to_string(),
            body_for_fts: trimmed.to_string(),
        });
        on_progress(page_num, total, &title);
    }

    Ok(facts)
}

impl SourceExtractor for DocsExtractor {
    fn kind(&self) -> &'static str {
        "doc_file"
    }

    fn extract(
        &self,
        ctx: &ExtractionContext<'_>,
        control: &JobControl,
        on_progress: &mut dyn FnMut(usize, usize, &str),
    ) -> Result<Vec<ExtractedFact>, String> {
        control.check_point()?;

        // Support inline content option (e.g., for global_kb_ref synced content)
        if let Some(inline) = ctx.options.get("content").and_then(|v| v.as_str()) {
            return extract_markdown_from_str(ctx.source_id, ctx.name, inline, control, on_progress);
        }

        if is_http_url(ctx.raw_locator) {
            let bytes = fetch_remote_url_bytes(ctx.raw_locator, ctx.options)?;
            let label = url::Url::parse(ctx.raw_locator)
                .ok()
                .and_then(|u| {
                    u.path_segments()
                        .and_then(|mut s| s.next_back())
                        .filter(|s| !s.is_empty())
                        .map(String::from)
                })
                .unwrap_or_else(|| ctx.name.to_string());
            let is_pdf = label.to_ascii_lowercase().ends_with(".pdf")
                || bytes.starts_with(b"%PDF");
            if is_pdf {
                return extract_pdf_chunks(ctx.source_id, &label, &bytes, control, on_progress);
            }
            let content = String::from_utf8_lossy(&bytes);
            return extract_markdown_from_str(
                ctx.source_id,
                &label,
                &content,
                control,
                on_progress,
            );
        }

        let path = if Path::new(ctx.raw_locator).is_file() {
            Path::new(ctx.raw_locator).to_path_buf()
        } else {
            ctx.pack_dir.join(ctx.raw_locator)
        };
        let file_label = path
            .file_name()
            .and_then(|n| n.to_str())
            .unwrap_or(ctx.name);
        let ext = path
            .extension()
            .and_then(|e| e.to_str())
            .unwrap_or("")
            .to_ascii_lowercase();

        if ext == "pdf" {
            let bytes = fs::read(&path)
                .map_err(|e| format!("read PDF '{}': {e}", path.display()))?;
            extract_pdf_chunks(ctx.source_id, file_label, &bytes, control, on_progress)
        } else {
            let content = fs::read_to_string(&path)
                .map_err(|e| format!("read doc file '{}': {e}", path.display()))?;
            extract_markdown_from_str(ctx.source_id, file_label, &content, control, on_progress)
        }
    }
}
