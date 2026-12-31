use serde::{Deserialize, Serialize};
use serde_json::{Map, Value};
use std::fs;
use std::path::{Path, PathBuf};

const STATE_FILE_NAME: &str = "studio-state.json";

/// Non-secret Studio desktop metadata persisted in the OS AppData directory
/// (replacing browser WebView localStorage for portability and multi-window sync).
#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct StudioAppState {
    #[serde(default)]
    pub projects: Vec<Value>,
    #[serde(default)]
    pub environments: Map<String, Value>,
    #[serde(default)]
    pub mcp_servers: Map<String, Value>,
}

const FORBIDDEN_SECRET_KEYS: &[&str] = &[
    "token",
    "accesstoken",
    "access_token",
    "refreshtoken",
    "refresh_token",
    "password",
    "secret",
    "clientsecret",
    "client_secret",
    "apikey",
    "api_key",
    "authorization",
];

fn is_forbidden_secret_key(key: &str) -> bool {
    let lower = key.trim().to_ascii_lowercase();
    FORBIDDEN_SECRET_KEYS.iter().any(|bad| lower == *bad)
}

fn sanitize_value(v: &Value) -> Value {
    match v {
        Value::Object(map) => {
            let mut clean = Map::with_capacity(map.len());
            for (k, val) in map {
                if is_forbidden_secret_key(k) {
                    continue;
                }
                clean.insert(k.clone(), sanitize_value(val));
            }
            Value::Object(clean)
        }
        Value::Array(items) => Value::Array(items.iter().map(sanitize_value).collect()),
        other => other.clone(),
    }
}

pub fn sanitize_state(state: &StudioAppState) -> StudioAppState {
    let projects = state.projects.iter().map(sanitize_value).collect();
    let environments = state
        .environments
        .iter()
        .map(|(k, v)| (k.clone(), sanitize_value(v)))
        .collect();
    let mcp_servers = state
        .mcp_servers
        .iter()
        .map(|(k, v)| (k.clone(), sanitize_value(v)))
        .collect();
    StudioAppState {
        projects,
        environments,
        mcp_servers,
    }
}

pub fn resolve_app_data_dir() -> Result<PathBuf, String> {
    if let Ok(custom) = std::env::var("FDE_STUDIO_APP_DATA_DIR") {
        let trimmed = custom.trim();
        if !trimmed.is_empty() {
            return Ok(PathBuf::from(trimmed));
        }
    }
    #[cfg(target_os = "windows")]
    {
        if let Ok(appdata) = std::env::var("APPDATA") {
            let trimmed = appdata.trim();
            if !trimmed.is_empty() {
                return Ok(PathBuf::from(trimmed).join("fde-studio"));
            }
        }
    }
    #[cfg(target_os = "macos")]
    {
        if let Ok(home) = std::env::var("HOME") {
            let trimmed = home.trim();
            if !trimmed.is_empty() {
                return Ok(PathBuf::from(trimmed)
                    .join("Library")
                    .join("Application Support")
                    .join("fde-studio"));
            }
        }
    }
    if let Ok(xdg) = std::env::var("XDG_CONFIG_HOME") {
        let trimmed = xdg.trim();
        if !trimmed.is_empty() {
            return Ok(PathBuf::from(trimmed).join("fde-studio"));
        }
    }
    if let Ok(home) = std::env::var("HOME") {
        let trimmed = home.trim();
        if !trimmed.is_empty() {
            return Ok(PathBuf::from(trimmed).join(".config").join("fde-studio"));
        }
    }
    Err("unable to resolve OS application data directory for FDE Studio".to_string())
}

pub fn load_state_from_dir(dir: &Path) -> Result<StudioAppState, String> {
    let target = dir.join(STATE_FILE_NAME);
    if !target.exists() {
        return Ok(StudioAppState::default());
    }
    let raw = fs::read_to_string(&target)
        .map_err(|e| format!("failed to read '{}': {e}", target.display()))?;
    if raw.trim().is_empty() {
        return Ok(StudioAppState::default());
    }
    let parsed: StudioAppState = serde_json::from_str(&raw)
        .map_err(|e| format!("failed to parse '{}': {e}", target.display()))?;
    Ok(sanitize_state(&parsed))
}

pub fn save_state_to_dir(dir: &Path, state: &StudioAppState) -> Result<StudioAppState, String> {
    fs::create_dir_all(dir)
        .map_err(|e| format!("failed to create app data dir '{}': {e}", dir.display()))?;
    let clean = sanitize_state(state);
    let payload = serde_json::to_string_pretty(&clean)
        .map_err(|e| format!("failed to serialize studio app state: {e}"))?;

    let target = dir.join(STATE_FILE_NAME);
    let tmp = dir.join(format!("{STATE_FILE_NAME}.tmp.{}", std::process::id()));
    fs::write(&tmp, payload.as_bytes())
        .map_err(|e| format!("failed to write temp state '{}': {e}", tmp.display()))?;

    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        let _ = fs::set_permissions(&tmp, fs::Permissions::from_mode(0o600));
    }

    fs::rename(&tmp, &target)
        .map_err(|e| format!("failed to atomically replace '{}': {e}", target.display()))?;
    Ok(clean)
}

#[tauri::command]
pub fn studio_load_app_state() -> Result<StudioAppState, String> {
    let dir = resolve_app_data_dir()?;
    load_state_from_dir(&dir)
}

#[tauri::command]
pub fn studio_save_app_state(state: StudioAppState) -> Result<StudioAppState, String> {
    let dir = resolve_app_data_dir()?;
    save_state_to_dir(&dir, &state)
}

#[cfg(test)]
mod tests {
    use super::*;
    use serde_json::json;

    #[test]
    fn round_trips_app_state_and_strips_secret_keys() {
        let dir = std::env::temp_dir().join(format!(
            "fde_studio_app_state_test_{}",
            std::process::id()
        ));
        let _ = fs::remove_dir_all(&dir);

        // Missing file returns empty default cleanly
        let empty = load_state_from_dir(&dir).expect("empty default load");
        assert!(empty.projects.is_empty());

        let mut env_map = Map::new();
        env_map.insert(
            "/tmp/kp-mall".to_string(),
            json!({
                "activeEnvId": "env_local",
                "environments": [{
                    "id": "env_local",
                    "name": "本地环境",
                    "baseUrl": "http://127.0.0.1:8088",
                    "token": "LEAKED_SHOULD_BE_STRIPPED",
                    "access_token": "ALSO_STRIPPED"
                }]
            }),
        );
        let mut mcp_map = Map::new();
        mcp_map.insert(
            "/tmp/kp-mall".to_string(),
            json!([{ "id": "mcp-1", "name": "ERP MCP", "apiKey": "STRIP_ME" }]),
        );

        let input = StudioAppState {
            projects: vec![json!({ "packDir": "/tmp/kp-mall", "name": "KP Mall", "password": "NO" })],
            environments: env_map,
            mcp_servers: mcp_map,
        };

        let saved = save_state_to_dir(&dir, &input).expect("save app state");
        let reloaded = load_state_from_dir(&dir).expect("reload app state");
        assert_eq!(saved, reloaded);

        let raw = fs::read_to_string(dir.join(STATE_FILE_NAME)).expect("read raw state file");
        assert!(!raw.contains("LEAKED_SHOULD_BE_STRIPPED"));
        assert!(!raw.contains("ALSO_STRIPPED"));
        assert!(!raw.contains("STRIP_ME"));
        assert!(raw.contains("/tmp/kp-mall"));
        assert!(raw.contains("ERP MCP"));

        let _ = fs::remove_dir_all(&dir);
    }
}
