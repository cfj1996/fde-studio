use serde::Serialize;

const DEFAULT_AUTH_CENTER_URL: &str = "http://localhost:4001";
const DEFAULT_APPROVAL_CENTER_URL: &str = "http://localhost:4003";
const DEFAULT_STUDIO_API_URL: &str = "http://localhost:4004";

#[derive(Debug, Clone, PartialEq, Eq, Serialize)]
pub struct RuntimeConfig {
    pub auth_center_url: String,
    pub approval_center_url: String,
    pub studio_api_url: String,
    pub platform: String,
}

fn read_env_or_default<F>(key: &str, default: &str, lookup: &F) -> String
where
    F: Fn(&str) -> Option<String>,
{
    lookup(key)
        .map(|value| value.trim().to_string())
        .filter(|value| !value.is_empty())
        .unwrap_or_else(|| default.to_string())
}

fn resolve_runtime_config<F>(lookup: F) -> RuntimeConfig
where
    F: Fn(&str) -> Option<String>,
{
    RuntimeConfig {
        auth_center_url: read_env_or_default("AUTH_CENTER_URL", DEFAULT_AUTH_CENTER_URL, &lookup),
        approval_center_url: read_env_or_default(
            "APPROVAL_CENTER_URL",
            DEFAULT_APPROVAL_CENTER_URL,
            &lookup,
        ),
        studio_api_url: read_env_or_default("STUDIO_API_URL", DEFAULT_STUDIO_API_URL, &lookup),
        platform: std::env::consts::OS.to_string(),
    }
}

#[tauri::command]
pub fn get_runtime_config() -> RuntimeConfig {
    resolve_runtime_config(|key| std::env::var(key).ok())
}

#[cfg_attr(mobile, tauri::mobile_entry_point)]
pub fn run() {
    tauri::Builder::default()
        .invoke_handler(tauri::generate_handler![get_runtime_config])
        .run(tauri::generate_context!())
        .expect("error while running FDE Studio desktop application");
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn get_runtime_config_returns_defaults_and_current_platform() {
        let config = resolve_runtime_config(|_| None);
        assert_eq!(config.auth_center_url, DEFAULT_AUTH_CENTER_URL);
        assert_eq!(config.approval_center_url, DEFAULT_APPROVAL_CENTER_URL);
        assert_eq!(config.studio_api_url, DEFAULT_STUDIO_API_URL);
        assert_eq!(config.platform, std::env::consts::OS);

        let live_config = get_runtime_config();
        assert_eq!(live_config.platform, std::env::consts::OS);
        assert!(!live_config.auth_center_url.is_empty());
        assert!(!live_config.approval_center_url.is_empty());
        assert!(!live_config.studio_api_url.is_empty());
    }

    #[test]
    fn resolve_runtime_config_respects_env_overrides() {
        let config = resolve_runtime_config(|key| match key {
            "AUTH_CENTER_URL" => Some("https://auth.internal.example".to_string()),
            "APPROVAL_CENTER_URL" => Some("https://approval.internal.example".to_string()),
            "STUDIO_API_URL" => Some("  ".to_string()),
            _ => None,
        });

        assert_eq!(config.auth_center_url, "https://auth.internal.example");
        assert_eq!(
            config.approval_center_url,
            "https://approval.internal.example"
        );
        assert_eq!(config.studio_api_url, DEFAULT_STUDIO_API_URL);
        assert_eq!(config.platform, std::env::consts::OS);
    }
}
