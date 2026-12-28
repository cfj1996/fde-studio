use reqwest::blocking::Client;
use sha2::{Digest, Sha256};
use std::collections::HashMap;
use std::time::Duration;

use super::mcp_stdio::discover_mcp_stdio;
use super::remote::is_http_url;
use super::runner::JobControl;
use super::types::{
    ExtractedFact, ExtractionContext, McpProbeRequest, McpProbeResult, McpProbeToolSummary,
    SourceExtractor,
};

#[derive(Debug, Clone)]
pub(crate) struct McpDiscoveryDetails {
    pub server_name: Option<String>,
    pub tools: Vec<serde_json::Value>,
    pub resources: Vec<serde_json::Value>,
}

fn parse_mcp_jsonrpc_body(raw: &str) -> Result<serde_json::Value, String> {
    let trimmed = raw.trim();
    let json_text = if trimmed.starts_with("event:") || trimmed.starts_with("data:") {
        let mut last_data = None;
        for line in trimmed.lines() {
            if let Some(rest) = line.strip_prefix("data:") {
                let candidate = rest.trim();
                if !candidate.is_empty() && candidate != "[DONE]" {
                    last_data = Some(candidate.to_string());
                }
            }
        }
        last_data.ok_or_else(|| "MCP SSE response contained no JSON-RPC data frame".to_string())?
    } else {
        trimmed.to_string()
    };

    let parsed: serde_json::Value = serde_json::from_str(&json_text)
        .map_err(|e| format!("Invalid MCP JSON-RPC response: {e}"))?;
    if let Some(err_obj) = parsed.get("error") {
        return Err(format!("MCP JSON-RPC error: {err_obj}"));
    }
    Ok(parsed.get("result").cloned().unwrap_or(parsed))
}

#[allow(clippy::too_many_arguments)]
fn post_mcp_http_rpc(
    client: &Client,
    endpoint: &str,
    headers: &HashMap<String, String>,
    bearer_token: Option<&str>,
    session_id: Option<&str>,
    id: u64,
    method: &str,
    params_val: serde_json::Value,
) -> Result<(serde_json::Value, Option<String>), String> {
    let body = serde_json::json!({
        "jsonrpc": "2.0",
        "id": id,
        "method": method,
        "params": params_val
    });

    let mut req = client
        .post(endpoint)
        .header("Accept", "application/json, text/event-stream")
        .header("Content-Type", "application/json")
        .json(&body);

    if let Some(tok) = bearer_token.map(str::trim).filter(|s| !s.is_empty()) {
        req = req.bearer_auth(tok);
    }
    if let Some(sid) = session_id {
        req = req.header("Mcp-Session-Id", sid);
    }
    for (k, v) in headers {
        if !k.trim().is_empty() {
            req = req.header(k.trim(), v);
        }
    }

    let resp = req
        .send()
        .map_err(|e| format!("MCP HTTP POST '{endpoint}' ({method}) failed: {e}"))?;
    let status = resp.status();
    let next_sid = resp
        .headers()
        .get("mcp-session-id")
        .and_then(|v| v.to_str().ok())
        .map(String::from);
    let raw = resp
        .text()
        .map_err(|e| format!("read MCP HTTP response ({method}): {e}"))?;
    if !status.is_success() {
        return Err(format!(
            "MCP HTTP '{method}' returned HTTP {}: {}",
            status.as_u16(),
            raw.chars().take(200).collect::<String>().trim()
        ));
    }
    let result = parse_mcp_jsonrpc_body(&raw)?;
    Ok((result, next_sid))
}

fn discover_mcp_http(req: &McpProbeRequest) -> Result<McpDiscoveryDetails, String> {
    let endpoint = req
        .endpoint
        .as_deref()
        .map(str::trim)
        .filter(|s| !s.is_empty())
        .ok_or_else(|| "MCP HTTP transport requires 'endpoint' URL".to_string())?;
    if !is_http_url(endpoint) {
        return Err(format!(
            "MCP HTTP endpoint must start with http:// or https://: '{endpoint}'"
        ));
    }

    let client = Client::builder()
        .timeout(Duration::from_secs(req.timeout_secs.unwrap_or(10).clamp(3, 60)))
        .build()
        .map_err(|e| format!("build HTTP client: {e}"))?;

    let init_params = serde_json::json!({
        "protocolVersion": "2025-03-26",
        "capabilities": {},
        "clientInfo": { "name": "fde-studio", "version": "0.1.0" }
    });

    let mut session_id: Option<String> = None;
    let mut server_name: Option<String> = None;
    if let Ok((init_res, sid)) = post_mcp_http_rpc(
        &client,
        endpoint,
        &req.headers,
        req.bearer_token.as_deref(),
        None,
        1,
        "initialize",
        init_params,
    ) {
        session_id = sid;
        server_name = init_res
            .get("serverInfo")
            .and_then(|s| s.get("name"))
            .and_then(|v| v.as_str())
            .map(String::from);
    }

    let (tools_res, sid2) = post_mcp_http_rpc(
        &client,
        endpoint,
        &req.headers,
        req.bearer_token.as_deref(),
        session_id.as_deref(),
        2,
        "tools/list",
        serde_json::json!({}),
    )?;
    if session_id.is_none() {
        session_id = sid2;
    }

    let tools = tools_res
        .get("tools")
        .and_then(|v| v.as_array())
        .cloned()
        .unwrap_or_default();

    let resources = post_mcp_http_rpc(
        &client,
        endpoint,
        &req.headers,
        req.bearer_token.as_deref(),
        session_id.as_deref(),
        3,
        "resources/list",
        serde_json::json!({}),
    )
    .ok()
    .and_then(|(val, _)| val.get("resources").and_then(|v| v.as_array()).cloned())
    .unwrap_or_default();

    Ok(McpDiscoveryDetails {
        server_name,
        tools,
        resources,
    })
}

pub(crate) fn discover_mcp_server(req: &McpProbeRequest) -> Result<McpDiscoveryDetails, String> {
    match req.transport.trim().to_ascii_lowercase().as_str() {
        "http" | "sse" | "streamable_http" | "streamable-http" => discover_mcp_http(req),
        "stdio" => discover_mcp_stdio(req),
        other => Err(format!(
            "Unsupported MCP transport '{other}': expected 'http' or 'stdio'"
        )),
    }
}

pub fn probe_mcp_core(req: &McpProbeRequest) -> McpProbeResult {
    match discover_mcp_server(req) {
        Ok(details) => {
            let tools_summary: Vec<McpProbeToolSummary> = details
                .tools
                .iter()
                .filter_map(|t| {
                    let name = t.get("name").and_then(|v| v.as_str())?.to_string();
                    let description = t
                        .get("description")
                        .and_then(|v| v.as_str())
                        .map(String::from);
                    Some(McpProbeToolSummary { name, description })
                })
                .collect();
            McpProbeResult {
                ok: true,
                server_name: details.server_name,
                tools_count: tools_summary.len(),
                resources_count: details.resources.len(),
                tools: tools_summary,
                error: None,
            }
        }
        Err(err) => McpProbeResult {
            ok: false,
            server_name: None,
            tools_count: 0,
            resources_count: 0,
            tools: vec![],
            error: Some(err),
        },
    }
}

pub(crate) struct McpDevExtractor;

impl SourceExtractor for McpDevExtractor {
    fn kind(&self) -> &'static str {
        "mcp_dev"
    }

    fn extract(
        &self,
        ctx: &ExtractionContext<'_>,
        control: &JobControl,
        on_progress: &mut dyn FnMut(usize, usize, &str),
    ) -> Result<Vec<ExtractedFact>, String> {
        control.check_point()?;

        let (tools_val, resources_val) =
            if let Some(arr) = ctx.options.get("tools").and_then(|v| v.as_array()) {
                let res_arr = ctx
                    .options
                    .get("resources")
                    .and_then(|v| v.as_array())
                    .cloned()
                    .unwrap_or_default();
                (arr.clone(), res_arr)
            } else {
                let transport = ctx
                    .options
                    .get("transport")
                    .and_then(|v| v.as_str())
                    .map(String::from)
                    .unwrap_or_else(|| {
                        if is_http_url(ctx.raw_locator) {
                            "http".to_string()
                        } else {
                            "stdio".to_string()
                        }
                    });
                let endpoint = ctx
                    .options
                    .get("endpoint")
                    .and_then(|v| v.as_str())
                    .map(String::from)
                    .or_else(|| {
                        if is_http_url(ctx.raw_locator) {
                            Some(ctx.raw_locator.to_string())
                        } else {
                            None
                        }
                    });
                let command = ctx
                    .options
                    .get("command")
                    .and_then(|v| v.as_str())
                    .map(String::from)
                    .or_else(|| {
                        if transport == "stdio" {
                            Some(ctx.raw_locator.trim_start_matches("stdio://").to_string())
                        } else {
                            None
                        }
                    });
                let args: Vec<String> = ctx
                    .options
                    .get("args")
                    .and_then(|v| v.as_array())
                    .map(|arr| {
                        arr.iter()
                            .filter_map(|v| v.as_str().map(String::from))
                            .collect()
                    })
                    .unwrap_or_default();
                let mut headers = HashMap::new();
                if let Some(hmap) = ctx.options.get("headers").and_then(|v| v.as_object()) {
                    for (k, v) in hmap {
                        if let Some(s) = v.as_str() {
                            headers.insert(k.clone(), s.to_string());
                        }
                    }
                }
                let bearer_token = ctx
                    .options
                    .get("bearerToken")
                    .and_then(|v| v.as_str())
                    .map(String::from);
                let mut env = HashMap::new();
                if let Some(emap) = ctx.options.get("env").and_then(|v| v.as_object()) {
                    for (k, v) in emap {
                        if let Some(s) = v.as_str() {
                            if !k.trim().is_empty() {
                                env.insert(k.trim().to_string(), s.to_string());
                            }
                        }
                    }
                }
                let timeout_secs = ctx.options.get("timeoutSecs").and_then(|v| v.as_u64());

                let discovered = discover_mcp_server(&McpProbeRequest {
                    transport,
                    endpoint,
                    command,
                    args,
                    headers,
                    bearer_token,
                    env,
                    timeout_secs,
                })?;
                (discovered.tools, discovered.resources)
            };

        let mut facts = Vec::new();
        let total = (tools_val.len() + resources_val.len()).max(1);
        let mut processed = 0usize;

        for tool in &tools_val {
            control.check_point()?;
            let tname = tool
                .get("name")
                .and_then(|v| v.as_str())
                .unwrap_or("unknown_tool");
            let desc = tool
                .get("description")
                .and_then(|v| v.as_str())
                .unwrap_or("");
            let canonical = serde_json::to_string(tool).unwrap_or_default();
            let digest = hex::encode(Sha256::digest(canonical.as_bytes()));
            facts.push(ExtractedFact {
                fact_id: format!("mcp:{}:tool:{tname}", ctx.source_id),
                fact_type: "mcp_tool".to_string(),
                title: tname.to_string(),
                anchor: Some(format!("mcp://{}#tool/{tname}", ctx.source_id)),
                digest,
                payload_json: tool.clone(),
                domain_hint: tname
                    .split(['.', '/', ':'])
                    .next()
                    .filter(|s| !s.is_empty())
                    .unwrap_or("mcp")
                    .to_ascii_lowercase(),
                body_for_fts: format!("{tname} {desc}"),
            });
            processed += 1;
            on_progress(processed, total, tname);
        }

        for res in &resources_val {
            control.check_point()?;
            let uri = res
                .get("uri")
                .and_then(|v| v.as_str())
                .unwrap_or("mcp://resource");
            let rname = res.get("name").and_then(|v| v.as_str()).unwrap_or(uri);
            let desc = res
                .get("description")
                .and_then(|v| v.as_str())
                .unwrap_or("");
            let canonical = serde_json::to_string(res).unwrap_or_default();
            let digest = hex::encode(Sha256::digest(canonical.as_bytes()));
            let uri_hash = &hex::encode(Sha256::digest(uri.as_bytes()))[..10];
            facts.push(ExtractedFact {
                fact_id: format!("mcp:{}:resource:{uri_hash}", ctx.source_id),
                fact_type: "mcp_resource".to_string(),
                title: rname.to_string(),
                anchor: Some(uri.to_string()),
                digest,
                payload_json: res.clone(),
                domain_hint: "mcp".to_string(),
                body_for_fts: format!("{rname} {uri} {desc}"),
            });
            processed += 1;
            on_progress(processed, total, rname);
        }

        Ok(facts)
    }
}
