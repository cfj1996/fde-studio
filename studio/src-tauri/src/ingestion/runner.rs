use rusqlite::params;
use sha2::{Digest, Sha256};
use std::collections::HashMap;
use std::path::Path;
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::{Arc, Condvar, Mutex, OnceLock};
use std::thread;
use tauri::Emitter;

use crate::map_db::{now_rfc3339, MapDb};
use crate::workspace_store::to_logical_locator;

use super::blob_store::BlobStore;
use super::code_repo::CodeRepoExtractor;
use super::docs::DocsExtractor;
use super::image_blob::ImageBlobExtractor;
use super::mcp::McpDevExtractor;
use super::openapi::OpenApiExtractor;
use super::store::{
    compute_source_id, persist_extracted_facts, sync_logical_source_to_workspace, update_job_status,
};
use super::types::{
    ExtractedFact, ExtractionContext, IngestionProgressPayload, SourceAddAndIndexResponse,
    SourceControlJobResponse, SourceExtractor, SourceRecord, INGESTION_PROGRESS_EVENT,
};

#[derive(Debug)]
pub struct JobControl {
    paused: AtomicBool,
    cancelled: AtomicBool,
    gate: (Mutex<bool>, Condvar),
}

impl JobControl {
    pub fn new() -> Self {
        Self {
            paused: AtomicBool::new(false),
            cancelled: AtomicBool::new(false),
            gate: (Mutex::new(false), Condvar::new()),
        }
    }

    pub fn pause(&self) {
        self.paused.store(true, Ordering::SeqCst);
        if let Ok(mut g) = self.gate.0.lock() {
            *g = true;
        }
    }

    pub fn resume(&self) {
        self.paused.store(false, Ordering::SeqCst);
        if let Ok(mut g) = self.gate.0.lock() {
            *g = false;
            self.gate.1.notify_all();
        }
    }

    pub fn cancel(&self) {
        self.cancelled.store(true, Ordering::SeqCst);
        self.paused.store(false, Ordering::SeqCst);
        if let Ok(mut g) = self.gate.0.lock() {
            *g = false;
            self.gate.1.notify_all();
        }
    }

    pub fn is_cancelled(&self) -> bool {
        self.cancelled.load(Ordering::SeqCst)
    }

    pub fn is_paused(&self) -> bool {
        self.paused.load(Ordering::SeqCst)
    }

    pub fn check_point(&self) -> Result<(), String> {
        if self.is_cancelled() {
            return Err("cancelled".to_string());
        }
        if self.is_paused() {
            let (lock, cvar) = &self.gate;
            if let Ok(mut paused_guard) = lock.lock() {
                while *paused_guard && !self.is_cancelled() {
                    paused_guard = match cvar.wait(paused_guard) {
                        Ok(g) => g,
                        Err(_) => break,
                    };
                }
            }
        }
        if self.is_cancelled() {
            return Err("cancelled".to_string());
        }
        Ok(())
    }
}

impl Default for JobControl {
    fn default() -> Self {
        Self::new()
    }
}

fn active_jobs() -> &'static Mutex<HashMap<String, Arc<JobControl>>> {
    static JOBS: OnceLock<Mutex<HashMap<String, Arc<JobControl>>>> = OnceLock::new();
    JOBS.get_or_init(|| Mutex::new(HashMap::new()))
}

pub fn resolve_extractor(kind: &str) -> Result<Box<dyn SourceExtractor>, String> {
    match kind.trim() {
        "openapi" => Ok(Box::new(OpenApiExtractor)),
        "doc_file" | "pack_kb" | "global_kb_ref" => Ok(Box::new(DocsExtractor)),
        "code_repo" => Ok(Box::new(CodeRepoExtractor)),
        "image" => Ok(Box::new(ImageBlobExtractor::default())),
        "mcp_dev" => Ok(Box::new(McpDevExtractor)),
        other => Err(format!("Unsupported source kind: '{other}'")),
    }
}

pub fn run_source_ingestion_sync(
    pack_dir: &Path,
    kind: &str,
    name: &str,
    locator: &str,
    options: &serde_json::Value,
    control: Option<Arc<JobControl>>,
) -> Result<(SourceRecord, String, Vec<ExtractedFact>), String> {
    let extractor = resolve_extractor(kind)?;
    let source_id = options
        .get("sourceId")
        .and_then(|v| v.as_str())
        .map(String::from)
        .unwrap_or_else(|| compute_source_id(kind, name, locator));
    let job_id = format!(
        "job_{}_{}",
        &source_id,
        hex::encode(Sha256::digest(now_rfc3339().as_bytes()))
            .chars()
            .take(8)
            .collect::<String>()
    );

    let logical_locator = if kind == "image" && Path::new(locator).is_file() {
        let (sha, _) = BlobStore::for_pack(pack_dir).put_file(Path::new(locator))?;
        format!("blob:{sha}")
    } else {
        to_logical_locator(pack_dir, locator)
    };
    let now = now_rfc3339();
    let base_revision = options.get("baseRevision").and_then(|v| v.as_i64());

    {
        let db = MapDb::open_for_pack(pack_dir)?;
        db.conn()
            .execute(
                r#"
                INSERT INTO sources(source_id, kind, name, locator, digest, base_revision, status, fact_count, last_synced_at)
                VALUES (?1, ?2, ?3, ?4, '', ?5, 'indexing', 0, ?6)
                ON CONFLICT(source_id) DO UPDATE SET
                    name = excluded.name,
                    locator = excluded.locator,
                    base_revision = COALESCE(excluded.base_revision, sources.base_revision),
                    status = 'indexing',
                    error_message = NULL,
                    last_synced_at = excluded.last_synced_at
                "#,
                params![source_id, kind, name, logical_locator, base_revision, now],
            )
            .map_err(|e| format!("register source '{source_id}': {e}"))?;
        db.conn()
            .execute(
                "INSERT OR REPLACE INTO ingestion_jobs(job_id, source_id, status, processed_items, total_items, updated_at) VALUES (?1, ?2, 'running', 0, 0, ?3)",
                params![job_id, source_id, now],
            )
            .map_err(|e| format!("insert ingestion job: {e}"))?;
    }

    let ctrl = control.unwrap_or_else(|| Arc::new(JobControl::new()));
    let ctx = ExtractionContext {
        pack_dir,
        source_id: &source_id,
        name,
        raw_locator: locator,
        options,
    };

    let mut last_processed = 0usize;
    let mut last_total = 0usize;
    let extract_res = extractor.extract(&ctx, &ctrl, &mut |processed, total, _item| {
        last_processed = processed;
        last_total = total;
    });

    match extract_res {
        Ok(facts) => {
            let (count, digest) = persist_extracted_facts(pack_dir, &source_id, &facts)?;
            crate::code_graph::post_ingest_code_graph_hook(pack_dir, &source_id, kind, locator);
            let _ = super::cold_catalog::project_cold_catalog_for_source(pack_dir, &source_id, kind, &facts);
            update_job_status(pack_dir, &job_id, "completed", count, count, None);
            sync_logical_source_to_workspace(
                pack_dir,
                &source_id,
                kind,
                name,
                &logical_locator,
                &digest,
                base_revision,
            );
            Ok((
                SourceRecord {
                    source_id,
                    kind: kind.to_string(),
                    name: name.to_string(),
                    locator: logical_locator,
                    digest,
                    base_revision,
                    status: "ready".to_string(),
                    error_message: None,
                    fact_count: count,
                    last_synced_at: now_rfc3339(),
                    role: "auto".to_string(),
                    effective_role: crate::recognition::resolve_effective_source_role(kind, "auto")
                        .to_string(),
                },
                job_id,
                facts,
            ))
        }
        Err(err) if err == "cancelled" => {
            update_job_status(pack_dir, &job_id, "cancelled", last_processed, last_total, None);
            if let Ok(db) = MapDb::open_for_pack(pack_dir) {
                let _ = db.conn().execute(
                    "UPDATE sources SET status = 'paused' WHERE source_id = ?1",
                    params![source_id],
                );
            }
            Err("cancelled".to_string())
        }
        Err(err) => {
            update_job_status(pack_dir, &job_id, "failed", last_processed, last_total, Some(&err));
            if let Ok(db) = MapDb::open_for_pack(pack_dir) {
                let _ = db.conn().execute(
                    "UPDATE sources SET status = 'error', error_message = ?1 WHERE source_id = ?2",
                    params![err, source_id],
                );
            }
            Err(err)
        }
    }
}

pub fn source_add_and_index_core(
    app: Option<tauri::AppHandle>,
    pack_dir: &Path,
    kind: &str,
    name: &str,
    locator: &str,
    options: serde_json::Value,
) -> Result<SourceAddAndIndexResponse, String> {
    let _ = resolve_extractor(kind)?;
    let source_id = options
        .get("sourceId")
        .and_then(|v| v.as_str())
        .map(String::from)
        .unwrap_or_else(|| compute_source_id(kind, name, locator));
    let job_id = format!(
        "job_{}_{}",
        source_id,
        std::time::SystemTime::now()
            .duration_since(std::time::UNIX_EPOCH)
            .map(|d| d.as_nanos() % 1_000_000)
            .unwrap_or(0)
    );

    let logical_locator = if kind == "image" && Path::new(locator).is_file() {
        let (sha, _) = BlobStore::for_pack(pack_dir).put_file(Path::new(locator))?;
        format!("blob:{sha}")
    } else {
        to_logical_locator(pack_dir, locator)
    };
    let now = now_rfc3339();
    let base_revision = options.get("baseRevision").and_then(|v| v.as_i64());

    {
        let db = MapDb::open_for_pack(pack_dir)?;
        db.conn()
            .execute(
                r#"
                INSERT INTO sources(source_id, kind, name, locator, digest, base_revision, status, fact_count, last_synced_at)
                VALUES (?1, ?2, ?3, ?4, '', ?5, 'indexing', 0, ?6)
                ON CONFLICT(source_id) DO UPDATE SET
                    name = excluded.name,
                    locator = excluded.locator,
                    status = 'indexing',
                    error_message = NULL,
                    last_synced_at = excluded.last_synced_at
                "#,
                params![source_id, kind, name, logical_locator, base_revision, now],
            )
            .map_err(|e| format!("upsert source: {e}"))?;
        db.conn()
            .execute(
                "INSERT OR REPLACE INTO ingestion_jobs(job_id, source_id, status, processed_items, total_items, updated_at) VALUES (?1, ?2, 'queued', 0, 0, ?3)",
                params![job_id, source_id, now],
            )
            .map_err(|e| format!("insert ingestion job: {e}"))?;
    }

    let ctrl = Arc::new(JobControl::new());
    if let Ok(mut map) = active_jobs().lock() {
        map.insert(job_id.clone(), Arc::clone(&ctrl));
    }

    let pack_dir_bg = pack_dir.to_path_buf();
    let kind_bg = kind.to_string();
    let name_bg = name.to_string();
    let locator_bg = locator.to_string();
    let logical_bg = logical_locator.clone();
    let source_id_bg = source_id.clone();
    let job_id_bg = job_id.clone();
    let opts_bg = options;

    thread::spawn(move || {
        update_job_status(&pack_dir_bg, &job_id_bg, "running", 0, 0, None);
        if let Ok(extractor) = resolve_extractor(&kind_bg) {
            let ctx = ExtractionContext {
                pack_dir: &pack_dir_bg,
                source_id: &source_id_bg,
                name: &name_bg,
                raw_locator: &locator_bg,
                options: &opts_bg,
            };
            let mut last_p = 0usize;
            let mut last_t = 0usize;
            let res = extractor.extract(&ctx, &ctrl, &mut |processed, total, item| {
                last_p = processed;
                last_t = total;
                update_job_status(&pack_dir_bg, &job_id_bg, "running", processed, total, None);
                if let Some(ref handle) = app {
                    let _ = handle.emit(
                        INGESTION_PROGRESS_EVENT,
                        IngestionProgressPayload {
                            job_id: job_id_bg.clone(),
                            source_id: source_id_bg.clone(),
                            status: "running".to_string(),
                            processed,
                            total,
                            current_item: item.to_string(),
                        },
                    );
                }
            });

            match res {
                Ok(facts) => {
                    if let Ok((count, digest)) =
                        persist_extracted_facts(&pack_dir_bg, &source_id_bg, &facts)
                    {
                        crate::code_graph::post_ingest_code_graph_hook(&pack_dir_bg, &source_id_bg, &kind_bg, &locator_bg);
                        let _ = super::cold_catalog::project_cold_catalog_for_source(&pack_dir_bg, &source_id_bg, &kind_bg, &facts);
                        update_job_status(&pack_dir_bg, &job_id_bg, "completed", count, count, None);
                        sync_logical_source_to_workspace(
                            &pack_dir_bg,
                            &source_id_bg,
                            &kind_bg,
                            &name_bg,
                            &logical_bg,
                            &digest,
                            base_revision,
                        );
                        if let Some(ref handle) = app {
                            let _ = handle.emit(
                                INGESTION_PROGRESS_EVENT,
                                IngestionProgressPayload {
                                    job_id: job_id_bg.clone(),
                                    source_id: source_id_bg.clone(),
                                    status: "completed".to_string(),
                                    processed: count,
                                    total: count,
                                    current_item: "done".to_string(),
                                },
                            );
                        }
                    }
                }
                Err(e) if e == "cancelled" => {
                    update_job_status(&pack_dir_bg, &job_id_bg, "cancelled", last_p, last_t, None);
                    if let Some(ref handle) = app {
                        let _ = handle.emit(
                            INGESTION_PROGRESS_EVENT,
                            IngestionProgressPayload {
                                job_id: job_id_bg.clone(),
                                source_id: source_id_bg.clone(),
                                status: "cancelled".to_string(),
                                processed: last_p,
                                total: last_t,
                                current_item: String::new(),
                            },
                        );
                    }
                }
                Err(e) => {
                    update_job_status(&pack_dir_bg, &job_id_bg, "failed", last_p, last_t, Some(&e));
                    if let Ok(db) = MapDb::open_for_pack(&pack_dir_bg) {
                        let _ = db.conn().execute(
                            "UPDATE sources SET status = 'error', error_message = ?1 WHERE source_id = ?2",
                            params![e, source_id_bg],
                        );
                    }
                    if let Some(ref handle) = app {
                        let _ = handle.emit(
                            INGESTION_PROGRESS_EVENT,
                            IngestionProgressPayload {
                                job_id: job_id_bg.clone(),
                                source_id: source_id_bg.clone(),
                                status: "failed".to_string(),
                                processed: last_p,
                                total: last_t,
                                current_item: e,
                            },
                        );
                    }
                }
            }
        }
        if let Ok(mut map) = active_jobs().lock() {
            map.remove(&job_id_bg);
        }
    });

    Ok(SourceAddAndIndexResponse {
        source: SourceRecord {
            source_id,
            kind: kind.to_string(),
            name: name.to_string(),
            locator: logical_locator,
            digest: String::new(),
            base_revision,
            status: "indexing".to_string(),
            error_message: None,
            fact_count: 0,
            last_synced_at: now,
            role: "auto".to_string(),
            effective_role: crate::recognition::resolve_effective_source_role(kind, "auto")
                .to_string(),
        },
        job_id,
    })
}

pub fn source_control_job_core(
    pack_dir: &Path,
    job_id: &str,
    action: &str,
) -> Result<SourceControlJobResponse, String> {
    let new_status = match action.trim() {
        "pause" => {
            if let Ok(map) = active_jobs().lock() {
                if let Some(ctrl) = map.get(job_id) {
                    ctrl.pause();
                }
            }
            "paused"
        }
        "resume" => {
            if let Ok(map) = active_jobs().lock() {
                if let Some(ctrl) = map.get(job_id) {
                    ctrl.resume();
                }
            }
            "running"
        }
        "cancel" => {
            if let Ok(map) = active_jobs().lock() {
                if let Some(ctrl) = map.get(job_id) {
                    ctrl.cancel();
                }
            }
            "cancelled"
        }
        other => {
            return Err(format!(
                "Unsupported job control action '{other}': expected pause | resume | cancel"
            ))
        }
    };

    let db = MapDb::open_for_pack(pack_dir)?;
    db.conn()
        .execute(
            "UPDATE ingestion_jobs SET status = ?1, updated_at = ?2 WHERE job_id = ?3",
            params![new_status, now_rfc3339(), job_id],
        )
        .map_err(|e| format!("update ingestion job '{job_id}': {e}"))?;

    Ok(SourceControlJobResponse {
        job_id: job_id.to_string(),
        status: new_status.to_string(),
    })
}
