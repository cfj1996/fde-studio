use hmac::{Hmac, Mac};
use reqwest::blocking::{multipart, Client};
use serde::{Deserialize, Serialize};
use sha2::{Digest, Sha256};
use std::collections::BTreeMap;
use std::fs;
use std::path::{Path, PathBuf};
use std::time::Duration;

type HmacSha256 = Hmac<Sha256>;

/// Maximum bundle upload size matching Hub `POST /control/v1/submissions` (20 MiB).
pub const MAX_SUBMISSION_BYTES: usize = 20 * 1024 * 1024;

/// Enterprise Studio policy pushed by Hub catalog APIs and persisted offline (Review Focus #4).
#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
pub struct StudioPolicy {
    pub allow_personal_byo_key: bool,
    #[serde(default)]
    pub hub_url: String,
    #[serde(default)]
    pub updated_at: String,
    #[serde(default)]
    pub signature: String,
}

/// On-disk cached policy envelope sealed with HMAC-SHA256 to prevent offline tampering.
#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
pub struct CachedStudioPolicyEnvelope {
    pub policy: StudioPolicy,
    pub local_seal: String,
}

/// Effective offline-verified policy returned to Studio UI/AI Copilot.
#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
pub struct EffectiveStudioPolicy {
    pub allow_personal_byo_key: bool,
    pub enforced_offline: bool,
    pub tampered: bool,
    pub source: String,
    pub hub_url: String,
    pub updated_at: String,
    pub reason: String,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct PackDepsLock {
    pub lock_version: u32,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub generated_at: String,
    #[serde(default, skip_serializing_if = "BTreeMap::is_empty")]
    pub packs: BTreeMap<String, LockedPack>,
    #[serde(default, skip_serializing_if = "BTreeMap::is_empty")]
    pub exports: BTreeMap<String, LockedExport>,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct LockedPack {
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub pack_id: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub version: String,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub dependencies: Vec<String>,
    #[serde(default, skip_serializing_if = "BTreeMap::is_empty")]
    pub exports: BTreeMap<String, LockedExport>,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct LockedExport {
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub pack_id: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub export_id: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub version: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub name: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub description: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub input_schema: Option<serde_json::Value>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub output_schema: Option<serde_json::Value>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub required_permissions: Option<serde_json::Value>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub sample_response: Option<serde_json::Value>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub dependencies: Vec<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct HubCatalogSyncResult {
    pub connectors: serde_json::Value,
    pub exports: serde_json::Value,
    pub knowledge_docs: serde_json::Value,
    pub studio_policy: EffectiveStudioPolicy,
    pub lockfile_path: String,
    pub policy_cache_path: String,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
pub struct HubSubmissionResult {
    pub id: String,
    pub pack_id: String,
    pub status: String,
    #[serde(default)]
    pub sha256: String,
    #[serde(default)]
    pub review_url: String,
    #[serde(default)]
    pub knowledge_conflicts: Vec<serde_json::Value>,
    #[serde(default)]
    pub raw: Option<serde_json::Value>,
}

fn default_policy_signing_key() -> String {
    if let Ok(k) = std::env::var("FDE_STUDIO_POLICY_KEY") {
        if !k.trim().is_empty() {
            return k;
        }
    }
    let user = std::env::var("USER")
        .or_else(|_| std::env::var("USERNAME"))
        .unwrap_or_else(|_| "fde-studio-local".to_string());
    format!("fde-studio-offline-policy-seal-v1::{user}")
}

pub fn default_policy_cache_path() -> PathBuf {
    if let Ok(custom) = std::env::var("FDE_STUDIO_POLICY_CACHE") {
        if !custom.trim().is_empty() {
            return PathBuf::from(custom);
        }
    }
    let base = std::env::var("HOME")
        .or_else(|_| std::env::var("USERPROFILE"))
        .map(PathBuf::from)
        .unwrap_or_else(|_| std::env::temp_dir());
    base.join(".fde-studio").join("studio-policy.cache.json")
}

/// Computes a deterministic HMAC-SHA256 hex seal over the canonical StudioPolicy fields.
pub fn compute_policy_seal(policy: &StudioPolicy, signing_key: &str) -> String {
    let payload = format!(
        "v1|allow_personal_byo_key={}|hub_url={}|updated_at={}|hub_sig={}",
        policy.allow_personal_byo_key,
        policy.hub_url.trim(),
        policy.updated_at.trim(),
        policy.signature.trim()
    );
    let mut mac =
        HmacSha256::new_from_slice(signing_key.as_bytes()).expect("HMAC accepts any key length");
    mac.update(payload.as_bytes());
    hex::encode(mac.finalize().into_bytes())
}

/// Persists a Hub-delivered `StudioPolicy` with a tamper-evident HMAC-SHA256 seal so enterprise
/// AI BYO-key restrictions remain enforced offline (Review Focus #4).
pub fn persist_studio_policy(
    cache_path: &Path,
    policy: &StudioPolicy,
    signing_key: &str,
) -> Result<CachedStudioPolicyEnvelope, String> {
    if let Some(parent) = cache_path.parent() {
        fs::create_dir_all(parent)
            .map_err(|e| format!("create policy cache dir '{}': {e}", parent.display()))?;
    }
    let envelope = CachedStudioPolicyEnvelope {
        policy: policy.clone(),
        local_seal: compute_policy_seal(policy, signing_key),
    };
    let json = serde_json::to_string_pretty(&envelope)
        .map_err(|e| format!("serialize studio policy cache: {e}"))?;
    fs::write(cache_path, format!("{json}\n"))
        .map_err(|e| format!("write studio policy cache '{}': {e}", cache_path.display()))?;
    Ok(envelope)
}

/// Verifies the locally persisted `studio_policy` cache offline (Review Focus #4).
/// - If Hub previously pushed `allow_personal_byo_key: false`, offline verification keeps it `false`.
/// - If the cache file is corrupted or tampered with on disk, verification FAILS CLOSED (`allow_personal_byo_key: false`, `tampered: true`).
/// - Only when no policy cache has ever been written does it default to `allow_personal_byo_key: true`.
pub fn verify_cached_studio_policy(
    cache_path: &Path,
    signing_key: &str,
) -> EffectiveStudioPolicy {
    if !cache_path.is_file() {
        return EffectiveStudioPolicy {
            allow_personal_byo_key: true,
            enforced_offline: false,
            tampered: false,
            source: "default".to_string(),
            hub_url: String::new(),
            updated_at: String::new(),
            reason: "No Hub studio_policy cached yet; personal BYO key allowed by default."
                .to_string(),
        };
    }

    let raw = match fs::read_to_string(cache_path) {
        Ok(s) => s,
        Err(e) => {
            return EffectiveStudioPolicy {
                allow_personal_byo_key: false,
                enforced_offline: true,
                tampered: true,
                source: "cached_error_fail_closed".to_string(),
                hub_url: String::new(),
                updated_at: String::new(),
                reason: format!(
                    "Unable to read cached studio_policy ({e}); failing closed with allow_personal_byo_key=false."
                ),
            };
        }
    };

    let envelope: CachedStudioPolicyEnvelope = match serde_json::from_str(&raw) {
        Ok(v) => v,
        Err(e) => {
            return EffectiveStudioPolicy {
                allow_personal_byo_key: false,
                enforced_offline: true,
                tampered: true,
                source: "cached_corrupt_fail_closed".to_string(),
                hub_url: String::new(),
                updated_at: String::new(),
                reason: format!(
                    "Cached studio_policy JSON corrupted ({e}); failing closed with allow_personal_byo_key=false."
                ),
            };
        }
    };

    let expected_seal = compute_policy_seal(&envelope.policy, signing_key);
    if envelope.local_seal != expected_seal {
        return EffectiveStudioPolicy {
            allow_personal_byo_key: false,
            enforced_offline: true,
            tampered: true,
            source: "cached_tampered_fail_closed".to_string(),
            hub_url: envelope.policy.hub_url,
            updated_at: envelope.policy.updated_at,
            reason: "Cached studio_policy seal mismatch (tampering detected); failing closed with allow_personal_byo_key=false."
                .to_string(),
        };
    }

    let allowed = envelope.policy.allow_personal_byo_key;
    EffectiveStudioPolicy {
        allow_personal_byo_key: allowed,
        enforced_offline: !allowed,
        tampered: false,
        source: "hub_cached_signed".to_string(),
        hub_url: envelope.policy.hub_url,
        updated_at: envelope.policy.updated_at,
        reason: if allowed {
            "Verified signed Hub studio_policy permits personal BYO key.".to_string()
        } else {
            "Verified signed Hub studio_policy enforces allow_personal_byo_key=false (offline-enforced)."
                .to_string()
        },
    }
}

fn extract_studio_policy(payload: &serde_json::Value, hub_url: &str) -> Option<StudioPolicy> {
    let obj = payload.get("studio_policy")?;
    let allow = obj.get("allow_personal_byo_key")?.as_bool()?;
    let signature = obj
        .get("signature")
        .and_then(|v| v.as_str())
        .unwrap_or_default()
        .to_string();
    let updated_at = obj
        .get("updated_at")
        .and_then(|v| v.as_str())
        .unwrap_or("2026-12-27T00:00:00Z")
        .to_string();
    Some(StudioPolicy {
        allow_personal_byo_key: allow,
        hub_url: hub_url.trim_end_matches('/').to_string(),
        updated_at,
        signature,
    })
}

fn build_pack_deps_lock_from_exports(exports_payload: &serde_json::Value) -> PackDepsLock {
    let mut lock = PackDepsLock {
        lock_version: 1,
        generated_at: "2026-12-27T00:00:00Z".to_string(),
        packs: BTreeMap::new(),
        exports: BTreeMap::new(),
    };

    let items: Vec<&serde_json::Value> = if let Some(arr) = exports_payload
        .get("exports")
        .and_then(|v| v.as_array())
    {
        arr.iter().collect()
    } else if let Some(arr) = exports_payload.get("items").and_then(|v| v.as_array()) {
        arr.iter().collect()
    } else if let Some(arr) = exports_payload.as_array() {
        arr.iter().collect()
    } else {
        vec![]
    };

    for item in items {
        let pack_id = item
            .get("pack_id")
            .and_then(|v| v.as_str())
            .unwrap_or_default()
            .to_string();
        let export_id = item
            .get("export_id")
            .or_else(|| item.get("id"))
            .and_then(|v| v.as_str())
            .unwrap_or_default()
            .to_string();
        if pack_id.is_empty() || export_id.is_empty() {
            continue;
        }
        let version = item
            .get("version")
            .and_then(|v| v.as_str())
            .unwrap_or_default()
            .to_string();
        let deps: Vec<String> = item
            .get("dependencies")
            .and_then(|v| v.as_array())
            .map(|arr| {
                arr.iter()
                    .filter_map(|v| v.as_str().map(String::from))
                    .collect()
            })
            .unwrap_or_default();

        let locked_export = LockedExport {
            pack_id: pack_id.clone(),
            export_id: export_id.clone(),
            version: version.clone(),
            name: item
                .get("name")
                .and_then(|v| v.as_str())
                .unwrap_or_default()
                .to_string(),
            description: item
                .get("description")
                .and_then(|v| v.as_str())
                .unwrap_or_default()
                .to_string(),
            input_schema: item.get("input_schema").cloned(),
            output_schema: item.get("output_schema").cloned(),
            required_permissions: item.get("required_permissions").cloned(),
            sample_response: item.get("sample_response").cloned(),
            dependencies: deps.clone(),
        };

        let entry = lock
            .packs
            .entry(pack_id.clone())
            .or_insert_with(|| LockedPack {
                pack_id: pack_id.clone(),
                version: version.clone(),
                dependencies: vec![],
                exports: BTreeMap::new(),
            });
        if entry.version.is_empty() && !version.is_empty() {
            entry.version = version;
        }
        for d in deps {
            if !entry.dependencies.contains(&d) {
                entry.dependencies.push(d);
            }
        }
        entry.exports.insert(export_id.clone(), locked_export.clone());
        lock.exports
            .insert(format!("{pack_id}::{export_id}"), locked_export);
    }

    lock
}

fn fetch_catalog_json(client: &Client, url: &str, token: &str) -> Result<serde_json::Value, String> {
    let mut req = client.get(url);
    if !token.trim().is_empty() {
        req = req.bearer_auth(token.trim());
    }
    let resp = req
        .send()
        .map_err(|e| format!("HTTP GET '{url}' failed: {e}"))?;
    let status = resp.status();
    let body = resp
        .text()
        .map_err(|e| format!("read response from '{url}': {e}"))?;
    if !status.is_success() {
        return Err(format!(
            "Hub catalog request '{url}' failed with HTTP {}: {}",
            status.as_u16(),
            body.trim()
        ));
    }
    serde_json::from_str(&body)
        .map_err(|e| format!("parse JSON from '{url}': {e}"))
}

/// Fetches `/control/v1/catalog/{connectors,exports,knowledge}` from Hub, writes `pack-deps.lock.yaml`
/// into `pack_dir`, and persists signed offline `studio_policy` (Review Focus #4).
pub fn sync_hub_catalog_core(
    hub_url: &str,
    token: &str,
    pack_dir: &Path,
    policy_cache_path: &Path,
    signing_key: &str,
) -> Result<HubCatalogSyncResult, String> {
    let base = hub_url.trim().trim_end_matches('/');
    if base.is_empty() {
        return Err("hub_url must not be empty".to_string());
    }

    let client = Client::builder()
        .timeout(Duration::from_secs(15))
        .build()
        .map_err(|e| format!("build HTTP client: {e}"))?;

    let connectors = fetch_catalog_json(
        &client,
        &format!("{base}/control/v1/catalog/connectors"),
        token,
    )?;
    let exports = fetch_catalog_json(
        &client,
        &format!("{base}/control/v1/catalog/exports"),
        token,
    )?;
    let knowledge_docs = fetch_catalog_json(
        &client,
        &format!("{base}/control/v1/catalog/knowledge"),
        token,
    )?;

    // Persist signed offline studio_policy from whichever catalog endpoint includes it
    if let Some(policy) = extract_studio_policy(&connectors, base)
        .or_else(|| extract_studio_policy(&exports, base))
        .or_else(|| extract_studio_policy(&knowledge_docs, base))
    {
        persist_studio_policy(policy_cache_path, &policy, signing_key)?;
    }

    // Write pack-deps.lock.yaml for offline cross-pack validation & cycle detection
    fs::create_dir_all(pack_dir)
        .map_err(|e| format!("create pack dir '{}': {e}", pack_dir.display()))?;
    let lock = build_pack_deps_lock_from_exports(&exports);
    let lock_yaml = serde_yaml::to_string(&lock)
        .map_err(|e| format!("serialize pack-deps.lock.yaml: {e}"))?;
    let lockfile_path = pack_dir.join("pack-deps.lock.yaml");
    fs::write(&lockfile_path, lock_yaml)
        .map_err(|e| format!("write '{}': {e}", lockfile_path.display()))?;

    let effective_policy = verify_cached_studio_policy(policy_cache_path, signing_key);

    Ok(HubCatalogSyncResult {
        connectors,
        exports,
        knowledge_docs,
        studio_policy: effective_policy,
        lockfile_path: lockfile_path.to_string_lossy().to_string(),
        policy_cache_path: policy_cache_path.to_string_lossy().to_string(),
    })
}

/// Uploads a `.fdepack.tar.gz` bundle to `POST /control/v1/submissions` as `multipart/form-data`
/// authenticated with the FDE's `pack_submitter` token.
pub fn submit_pack_bundle_core(
    hub_url: &str,
    token: &str,
    archive_path: &Path,
    pack_id: &str,
    summary: &str,
    simulation_summary_json: Option<&str>,
) -> Result<HubSubmissionResult, String> {
    let base = hub_url.trim().trim_end_matches('/');
    if base.is_empty() {
        return Err("hub_url must not be empty".to_string());
    }
    if token.trim().is_empty() {
        return Err("pack_submitter token is required for Hub submission".to_string());
    }
    if !archive_path.is_file() {
        return Err(format!(
            "Pack archive does not exist: '{}'",
            archive_path.display()
        ));
    }

    let bytes = fs::read(archive_path)
        .map_err(|e| format!("read archive '{}': {e}", archive_path.display()))?;
    if bytes.len() > MAX_SUBMISSION_BYTES {
        return Err(format!(
            "Archive size ({} bytes) exceeds 20 MiB submission limit ({MAX_SUBMISSION_BYTES} bytes)",
            bytes.len()
        ));
    }

    let sha256_hex = hex::encode(Sha256::digest(&bytes));
    let file_name = archive_path
        .file_name()
        .and_then(|n| n.to_str())
        .unwrap_or("pack.fdepack.tar.gz")
        .to_string();

    let file_part = multipart::Part::bytes(bytes)
        .file_name(file_name)
        .mime_str("application/gzip")
        .map_err(|e| format!("multipart file part error: {e}"))?;

    let mut form = multipart::Form::new()
        .part("bundle", file_part)
        .text("pack_id", pack_id.trim().to_string())
        .text("sha256", sha256_hex.clone())
        .text("summary", summary.trim().to_string())
        .text("change_notes", summary.trim().to_string())
        .text("changelog", summary.trim().to_string());

    if let Some(sim) = simulation_summary_json
        .map(str::trim)
        .filter(|s| !s.is_empty())
    {
        form = form.text("simulation_summary", sim.to_string());
    }

    let url = format!("{base}/control/v1/submissions");
    let client = Client::builder()
        .timeout(Duration::from_secs(30))
        .build()
        .map_err(|e| format!("build HTTP client: {e}"))?;

    let resp = client
        .post(&url)
        .bearer_auth(token.trim())
        .multipart(form)
        .send()
        .map_err(|e| format!("POST '{url}' failed: {e}"))?;

    let status = resp.status();
    let body = resp
        .text()
        .map_err(|e| format!("read submission response: {e}"))?;
    if !status.is_success() {
        return Err(format!(
            "Hub submission failed (HTTP {}): {}",
            status.as_u16(),
            body.trim()
        ));
    }

    let raw_json: serde_json::Value = serde_json::from_str(&body)
        .unwrap_or_else(|_| serde_json::json!({ "body": body }));

    let id = raw_json
        .get("id")
        .or_else(|| raw_json.get("submission_id"))
        .and_then(|v| v.as_str())
        .unwrap_or_default()
        .to_string();
    let resp_pack_id = raw_json
        .get("pack_id")
        .and_then(|v| v.as_str())
        .unwrap_or(pack_id)
        .to_string();
    let resp_status = raw_json
        .get("status")
        .and_then(|v| v.as_str())
        .unwrap_or("pending_review")
        .to_string();
    let review_url = raw_json
        .get("review_url")
        .and_then(|v| v.as_str())
        .map(String::from)
        .unwrap_or_else(|| format!("{base}/admin/submissions/{id}"));
    let conflicts = raw_json
        .get("knowledge_conflicts")
        .and_then(|v| v.as_array())
        .cloned()
        .unwrap_or_default();

    Ok(HubSubmissionResult {
        id,
        pack_id: resp_pack_id,
        status: resp_status,
        sha256: raw_json
            .get("archive_sha256")
            .or_else(|| raw_json.get("sha256"))
            .and_then(|v| v.as_str())
            .map(String::from)
            .unwrap_or(sha256_hex),
        review_url,
        knowledge_conflicts: conflicts,
        raw: Some(raw_json),
    })
}

/// Tauri command: syncs Hub catalog (`connectors`, `exports`, `knowledge`), writes `pack-deps.lock.yaml`,
/// and caches signed offline `studio_policy`.
#[tauri::command]
pub fn sync_hub_catalog(
    hub_url: String,
    token: String,
    pack_dir: String,
    policy_cache_path: Option<String>,
) -> Result<HubCatalogSyncResult, String> {
    let cache = policy_cache_path
        .map(PathBuf::from)
        .unwrap_or_else(default_policy_cache_path);
    let key = default_policy_signing_key();
    sync_hub_catalog_core(&hub_url, &token, Path::new(&pack_dir), &cache, &key)
}

/// Tauri command: checks the locally persisted signed `studio_policy` without requiring network access.
#[tauri::command]
pub fn get_cached_studio_policy(
    policy_cache_path: Option<String>,
) -> Result<EffectiveStudioPolicy, String> {
    let cache = policy_cache_path
        .map(PathBuf::from)
        .unwrap_or_else(default_policy_cache_path);
    let key = default_policy_signing_key();
    Ok(verify_cached_studio_policy(&cache, &key))
}

/// Tauri command: submits a `.fdepack.tar.gz` bundle via `POST /control/v1/submissions`.
#[tauri::command]
pub fn submit_pack_bundle(
    hub_url: String,
    token: String,
    archive_path: String,
    pack_id: String,
    summary: String,
    simulation_summary_json: Option<String>,
) -> Result<HubSubmissionResult, String> {
    submit_pack_bundle_core(
        &hub_url,
        &token,
        Path::new(&archive_path),
        &pack_id,
        &summary,
        simulation_summary_json.as_deref(),
    )
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::io::{Read, Write};
    use std::net::TcpListener;
    use std::thread;

    fn temp_path(name: &str) -> PathBuf {
        let dir = std::env::temp_dir().join(format!(
            "fde-hubclient-{name}-{}-{}",
            std::process::id(),
            std::time::SystemTime::now()
                .duration_since(std::time::UNIX_EPOCH)
                .unwrap()
                .as_nanos()
        ));
        let _ = fs::remove_dir_all(&dir);
        fs::create_dir_all(&dir).unwrap();
        dir
    }

    #[test]
    fn offline_studio_policy_blocks_byo_key_and_detects_tampering_review_focus_4() {
        let dir = temp_path("policy");
        let cache_file = dir.join("studio-policy.json");
        let key = "test-enterprise-seal-key";

        // 1. Before any Hub sync, default allows personal BYO key
        let initial = verify_cached_studio_policy(&cache_file, key);
        assert!(initial.allow_personal_byo_key);
        assert!(!initial.enforced_offline);
        assert!(!initial.tampered);

        // 2. Hub pushes allow_personal_byo_key: false -> persisted with HMAC seal
        let hub_policy = StudioPolicy {
            allow_personal_byo_key: false,
            hub_url: "https://hub.corp.internal".to_string(),
            updated_at: "2026-12-27T12:00:00Z".to_string(),
            signature: "hub-sig-abc".to_string(),
        };
        persist_studio_policy(&cache_file, &hub_policy, key).unwrap();

        // 3. Offline verification keeps allow_personal_byo_key == false
        let offline = verify_cached_studio_policy(&cache_file, key);
        assert!(!offline.allow_personal_byo_key);
        assert!(offline.enforced_offline);
        assert!(!offline.tampered);

        // 4. Attempting to tamper with cached JSON on disk to flip false -> true MUST fail closed
        let tampered_raw = fs::read_to_string(&cache_file)
            .unwrap()
            .replace("\"allow_personal_byo_key\": false", "\"allow_personal_byo_key\": true");
        fs::write(&cache_file, tampered_raw).unwrap();

        let after_tamper = verify_cached_studio_policy(&cache_file, key);
        assert!(!after_tamper.allow_personal_byo_key);
        assert!(after_tamper.tampered);
        assert!(after_tamper.enforced_offline);

        let _ = fs::remove_dir_all(&dir);
    }

    #[test]
    fn sync_hub_catalog_writes_lockfile_and_persists_offline_policy() {
        let listener = TcpListener::bind("127.0.0.1:0").unwrap();
        let addr = listener.local_addr().unwrap();

        let server = thread::spawn(move || {
            for _ in 0..3 {
                let (mut stream, _) = listener.accept().unwrap();
                let mut buf = [0u8; 4096];
                let n = stream.read(&mut buf).unwrap_or(0);
                let req = String::from_utf8_lossy(&buf[..n]);
                let first_line = req.lines().next().unwrap_or("");
                let body = if first_line.contains("/control/v1/catalog/connectors") {
                    r#"{"connectors":[{"id":"mall-api","env":"dev"}],"studio_policy":{"allow_personal_byo_key":false,"signature":"hub-sig-1","updated_at":"2026-12-27T12:00:00Z"}}"#
                } else if first_line.contains("/control/v1/catalog/exports") {
                    r#"{"exports":[{"pack_id":"wms-core","export_id":"wms.avail_stock","version":"1.4.0","dependencies":["erp-core"]}]}"#
                } else {
                    r#"{"docs":[{"doc_id":"rule-refund-2026","revision":2}]}"#
                };
                let resp = format!(
                    "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{}",
                    body.len(),
                    body
                );
                let _ = stream.write_all(resp.as_bytes());
            }
        });

        let dir = temp_path("sync");
        let cache_file = dir.join("policy.cache.json");
        let res = sync_hub_catalog_core(
            &format!("http://{addr}"),
            "submitter-token-123",
            &dir,
            &cache_file,
            "unit-test-key",
        )
        .unwrap();

        server.join().unwrap();

        // Offline policy persisted and enforced
        assert!(!res.studio_policy.allow_personal_byo_key);
        assert!(res.studio_policy.enforced_offline);

        // pack-deps.lock.yaml written with wms-core::wms.avail_stock
        let lock_text = fs::read_to_string(dir.join("pack-deps.lock.yaml")).unwrap();
        assert!(lock_text.contains("wms-core"));
        assert!(lock_text.contains("wms.avail_stock"));

        // Verify offline policy stays blocked even after server is shut down
        let offline = verify_cached_studio_policy(&cache_file, "unit-test-key");
        assert!(!offline.allow_personal_byo_key);
        assert!(offline.enforced_offline);

        let _ = fs::remove_dir_all(&dir);
    }

    #[test]
    fn submit_pack_bundle_sends_multipart_with_submitter_bearer_token() {
        let listener = TcpListener::bind("127.0.0.1:0").unwrap();
        let addr = listener.local_addr().unwrap();

        let server = thread::spawn(move || {
            let (mut stream, _) = listener.accept().unwrap();
            let mut raw = Vec::new();
            let mut chunk = [0u8; 4096];
            let mut header_end: Option<usize> = None;
            let mut content_len: usize = 0;

            loop {
                let n = stream.read(&mut chunk).unwrap_or(0);
                if n == 0 {
                    break;
                }
                raw.extend_from_slice(&chunk[..n]);
                if header_end.is_none() {
                    if let Some(pos) = raw.windows(4).position(|w| w == b"\r\n\r\n") {
                        header_end = Some(pos + 4);
                        let headers = String::from_utf8_lossy(&raw[..pos]);
                        for line in headers.lines() {
                            if let Some((k, v)) = line.split_once(':') {
                                if k.trim().eq_ignore_ascii_case("content-length") {
                                    content_len = v.trim().parse::<usize>().unwrap_or(0);
                                }
                            }
                        }
                    }
                }
                if let Some(end) = header_end {
                    if raw.len() >= end + content_len {
                        break;
                    }
                }
            }

            let req = String::from_utf8_lossy(&raw).to_string();
            assert!(req.contains("POST /control/v1/submissions HTTP/1.1"));
            assert!(
                req.contains("authorization: Bearer fde-submitter-pat")
                    || req.contains("Authorization: Bearer fde-submitter-pat")
            );
            assert!(req.contains("multipart/form-data"));
            assert!(req.contains("fake-tar-gz-bytes"));

            let body = r#"{"id":"sub-001","pack_id":"mall-refund","status":"pending_review","review_url":"http://hub/admin/submissions/sub-001"}"#;
            let resp = format!(
                "HTTP/1.1 201 Created\r\nContent-Type: application/json\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{}",
                body.len(),
                body
            );
            let _ = stream.write_all(resp.as_bytes());
            let _ = stream.flush();
        });

        let dir = temp_path("submit");
        let archive = dir.join("mall-refund.fdepack.tar.gz");
        fs::write(&archive, b"fake-tar-gz-bytes").unwrap();

        let res = submit_pack_bundle_core(
            &format!("http://{addr}"),
            "fde-submitter-pat",
            &archive,
            "mall-refund",
            "Add refund balance guardrail",
            Some(r#"{"passed":4,"failed":0}"#),
        )
        .unwrap();

        server.join().unwrap();
        assert_eq!(res.id, "sub-001");
        assert_eq!(res.status, "pending_review");
        assert!(!res.sha256.is_empty());

        let _ = fs::remove_dir_all(&dir);
    }
}
