//! Local Staging Auth Profile (stored ONLY in gitignored `.fde-local.json`)
//! and direct SSOT `capabilities/*.yaml` load/save with `locked_fields` & field-level edge sync.

use serde::{Deserialize, Serialize};
use std::fs;
use std::path::Path;

use crate::git_ops::{
    read_local_overrides_core, write_local_overrides_core, LocalLlmSettings, LocalStagingMeta,
};
use crate::llm::LlmConnectionConfig;
use crate::map_db::{
    compute_capability_spec_hash, load_capability_yaml, mutate::sanitize_domain_filename,
    validate_capability_ir, CapabilityIR, DepHypergraphEdge, MapDb,
};

use super::types::{CapabilityYamlDocument, EscalationReasonView, StagingAuthProfile};

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct LocalLlmSettingsView {
    pub mode: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub base_url: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub model: Option<String>,
    pub thinking_level: String,
    pub has_api_key: bool,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub api_key_masked: Option<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct LocalLlmSettingsUpdate {
    pub mode: String,
    #[serde(default)]
    pub base_url: Option<String>,
    #[serde(default)]
    pub api_key: Option<String>,
    #[serde(default)]
    pub clear_api_key: bool,
    #[serde(default)]
    pub model: Option<String>,
    #[serde(default)]
    pub thinking_level: Option<String>,
}

fn mask_secret_key(raw: &str) -> String {
    let chars: Vec<char> = raw.trim().chars().collect();
    if chars.len() <= 8 {
        "***".to_string()
    } else {
        let head: String = chars[..4].iter().collect();
        let tail: String = chars[chars.len() - 4..].iter().collect();
        format!("{head}***{tail}")
    }
}

fn to_llm_settings_view(s: &LocalLlmSettings) -> LocalLlmSettingsView {
    let key_opt = s.api_key.as_deref().map(str::trim).filter(|k| !k.is_empty());
    LocalLlmSettingsView {
        mode: if s.mode.trim().is_empty() {
            "deterministic_only".to_string()
        } else {
            s.mode.clone()
        },
        base_url: s.base_url.clone(),
        model: s.model.clone(),
        thinking_level: if s.thinking_level.trim().is_empty() {
            "medium".to_string()
        } else {
            s.thinking_level.clone()
        },
        has_api_key: key_opt.is_some(),
        api_key_masked: key_opt.map(mask_secret_key),
    }
}

pub fn llm_settings_get_core(pack_dir: &Path) -> Result<LocalLlmSettingsView, String> {
    let ov = read_local_overrides_core(pack_dir)?;
    let settings = ov.llm_settings.unwrap_or_default();
    Ok(to_llm_settings_view(&settings))
}

pub fn llm_settings_set_core(
    pack_dir: &Path,
    update: &LocalLlmSettingsUpdate,
) -> Result<LocalLlmSettingsView, String> {
    let mode = update.mode.trim().to_ascii_lowercase();
    if !matches!(
        mode.as_str(),
        "deterministic_only" | "hub_gateway" | "openai_compatible" | "ollama_local"
    ) {
        return Err(format!("INVALID_LLM_MODE: unsupported mode '{}'", update.mode));
    }
    let mut ov = read_local_overrides_core(pack_dir)?;
    let prev = ov.llm_settings.clone().unwrap_or_default();
    let next_key = if update.clear_api_key {
        None
    } else if let Some(k) = update.api_key.as_deref().map(str::trim).filter(|s| !s.is_empty()) {
        Some(k.to_string())
    } else {
        prev.api_key
    };
    let next = LocalLlmSettings {
        mode,
        base_url: update
            .base_url
            .as_deref()
            .map(str::trim)
            .filter(|s| !s.is_empty())
            .map(String::from),
        api_key: next_key,
        model: update
            .model
            .as_deref()
            .map(str::trim)
            .filter(|s| !s.is_empty())
            .map(String::from),
        thinking_level: update
            .thinking_level
            .as_deref()
            .map(str::trim)
            .filter(|s| !s.is_empty())
            .unwrap_or("medium")
            .to_string(),
    };
    ov.llm_settings = Some(next.clone());
    write_local_overrides_core(pack_dir, &ov)?;
    Ok(to_llm_settings_view(&next))
}

/// Resolves an effective `LlmConnectionConfig` from explicit request override or `.fde-local.json`.
pub fn resolve_effective_llm_config(
    pack_dir: &Path,
    explicit: Option<&LlmConnectionConfig>,
) -> LlmConnectionConfig {
    if let Some(cfg) = explicit {
        if !cfg.mode.trim().is_empty() && cfg.mode != "deterministic_only" {
            return cfg.clone();
        }
    }
    if let Ok(ov) = read_local_overrides_core(pack_dir) {
        if let Some(s) = ov.llm_settings {
            return LlmConnectionConfig {
                mode: s.mode.clone(),
                hub_url: if s.mode == "hub_gateway" { s.base_url.clone() } else { None },
                access_token: if s.mode == "hub_gateway" { s.api_key.clone() } else { None },
                base_url: s.base_url.clone(),
                api_key: s.api_key.clone(),
                model: s.model.clone(),
                ollama_url: if s.mode == "ollama_local" {
                    s.base_url.clone().or_else(|| Some("http://127.0.0.1:11434".into()))
                } else {
                    None
                },
                ollama_model: if s.mode == "ollama_local" { s.model } else { None },
                thinking_level: s.thinking_level,
            };
        }
    }
    LlmConnectionConfig::default()
}

pub fn staging_auth_get_profile_core(pack_dir: &Path) -> Result<StagingAuthProfile, String> {
    let ov = read_local_overrides_core(pack_dir)?;
    let meta = ov.staging_meta.unwrap_or_default();
    Ok(StagingAuthProfile {
        env: if meta.env.trim().is_empty() {
            "staging".to_string()
        } else {
            meta.env
        },
        actor: meta.actor,
        role: meta.role,
        tenant_id: meta.tenant_id,
        allowed_test_hosts: meta.allowed_test_hosts,
        connector_urls: ov.connector_urls,
        connector_headers: ov.connector_headers,
    })
}

pub fn staging_auth_set_profile_core(
    pack_dir: &Path,
    profile: &StagingAuthProfile,
) -> Result<StagingAuthProfile, String> {
    let env_norm = profile.env.trim().to_ascii_lowercase();
    if !matches!(env_norm.as_str(), "dev" | "staging") {
        return Err(format!(
            "PROD_ENV_FORBIDDEN: staging auth profile env must be dev or staging, got '{}'",
            profile.env
        ));
    }
    let mut ov = read_local_overrides_core(pack_dir)?;
    ov.connector_urls = profile.connector_urls.clone();
    ov.connector_headers = profile.connector_headers.clone();
    ov.staging_meta = Some(LocalStagingMeta {
        env: env_norm.clone(),
        actor: profile.actor.clone(),
        role: profile.role.clone(),
        tenant_id: profile.tenant_id.clone(),
        allowed_test_hosts: profile.allowed_test_hosts.clone(),
    });
    write_local_overrides_core(pack_dir, &ov)?;
    staging_auth_get_profile_core(pack_dir)
}

pub fn detect_capability_escalation_reasons(cap: &CapabilityIR) -> Vec<EscalationReasonView> {
    let mut reasons = Vec::new();
    let save_count = cap
        .operation_dependencies
        .iter()
        .filter(|d| d.role == "save")
        .count();
    if save_count >= 2 {
        reasons.push(EscalationReasonView {
            code: "MULTI_WRITE_ORCHESTRATION".to_string(),
            message: format!(
                "Capability coordinates {save_count} write operations (>=2); escalate to managed_mcp"
            ),
            op_id: None,
        });
    }
    let serialized = serde_json::to_string(cap).unwrap_or_default().to_ascii_lowercase();
    if serialized.contains("multipart") || serialized.contains("uploadexcel") {
        reasons.push(EscalationReasonView {
            code: "MULTIPART_OR_BINARY_STREAM".to_string(),
            message: "Multipart/binary upload stream detected; escalate to managed_mcp".to_string(),
            op_id: None,
        });
    }
    if serialized.contains("for_each") && serialized.contains("max_batch_size") {
        if let Some(steps) = cap
            .query_pipeline
            .as_ref()
            .and_then(|q| q.get("steps"))
            .and_then(|v| v.as_array())
        {
            for s in steps {
                let batch = s.get("max_batch_size").and_then(|v| v.as_u64()).unwrap_or(0);
                if batch > 50 {
                    reasons.push(EscalationReasonView {
                        code: "DEEP_OR_LARGE_FANOUT".to_string(),
                        message: format!(
                            "Step fanout max_batch_size={batch} exceeds cap 50; escalate to managed_mcp"
                        ),
                        op_id: s.get("op_id").and_then(|v| v.as_str()).map(String::from),
                    });
                }
            }
        }
    }
    if serialized.contains("custom_sign") || serialized.contains("hmac_sign") {
        reasons.push(EscalationReasonView {
            code: "CUSTOM_SIGNING_OR_ENCODING".to_string(),
            message: "Custom request signing/encoding detected; escalate to managed_mcp".to_string(),
            op_id: None,
        });
    }
    reasons
}

pub fn ir_load_capability_yaml_core(
    pack_dir: &Path,
    capability_id: &str,
) -> Result<CapabilityYamlDocument, String> {
    let fname = format!("{}.yaml", sanitize_domain_filename(capability_id));
    let full_path = pack_dir.join("capabilities").join(&fname);
    let yaml_text = fs::read_to_string(&full_path)
        .map_err(|e| format!("read capability yaml '{}': {e}", full_path.display()))?;
    let cap = load_capability_yaml(pack_dir, capability_id)?;
    let parsed = serde_json::to_value(&cap).unwrap_or_else(|_| serde_json::json!({}));
    let escalation_reasons = detect_capability_escalation_reasons(&cap);
    let side_effect_class = cap.side_effect_class.clone().unwrap_or_else(|| {
        if cap.action_kind == "mutation" {
            "mutation".to_string()
        } else {
            "read_only".to_string()
        }
    });
    Ok(CapabilityYamlDocument {
        capability_id: cap.id.clone(),
        yaml_path: format!("capabilities/{fname}"),
        yaml_text,
        spec_hash: if cap.spec_hash.is_empty() {
            compute_capability_spec_hash(&cap)
        } else {
            cap.spec_hash.clone()
        },
        parsed,
        locked_fields: cap.locked_fields,
        side_effect_class,
        post_read_only_confirmed: cap.post_read_only_confirmed,
        escalation_reasons,
    })
}

pub fn ir_save_capability_yaml_core(
    pack_dir: &Path,
    capability_id: &str,
    yaml_text: &str,
    locked_fields: Option<Vec<String>>,
) -> Result<CapabilityYamlDocument, String> {
    let mut cap: CapabilityIR =
        serde_yaml::from_str(yaml_text).map_err(|e| format!("INVALID_CAPABILITY_YAML: {e}"))?;
    if cap.id.trim().is_empty() {
        cap.id = capability_id.to_string();
    }
    if let Some(locks) = locked_fields {
        cap.locked_fields = locks;
    }
    validate_capability_ir(&cap)?;
    cap.spec_hash = compute_capability_spec_hash(&cap);

    let dir = pack_dir.join("capabilities");
    fs::create_dir_all(&dir).map_err(|e| format!("create capabilities dir: {e}"))?;
    let fname = format!("{}.yaml", sanitize_domain_filename(&cap.id));
    let full_path = dir.join(&fname);
    let out_yaml =
        serde_yaml::to_string(&cap).map_err(|e| format!("serialize capability yaml: {e}"))?;
    fs::write(&full_path, &out_yaml).map_err(|e| format!("write capability yaml: {e}"))?;

    // Sync SQLite hot index edges (capability_operations + dep_hypergraph + dep_field_edges)
    if let Ok(db) = MapDb::open_for_pack(pack_dir) {
        for dep in &cap.operation_dependencies {
            if let Ok(Some(op)) = db.get_operation_ir(&dep.op_id) {
                let _ = db.link_capability_operation(&cap.id, Some(&cap.object_id), &dep.op_id, &dep.role);
                let _ = db.upsert_dep_edge(&DepHypergraphEdge {
                    from_kind: "operation".to_string(),
                    from_id: op.op_id.clone(),
                    to_kind: "capability".to_string(),
                    to_id: cap.id.clone(),
                    relation: "depends_on".to_string(),
                    bound_hash: op.contract_hash,
                });
            }
        }
        let _ = crate::diff_engine::sync_capability_cel_field_edges(&db, &cap);
    }

    ir_load_capability_yaml_core(pack_dir, &cap.id)
}
