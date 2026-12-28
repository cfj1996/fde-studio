use std::collections::{HashMap, VecDeque};
use std::io::{BufRead, BufReader, Write};
use std::path::Path;
use std::process::{Command, Stdio};
use std::sync::{mpsc, Arc, Mutex};
use std::thread;
use std::time::Duration;

use super::mcp::McpDiscoveryDetails;
use super::types::McpProbeRequest;

pub fn split_command_line(raw: &str) -> Vec<String> {
    let mut tokens = Vec::new();
    let mut current = String::new();
    let mut in_single = false;
    let mut in_double = false;
    let mut chars = raw.chars().peekable();

    while let Some(ch) = chars.next() {
        if in_single {
            if ch == '\'' {
                in_single = false;
            } else {
                current.push(ch);
            }
        } else if in_double {
            if ch == '"' {
                in_double = false;
            } else if ch == '\\' {
                if let Some(next) = chars.next() {
                    current.push(next);
                }
            } else {
                current.push(ch);
            }
        } else {
            match ch {
                '\'' => in_single = true,
                '"' => in_double = true,
                '\\' => {
                    if let Some(next) = chars.next() {
                        current.push(next);
                    }
                }
                c if c.is_whitespace() => {
                    if !current.is_empty() {
                        tokens.push(std::mem::take(&mut current));
                    }
                }
                other => current.push(other),
            }
        }
    }
    if !current.is_empty() {
        tokens.push(current);
    }
    tokens
}

pub fn normalize_cli_arg(arg: &str) -> String {
    let trimmed = arg.trim();
    if let Some(rest) = trimmed
        .strip_prefix("——")
        .or_else(|| trimmed.strip_prefix("––"))
        .or_else(|| trimmed.strip_prefix('—'))
        .or_else(|| trimmed.strip_prefix('–'))
    {
        format!("--{rest}")
    } else {
        trimmed.to_string()
    }
}

pub fn resolve_stdio_command_and_args(
    raw_command: &str,
    raw_args: &[String],
) -> Result<(String, Vec<String>), String> {
    let trimmed = raw_command.trim();
    if trimmed.is_empty() {
        return Err("MCP stdio transport requires 'command'".to_string());
    }
    let (bin, args_vec) = if raw_args.is_empty() && trimmed.chars().any(char::is_whitespace) {
        let mut parts = split_command_line(trimmed);
        if parts.is_empty() {
            return Err("MCP stdio transport requires 'command'".to_string());
        }
        let b = parts.remove(0);
        (b, parts)
    } else {
        (trimmed.to_string(), raw_args.to_vec())
    };
    let normalized_args = args_vec.iter().map(|a| normalize_cli_arg(a)).collect();
    Ok((bin, normalized_args))
}

pub(crate) fn default_stdio_timeout_secs(binary: &str, explicit: Option<u64>) -> u64 {
    if let Some(s) = explicit {
        return s.clamp(3, 180);
    }
    let base = Path::new(binary)
        .file_name()
        .and_then(|n| n.to_str())
        .unwrap_or(binary)
        .to_ascii_lowercase();
    if matches!(
        base.as_str(),
        "npx" | "uvx" | "pnpx" | "bunx" | "npm" | "pnpm"
    ) {
        45
    } else {
        15
    }
}

fn build_enriched_path(custom_env: &HashMap<String, String>) -> String {
    let existing = custom_env
        .get("PATH")
        .cloned()
        .or_else(|| std::env::var("PATH").ok())
        .unwrap_or_default();
    let sep = if cfg!(windows) { ';' } else { ':' };
    let mut entries: Vec<String> = existing
        .split(sep)
        .map(str::trim)
        .filter(|s| !s.is_empty())
        .map(String::from)
        .collect();

    let mut extra = Vec::new();
    if let Ok(home) = std::env::var("HOME") {
        let h = home.trim_end_matches('/');
        if !h.is_empty() {
            extra.push(format!("{h}/.volta/bin"));
            extra.push(format!("{h}/.cargo/bin"));
            extra.push(format!("{h}/.local/bin"));
        }
    }
    extra.push("/opt/homebrew/bin".to_string());
    extra.push("/usr/local/bin".to_string());

    for dir in extra {
        if !entries.iter().any(|e| e == &dir) {
            entries.push(dir);
        }
    }
    entries.join(&sep.to_string())
}

fn format_stdio_failure(
    base_msg: &str,
    exit_status: Option<std::process::ExitStatus>,
    stderr_lines: &Arc<Mutex<VecDeque<String>>>,
) -> String {
    let mut parts = vec![base_msg.to_string()];
    if let Some(st) = exit_status {
        parts.push(format!("(exit: {st})"));
    }
    if let Ok(buf) = stderr_lines.lock() {
        if !buf.is_empty() {
            let tail: Vec<&str> = buf.iter().map(String::as_str).collect();
            parts.push(format!("stderr:\n{}", tail.join("\n")));
        }
    }
    parts.join(" ")
}

pub(crate) fn discover_mcp_stdio(req: &McpProbeRequest) -> Result<McpDiscoveryDetails, String> {
    let raw_cmd = req
        .command
        .as_deref()
        .ok_or_else(|| "MCP stdio transport requires 'command'".to_string())?;
    let (binary, args) = resolve_stdio_command_and_args(raw_cmd, &req.args)?;
    let timeout_secs = default_stdio_timeout_secs(&binary, req.timeout_secs);
    let enriched_path = build_enriched_path(&req.env);

    let mut cmd = Command::new(&binary);
    cmd.args(&args)
        .envs(&req.env)
        .env("PATH", enriched_path)
        .stdin(Stdio::piped())
        .stdout(Stdio::piped())
        .stderr(Stdio::piped());

    let mut child = cmd
        .spawn()
        .map_err(|e| format!("failed to spawn stdio MCP command '{binary}': {e}"))?;

    let mut stdin = child
        .stdin
        .take()
        .ok_or_else(|| "failed to capture stdio MCP stdin".to_string())?;
    let stdout = child
        .stdout
        .take()
        .ok_or_else(|| "failed to capture stdio MCP stdout".to_string())?;
    let stderr = child.stderr.take();

    let stderr_tail: Arc<Mutex<VecDeque<String>>> =
        Arc::new(Mutex::new(VecDeque::with_capacity(20)));
    if let Some(err_pipe) = stderr {
        let tail_ref = Arc::clone(&stderr_tail);
        thread::spawn(move || {
            let reader = BufReader::new(err_pipe);
            for line in reader.lines().map_while(Result::ok) {
                let trimmed = line.trim_end().to_string();
                if trimmed.is_empty() {
                    continue;
                }
                if let Ok(mut buf) = tail_ref.lock() {
                    if buf.len() >= 20 {
                        buf.pop_front();
                    }
                    buf.push_back(trimmed);
                }
            }
        });
    }

    let (tx, rx) = mpsc::channel::<String>();
    thread::spawn(move || {
        let reader = BufReader::new(stdout);
        for line in reader.lines().map_while(Result::ok) {
            if tx.send(line).is_err() {
                break;
            }
        }
    });

    let rpc_init = serde_json::json!({
        "jsonrpc": "2.0",
        "id": 1,
        "method": "initialize",
        "params": {
            "protocolVersion": "2025-03-26",
            "capabilities": {},
            "clientInfo": { "name": "fde-studio", "version": "0.1.0" }
        }
    });
    if let Err(e) = writeln!(stdin, "{rpc_init}").and_then(|_| stdin.flush()) {
        drop(stdin);
        let _ = child.kill();
        let status = child.wait().ok();
        return Err(format_stdio_failure(
            &format!("failed to write MCP initialize to '{binary}': {e}"),
            status,
            &stderr_tail,
        ));
    }

    let deadline = std::time::Instant::now() + Duration::from_secs(timeout_secs);
    let mut server_name: Option<String> = None;
    let mut initialized = false;
    let mut tools: Option<Vec<serde_json::Value>> = None;
    let mut resources: Option<Vec<serde_json::Value>> = None;
    let mut rpc_error: Option<String> = None;

    loop {
        let now = std::time::Instant::now();
        if now >= deadline {
            break;
        }
        let rem = deadline.saturating_duration_since(now);
        let wait_for = if tools.is_some() {
            rem.min(Duration::from_millis(300))
        } else {
            rem
        };

        match rx.recv_timeout(wait_for) {
            Ok(line) => {
                let trimmed = line.trim();
                if trimmed.is_empty() || !trimmed.starts_with('{') {
                    continue;
                }
                let Ok(val) = serde_json::from_str::<serde_json::Value>(trimmed) else {
                    continue;
                };
                match val.get("id").and_then(|v| v.as_i64()) {
                    Some(1) => {
                        if let Some(err) = val.get("error") {
                            rpc_error = Some(format!("MCP stdio initialize error: {err}"));
                            break;
                        }
                        server_name = val
                            .get("result")
                            .and_then(|r| r.get("serverInfo"))
                            .and_then(|s| s.get("name"))
                            .and_then(|v| v.as_str())
                            .map(String::from);

                        if !initialized {
                            initialized = true;
                            let rpc_notif = serde_json::json!({
                                "jsonrpc": "2.0",
                                "method": "notifications/initialized"
                            });
                            let rpc_tools = serde_json::json!({
                                "jsonrpc": "2.0",
                                "id": 2,
                                "method": "tools/list",
                                "params": {}
                            });
                            let rpc_resources = serde_json::json!({
                                "jsonrpc": "2.0",
                                "id": 3,
                                "method": "resources/list",
                                "params": {}
                            });
                            let _ = writeln!(stdin, "{rpc_notif}");
                            let _ = writeln!(stdin, "{rpc_tools}");
                            let _ = writeln!(stdin, "{rpc_resources}");
                            let _ = stdin.flush();
                        }
                    }
                    Some(2) => {
                        if let Some(err) = val.get("error") {
                            rpc_error = Some(format!("MCP stdio tools/list error: {err}"));
                            break;
                        }
                        tools = Some(
                            val.get("result")
                                .and_then(|r| r.get("tools"))
                                .and_then(|v| v.as_array())
                                .cloned()
                                .unwrap_or_default(),
                        );
                        if resources.is_some() {
                            break;
                        }
                    }
                    Some(3) => {
                        resources = Some(
                            val.get("result")
                                .and_then(|r| r.get("resources"))
                                .and_then(|v| v.as_array())
                                .cloned()
                                .unwrap_or_default(),
                        );
                        if tools.is_some() {
                            break;
                        }
                    }
                    _ => {}
                }
            }
            Err(mpsc::RecvTimeoutError::Timeout) | Err(mpsc::RecvTimeoutError::Disconnected) => {
                break
            }
        }
    }

    let early_status = child.try_wait().ok().flatten();
    drop(stdin);
    let final_status = if early_status.is_some() {
        early_status
    } else {
        let _ = child.kill();
        child.wait().ok()
    };

    if tools.is_none() || rpc_error.is_some() {
        thread::sleep(Duration::from_millis(25));
    }
    if let Some(err) = rpc_error {
        return Err(format_stdio_failure(&err, final_status, &stderr_tail));
    }

    let Some(tools_list) = tools else {
        let stage = if !initialized {
            "initialize"
        } else {
            "tools/list"
        };
        let reason = if early_status.is_some() {
            format!("MCP stdio command '{binary}' exited early before responding to {stage}")
        } else {
            format!(
                "MCP stdio command '{binary}' timed out after {timeout_secs}s before responding to {stage}"
            )
        };
        return Err(format_stdio_failure(&reason, final_status, &stderr_tail));
    };

    Ok(McpDiscoveryDetails {
        server_name,
        tools: tools_list,
        resources: resources.unwrap_or_default(),
    })
}
