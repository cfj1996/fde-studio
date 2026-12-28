use reqwest::blocking::Client;
use std::time::Duration;

use crate::hub_client::{default_policy_cache_path, verify_cached_studio_policy};
use crate::ingestion::scrub_cloud_context;

use super::types::LlmConnectionConfig;

fn is_loopback_url(raw: &str) -> bool {
    let Ok(parsed) = url::Url::parse(raw.trim()) else {
        return false;
    };
    matches!(
        parsed.host_str().map(|s| s.to_ascii_lowercase()).as_deref(),
        Some("127.0.0.1") | Some("localhost") | Some("::1")
    )
}

/// Calls either the Enterprise Hub LLM thin proxy (`POST /control/v1/llm/chat` with `scene` +
/// `thinking_level`, never exposing vendor models or company `tgw_` keys) or local Ollama.
/// Always enforces `EffectiveStudioPolicy` offline locks and scrubs secrets before sending.
pub fn call_studio_llm(
    cfg: &LlmConnectionConfig,
    scene: &str,
    system_prompt: &str,
    user_prompt: &str,
) -> Result<String, String> {
    let mode = cfg.mode.trim().to_ascii_lowercase();
    if mode == "deterministic_only" || mode.is_empty() {
        return Err("LLM disabled (deterministic_only)".to_string());
    }

    // Physical policy check from signed cached Hub policy
    let policy_path = default_policy_cache_path();
    let policy_key = std::env::var("FDE_STUDIO_POLICY_KEY").unwrap_or_else(|_| {
        let user = std::env::var("USER")
            .or_else(|_| std::env::var("USERNAME"))
            .unwrap_or_else(|_| "fde-studio-local".to_string());
        format!("fde-studio-offline-policy-seal-v1::{user}")
    });
    let policy = verify_cached_studio_policy(&policy_path, &policy_key);
    if policy.enforced_offline && mode != "ollama_local" {
        return Err(
            "Enterprise StudioPolicy enforces offline mode: only local Ollama (127.0.0.1) is permitted."
                .to_string(),
        );
    }

    // Mandatory secret & internal-IP scrubbing before sending any prompt context
    let scrubbed_sys = scrub_cloud_context(system_prompt).text;
    let scrubbed_user = scrub_cloud_context(user_prompt).text;

    let client = Client::builder()
        .timeout(Duration::from_secs(90))
        .build()
        .map_err(|e| format!("build LLM http client: {e}"))?;

    match mode.as_str() {
        "hub_gateway" => {
            let hub_url = cfg
                .hub_url
                .as_deref()
                .map(str::trim)
                .filter(|s| !s.is_empty())
                .ok_or_else(|| "Hub URL is required for company LLM gateway".to_string())?;
            let token = cfg
                .access_token
                .as_deref()
                .map(str::trim)
                .filter(|s| !s.is_empty())
                .ok_or_else(|| "请先登录公司账号，再使用公司统一模型网关".to_string())?;
            let level = normalize_thinking_level(&cfg.thinking_level);
            let mut base = hub_url.trim_end_matches('/').to_string();
            if let Ok(parsed) = url::Url::parse(&base) {
                let is_loopback = matches!(parsed.host_str(), Some("127.0.0.1") | Some("localhost"));
                let has_custom_port = parsed.port().map(|p| p != 80 && p != 443).unwrap_or(false);
                if is_loopback && !has_custom_port && (parsed.path().is_empty() || parsed.path() == "/") {
                    base = format!("{}/hub/api", parsed.origin().ascii_serialization());
                }
            }
            let endpoint = if base.ends_with("/control/v1") {
                format!("{base}/llm/chat")
            } else {
                format!("{base}/control/v1/llm/chat")
            };

            let body = serde_json::json!({
                "scene": scene,
                "thinking_level": level,
                "messages": [
                    { "role": "system", "content": scrubbed_sys },
                    { "role": "user", "content": scrubbed_user }
                ],
                "temperature": 0.15,
                "response_format": { "type": "json_object" }
            });

            let resp = client
                .post(&endpoint)
                .header("Authorization", format!("Bearer {token}"))
                .header("Content-Type", "application/json")
                .json(&body)
                .send()
                .map_err(|e| format!("company LLM gateway request failed: {e}"))?;

            let status = resp.status();
            let raw_text = resp
                .text()
                .map_err(|e| format!("read company LLM gateway response: {e}"))?;
            if !status.is_success() {
                return Err(format!(
                    "company LLM gateway returned HTTP {}: {}",
                    status.as_u16(),
                    raw_text.chars().take(240).collect::<String>()
                ));
            }
            extract_chat_content(&raw_text)
        }
        "ollama_local" => {
            let ollama_url = cfg
                .ollama_url
                .as_deref()
                .map(str::trim)
                .filter(|s| !s.is_empty())
                .unwrap_or("http://127.0.0.1:11434");
            if !is_loopback_url(ollama_url) {
                return Err(format!(
                    "ollama_local only permits loopback endpoints (127.0.0.1/localhost), got '{ollama_url}'"
                ));
            }
            let model = cfg
                .ollama_model
                .as_deref()
                .map(str::trim)
                .filter(|s| !s.is_empty())
                .unwrap_or("qwen2.5-coder:7b");
            let endpoint = format!("{}/api/chat", ollama_url.trim_end_matches('/'));
            let body = serde_json::json!({
                "model": model,
                "stream": false,
                "format": "json",
                "messages": [
                    { "role": "system", "content": scrubbed_sys },
                    { "role": "user", "content": scrubbed_user }
                ]
            });
            let resp = client
                .post(&endpoint)
                .json(&body)
                .send()
                .map_err(|e| format!("local Ollama request failed: {e}"))?;
            let status = resp.status();
            let raw_text = resp
                .text()
                .map_err(|e| format!("read Ollama response: {e}"))?;
            if !status.is_success() {
                return Err(format!("Ollama returned HTTP {}: {raw_text}", status.as_u16()));
            }
            extract_chat_content(&raw_text)
        }
        other => Err(format!("unsupported LLM mode: '{other}'")),
    }
}

pub fn normalize_thinking_level(raw: &str) -> &'static str {
    match raw.trim().to_ascii_lowercase().as_str() {
        "low" => "low",
        "high" => "high",
        _ => "medium",
    }
}

pub fn extract_chat_content(raw_json: &str) -> Result<String, String> {
    let val: serde_json::Value =
        serde_json::from_str(raw_json).map_err(|e| format!("invalid LLM JSON response: {e}"))?;
    if let Some(content) = val
        .get("choices")
        .and_then(|c| c.get(0))
        .and_then(|c| c.get("message"))
        .and_then(|m| m.get("content"))
        .and_then(|s| s.as_str())
    {
        return Ok(content.to_string());
    }
    if let Some(content) = val
        .get("message")
        .and_then(|m| m.get("content"))
        .and_then(|s| s.as_str())
    {
        return Ok(content.to_string());
    }
    Err("LLM response missing choices[0].message.content".to_string())
}

/// Extracts a JSON object from either plain JSON text or markdown ```json fences.
pub fn parse_llm_json_value(text: &str) -> Result<serde_json::Value, String> {
    let trimmed = text.trim();
    if let Ok(v) = serde_json::from_str::<serde_json::Value>(trimmed) {
        return Ok(v);
    }
    if let Some(start) = trimmed.find('{') {
        if let Some(end) = trimmed.rfind('}') {
            if end > start {
                return serde_json::from_str::<serde_json::Value>(&trimmed[start..=end])
                    .map_err(|e| format!("parse extracted JSON: {e}"));
            }
        }
    }
    Err("LLM output did not contain valid JSON".to_string())
}
