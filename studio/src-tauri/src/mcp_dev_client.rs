use reqwest::blocking::Client;
use serde::{Deserialize, Serialize};
use std::collections::HashMap;
use std::io::{BufRead, BufReader, Write};
use std::process::{Command, Stdio};
use std::time::Duration;

/// Strictly allowlisted read-only MCP methods for dev-time AI Copilot context discovery (Spec §7.1).
pub const ALLOWED_READONLY_MCP_METHODS: [&str; 3] =
    ["tools/list", "resources/list", "resources/read"];

#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct McpDevQueryRequest {
    /// Transport mode: "stdio" or "http" (Streamable HTTP)
    pub transport: String,
    /// Strictly allowlisted read-only MCP method: "tools/list" | "resources/list" | "resources/read"
    pub method: String,
    #[serde(default)]
    pub params: Option<serde_json::Value>,
    /// For stdio transport: local executable name/path
    #[serde(default)]
    pub command: Option<String>,
    /// For stdio transport: command arguments
    #[serde(default)]
    pub args: Vec<String>,
    /// For stdio transport: optional environment variables
    #[serde(default)]
    pub env: HashMap<String, String>,
    /// For Streamable HTTP transport: target MCP endpoint URL
    #[serde(default)]
    pub url: Option<String>,
    /// For Streamable HTTP transport: optional HTTP headers
    #[serde(default)]
    pub headers: HashMap<String, String>,
    /// Request timeout in milliseconds (default 10000ms)
    #[serde(default)]
    pub timeout_ms: Option<u64>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct McpDevQueryResponse {
    pub ok: bool,
    pub transport: String,
    pub method: String,
    pub result: serde_json::Value,
    #[serde(default)]
    pub error: Option<String>,
}

/// Validates that the requested MCP method is strictly within the dev-time read-only allowlist.
pub fn validate_readonly_mcp_method(method: &str) -> Result<&'static str, String> {
    let trimmed = method.trim();
    for allowed in ALLOWED_READONLY_MCP_METHODS {
        if trimmed == allowed {
            return Ok(allowed);
        }
    }
    Err(format!(
        "MCP dev client is strictly read-only; method '{}' is forbidden. Allowed methods: {}",
        trimmed,
        ALLOWED_READONLY_MCP_METHODS.join(", ")
    ))
}

fn parse_jsonrpc_envelope(raw: &str) -> Result<serde_json::Value, String> {
    let trimmed = raw.trim();
    // Handle Streamable HTTP SSE frames (`data: {...}`)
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
        .map_err(|e| format!("invalid MCP JSON-RPC response: {e}"))?;

    if let Some(err_obj) = parsed.get("error") {
        return Err(format!("MCP server returned JSON-RPC error: {err_obj}"));
    }
    Ok(parsed.get("result").cloned().unwrap_or(parsed))
}

fn query_mcp_stdio(req: &McpDevQueryRequest, method: &str) -> Result<McpDevQueryResponse, String> {
    let cmd = req
        .command
        .as_deref()
        .map(str::trim)
        .filter(|s| !s.is_empty())
        .ok_or_else(|| "stdio MCP transport requires 'command'".to_string())?;

    let mut child = Command::new(cmd)
        .args(&req.args)
        .envs(&req.env)
        .stdin(Stdio::piped())
        .stdout(Stdio::piped())
        .stderr(Stdio::piped())
        .spawn()
        .map_err(|e| format!("failed to spawn stdio MCP server '{cmd}': {e}"))?;

    let rpc_init = serde_json::json!({
        "jsonrpc": "2.0",
        "id": 1,
        "method": "initialize",
        "params": {
            "protocolVersion": "2025-03-26",
            "capabilities": {},
            "clientInfo": { "name": "fde-studio-dev", "version": "0.1.0" }
        }
    });
    let rpc_query = serde_json::json!({
        "jsonrpc": "2.0",
        "id": 2,
        "method": method,
        "params": req.params.clone().unwrap_or_else(|| serde_json::json!({}))
    });

    if let Some(mut stdin) = child.stdin.take() {
        let _ = writeln!(stdin, "{}", rpc_init);
        let _ = writeln!(stdin, "{}", rpc_query);
        let _ = stdin.flush();
    }

    let stdout = child
        .stdout
        .take()
        .ok_or_else(|| "failed to capture stdio MCP stdout".to_string())?;
    let reader = BufReader::new(stdout);

    let mut target_result: Option<serde_json::Value> = None;
    for line in reader.lines() {
        let line = match line {
            Ok(l) => l,
            Err(_) => break,
        };
        let trimmed = line.trim();
        if trimmed.is_empty() {
            continue;
        }
        if let Ok(val) = serde_json::from_str::<serde_json::Value>(trimmed) {
            if val.get("id").and_then(|v| v.as_i64()) == Some(2) {
                if let Some(err_obj) = val.get("error") {
                    let _ = child.kill();
                    let _ = child.wait();
                    return Err(format!("MCP stdio error: {err_obj}"));
                }
                target_result = Some(val.get("result").cloned().unwrap_or(val));
                break;
            }
        }
    }

    let _ = child.kill();
    let _ = child.wait();

    let result = target_result
        .ok_or_else(|| format!("stdio MCP server '{cmd}' closed without responding to '{method}'"))?;

    Ok(McpDevQueryResponse {
        ok: true,
        transport: "stdio".to_string(),
        method: method.to_string(),
        result,
        error: None,
    })
}

fn query_mcp_http(req: &McpDevQueryRequest, method: &str) -> Result<McpDevQueryResponse, String> {
    let url = req
        .url
        .as_deref()
        .map(str::trim)
        .filter(|s| !s.is_empty())
        .ok_or_else(|| "Streamable HTTP MCP transport requires 'url'".to_string())?;

    let timeout = Duration::from_millis(req.timeout_ms.unwrap_or(10_000).clamp(500, 30_000));
    let client = Client::builder()
        .timeout(timeout)
        .build()
        .map_err(|e| format!("build HTTP client: {e}"))?;

    let body = serde_json::json!({
        "jsonrpc": "2.0",
        "id": 1,
        "method": method,
        "params": req.params.clone().unwrap_or_else(|| serde_json::json!({}))
    });

    let mut http_req = client
        .post(url)
        .header("Accept", "application/json, text/event-stream")
        .header("Content-Type", "application/json")
        .json(&body);

    for (k, v) in &req.headers {
        http_req = http_req.header(k, v);
    }

    let resp = http_req
        .send()
        .map_err(|e| format!("Streamable HTTP MCP POST '{url}' failed: {e}"))?;
    let status = resp.status();
    let raw_text = resp
        .text()
        .map_err(|e| format!("read Streamable HTTP MCP response: {e}"))?;
    if !status.is_success() {
        return Err(format!(
            "Streamable HTTP MCP server returned HTTP {}: {}",
            status.as_u16(),
            raw_text.trim()
        ));
    }

    let result = parse_jsonrpc_envelope(&raw_text)?;
    Ok(McpDevQueryResponse {
        ok: true,
        transport: "http".to_string(),
        method: method.to_string(),
        result,
        error: None,
    })
}

/// Executes a strictly read-only dev-time MCP query over `stdio` or Streamable HTTP.
pub fn mcp_dev_query_core(req: &McpDevQueryRequest) -> Result<McpDevQueryResponse, String> {
    let method = validate_readonly_mcp_method(&req.method)?;
    match req.transport.trim().to_ascii_lowercase().as_str() {
        "stdio" => query_mcp_stdio(req, method),
        "http" | "streamable_http" | "streamable-http" => query_mcp_http(req, method),
        other => Err(format!(
            "Unsupported MCP transport '{other}'. Allowed values: 'stdio' or 'http'."
        )),
    }
}

/// Tauri command: read-only dev-time MCP client (`tools/list`, `resources/list`, `resources/read`).
#[tauri::command]
pub fn mcp_dev_query(request: McpDevQueryRequest) -> Result<McpDevQueryResponse, String> {
    mcp_dev_query_core(&request)
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::io::{Read, Write};
    use std::net::TcpListener;
    use std::thread;

    #[test]
    fn rejects_non_readonly_mcp_methods() {
        assert!(validate_readonly_mcp_method("tools/list").is_ok());
        assert!(validate_readonly_mcp_method("resources/list").is_ok());
        assert!(validate_readonly_mcp_method("resources/read").is_ok());

        let err = validate_readonly_mcp_method("tools/call").unwrap_err();
        assert!(err.contains("strictly read-only"));
    }

    #[test]
    fn queries_streamable_http_mcp_server_json_and_sse() {
        let listener = TcpListener::bind("127.0.0.1:0").unwrap();
        let addr = listener.local_addr().unwrap();

        let server = thread::spawn(move || {
            let (mut stream, _) = listener.accept().unwrap();
            let mut buf = [0u8; 4096];
            let _ = stream.read(&mut buf);
            let sse = "event: message\ndata: {\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{\"tools\":[{\"name\":\"knowledge.search_rules\"}]}}\n\n";
            let resp = format!(
                "HTTP/1.1 200 OK\r\nContent-Type: text/event-stream\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{}",
                sse.len(),
                sse
            );
            let _ = stream.write_all(resp.as_bytes());
        });

        let res = mcp_dev_query_core(&McpDevQueryRequest {
            transport: "http".to_string(),
            method: "tools/list".to_string(),
            params: None,
            command: None,
            args: vec![],
            env: HashMap::new(),
            url: Some(format!("http://{addr}/mcp")),
            headers: HashMap::new(),
            timeout_ms: Some(5000),
        })
        .unwrap();

        server.join().unwrap();
        assert!(res.ok);
        assert_eq!(res.result["tools"][0]["name"], "knowledge.search_rules");
    }

    #[test]
    fn queries_stdio_mcp_server() {
        // Cross-platform Node JSON-RPC echo responder for id=2
        let res = mcp_dev_query_core(&McpDevQueryRequest {
            transport: "stdio".to_string(),
            method: "resources/list".to_string(),
            params: None,
            command: Some("node".to_string()),
            args: vec![
                "-e".to_string(),
                r#"const rl=require('readline').createInterface({input:process.stdin});rl.on('line',l=>{if(l.includes('"id":2')){process.stdout.write('{"jsonrpc":"2.0","id":2,"result":{"resources":[{"uri":"fde-kb://rule-refund-2026"}]}}\n');process.exit(0);}});"#.to_string(),
            ],
            env: HashMap::new(),
            url: None,
            headers: HashMap::new(),
            timeout_ms: Some(5000),
        })
        .unwrap();

        assert!(res.ok);
        assert_eq!(res.transport, "stdio");
        assert_eq!(
            res.result["resources"][0]["uri"],
            "fde-kb://rule-refund-2026"
        );
    }
}
