use serde::{Deserialize, Serialize};
use sha2::{Digest, Sha256};
use std::fs;
use std::path::Path;

use super::{
    scrub_cloud_context, BlobStore, ExtractedFact, ExtractionContext, JobControl, SourceExtractor,
};

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct VisionAnnotation {
    pub fact_type: String,
    pub title: String,
    pub summary: String,
    pub detected_fields: Vec<String>,
}

/// Pluggable multimodal vision adapter trait (allows cloud VLM or local OCR plugin injection).
pub trait MultimodalVisionAdapter: Send + Sync {
    fn analyze(
        &self,
        name: &str,
        mime: &str,
        width: u32,
        height: u32,
        bytes: &[u8],
    ) -> Result<VisionAnnotation, String>;
}

pub struct OfflineDeterministicVisionAdapter;

impl MultimodalVisionAdapter for OfflineDeterministicVisionAdapter {
    fn analyze(
        &self,
        name: &str,
        mime: &str,
        width: u32,
        height: u32,
        _bytes: &[u8],
    ) -> Result<VisionAnnotation, String> {
        let lower = name.to_ascii_lowercase();
        let fact_type = if lower.contains("form") || lower.contains("表单") || lower.contains("ui")
        {
            "ui_form_hint"
        } else {
            "visual_flow"
        };
        // Scrub any sensitive strings in caption/filename before returning structured summary
        let clean_name = scrub_cloud_context(name).text;
        Ok(VisionAnnotation {
            fact_type: fact_type.to_string(),
            title: clean_name.clone(),
            summary: format!("Visual asset '{clean_name}' ({mime}, {width}x{height})"),
            detected_fields: vec![],
        })
    }
}

pub struct ImageBlobExtractor {
    adapter: Box<dyn MultimodalVisionAdapter>,
}

impl Default for ImageBlobExtractor {
    fn default() -> Self {
        Self {
            adapter: Box::new(OfflineDeterministicVisionAdapter),
        }
    }
}

fn detect_image_meta(bytes: &[u8], ext: &str) -> (&'static str, u32, u32) {
    // PNG signature + IHDR width/height at offsets 16..24
    if bytes.len() >= 24 && bytes[0..8] == [0x89, b'P', b'N', b'G', 0x0D, 0x0A, 0x1A, 0x0A] {
        let w = u32::from_be_bytes([bytes[16], bytes[17], bytes[18], bytes[19]]);
        let h = u32::from_be_bytes([bytes[20], bytes[21], bytes[22], bytes[23]]);
        return ("image/png", w, h);
    }
    // JPEG magic
    if bytes.len() >= 2 && bytes[0] == 0xFF && bytes[1] == 0xD8 {
        return ("image/jpeg", 0, 0);
    }
    // WebP magic
    if bytes.len() >= 12 && &bytes[0..4] == b"RIFF" && &bytes[8..12] == b"WEBP" {
        return ("image/webp", 0, 0);
    }
    if ext == "svg" {
        return ("image/svg+xml", 0, 0);
    }
    ("application/octet-stream", 0, 0)
}

impl SourceExtractor for ImageBlobExtractor {
    fn kind(&self) -> &'static str {
        "image"
    }

    fn extract(
        &self,
        ctx: &ExtractionContext<'_>,
        control: &JobControl,
        on_progress: &mut dyn FnMut(usize, usize, &str),
    ) -> Result<Vec<ExtractedFact>, String> {
        control.check_point()?;
        let store = BlobStore::for_pack(ctx.pack_dir);

        let (sha, bytes, ext) = if let Some(existing_sha) = ctx.raw_locator.strip_prefix("blob:") {
            let p = store.get_path(existing_sha);
            let b = fs::read(&p)
                .map_err(|e| format!("read image blob '{}': {e}", p.display()))?;
            (existing_sha.to_string(), b, "bin".to_string())
        } else {
            let src_path = if Path::new(ctx.raw_locator).is_file() {
                Path::new(ctx.raw_locator).to_path_buf()
            } else {
                ctx.pack_dir.join(ctx.raw_locator)
            };
            let b = fs::read(&src_path)
                .map_err(|e| format!("read image file '{}': {e}", src_path.display()))?;
            let (sha, _) = store.put_bytes(&b)?;
            let ext = src_path
                .extension()
                .and_then(|e| e.to_str())
                .unwrap_or("png")
                .to_ascii_lowercase();
            (sha, b, ext)
        };

        let (mime, width, height) = detect_image_meta(&bytes, &ext);

        // Write lightweight SVG placeholder thumbnail alongside blob for fast map preview
        let thumb_path = store.blobs_dir().join(format!("{sha}.thumb.svg"));
        if !thumb_path.is_file() {
            let svg = format!(
                r##"<svg xmlns="http://www.w3.org/2000/svg" width="160" height="90"><rect width="100%" height="100%" fill="#1e293b"/><text x="12" y="48" fill="#cbd5e1" font-size="12">{mime} {width}x{height}</text></svg>"##
            );
            let _ = fs::write(&thumb_path, svg);
        }

        let annotation = self.adapter.analyze(ctx.name, mime, width, height, &bytes)?;
        let digest = hex::encode(Sha256::digest(
            format!("{sha}:{}:{}", annotation.fact_type, annotation.summary).as_bytes(),
        ));
        let anchor = format!("blob:{sha}");

        let fact = ExtractedFact {
            fact_id: format!("img:{}:{}", ctx.source_id, &sha[..12]),
            fact_type: annotation.fact_type,
            title: annotation.title.clone(),
            anchor: Some(anchor.clone()),
            digest,
            payload_json: serde_json::json!({
                "blobRef": anchor,
                "thumbRef": format!("blob:{sha}.thumb.svg"),
                "mime": mime,
                "width": width,
                "height": height,
                "byteSize": bytes.len(),
                "summary": annotation.summary,
                "detectedFields": annotation.detected_fields
            }),
            domain_hint: "visual".to_string(),
            body_for_fts: format!("{} {}", annotation.title, annotation.summary),
        };

        on_progress(1, 1, &annotation.title);
        Ok(vec![fact])
    }
}
