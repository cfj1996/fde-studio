use super::mcp_stdio::default_stdio_timeout_secs;
use super::*;
use crate::hub_client::EffectiveStudioPolicy;
use crate::map_db::{now_rfc3339, MapDb};
use crate::workspace_store::{read_workspace_meta, write_workspace_meta, WorkspaceMetadata};
use rusqlite::params;
use std::collections::HashMap;
use std::fs;
use std::io::{Read, Write as IoWrite};
use std::net::TcpListener;
use std::path::PathBuf;
use std::sync::Arc;
use std::thread;
use std::time::{Instant, SystemTime, UNIX_EPOCH};

fn temp_dir(name: &str) -> PathBuf {
    let dir = std::env::temp_dir().join(format!(
        "fde-ingest-{name}-{}-{}",
        std::process::id(),
        SystemTime::now()
            .duration_since(UNIX_EPOCH)
            .unwrap()
            .as_nanos()
    ));
    let _ = fs::remove_dir_all(&dir);
    fs::create_dir_all(&dir).unwrap();
    dir
}

#[test]
fn openapi_strips_ssrf_hosts_and_extracts_relative_endpoints() {
    let dir = temp_dir("openapi");
    let spec_file = dir.join("mall-openapi.yaml");
    fs::write(
        &spec_file,
        r#"
openapi: 3.0.3
info:
  title: Mall API
  version: 1.0.0
servers:
  - url: http://169.254.169.254/latest/meta-data
  - url: https://internal.prod.corp:8443/v1
paths:
  /orders/{id}/refund:
    post:
      operationId: refundOrder
      summary: 发起订单退款
      tags: [orders]
      parameters:
        - name: id
          in: path
          required: true
  /inventory/stock:
    get:
      operationId: queryStock
      summary: 查询商品库存
      tags: [inventory]
"#,
    )
    .unwrap();

    let (src, _job_id, facts) = run_source_ingestion_sync(
        &dir,
        "openapi",
        "Mall OpenAPI",
        spec_file.to_str().unwrap(),
        &serde_json::json!({}),
        None,
    )
    .unwrap();

    assert_eq!(src.status, "ready");
    assert_eq!(facts.len(), 2);
    for f in &facts {
        let serialized = serde_json::to_string(&f.payload_json).unwrap();
        assert!(
            !serialized.contains("169.254.169.254") && !serialized.contains("internal.prod.corp"),
            "SSRF host must be stripped from payload: {serialized}"
        );
        assert!(f.payload_json["path"].as_str().unwrap().starts_with('/'));
    }

    let unmapped = source_list_unmapped_facts_core(&dir, None, None, 1, 20).unwrap();
    assert_eq!(unmapped.total, 2);

    let _ = fs::remove_dir_all(&dir);
}

#[test]
fn docs_extracts_markdown_headings_tables_and_pdf_pages() {
    let dir = temp_dir("docs");
    let md_file = dir.join("refund-rules.md");
    fs::write(
        &md_file,
        r#"# 退款合规规则

超过 7 天订单需主管审批。

## 金额阶梯表

| 金额范围 | 审批人 |
| --- | --- |
| <= 500 | 自动通过 |
| > 500 | 店长审批 |
"#,
    )
    .unwrap();

    let (_, _, md_facts) = run_source_ingestion_sync(
        &dir,
        "doc_file",
        "退款规则",
        md_file.to_str().unwrap(),
        &serde_json::json!({}),
        None,
    )
    .unwrap();
    assert!(md_facts.iter().any(|f| f.fact_type == "rule_chunk"));
    assert!(md_facts.iter().any(|f| f.fact_type == "table_dict"));

    let pdf_file = dir.join("sop.pdf");
    fs::write(
        &pdf_file,
        b"%PDF-1.4\n1 0 obj << /Type /Page >>\nstream\nBT (Refund limit 500 RMB requires manager approval) Tj ET\nendstream\nendobj\n%%EOF\n",
    )
    .unwrap();
    let (_, _, pdf_facts) = run_source_ingestion_sync(
        &dir,
        "doc_file",
        "SOP PDF",
        pdf_file.to_str().unwrap(),
        &serde_json::json!({}),
        None,
    )
    .unwrap();
    assert!(!pdf_facts.is_empty());
    assert!(pdf_facts[0]
        .anchor
        .as_deref()
        .unwrap_or("")
        .contains("page:1"));

    let _ = fs::remove_dir_all(&dir);
}

#[test]
fn image_blob_stores_content_addressed_and_job_control_transitions() {
    let dir = temp_dir("img-ctrl");
    let png_path = dir.join("flow.png");
    let mut png_bytes = vec![
        0x89, b'P', b'N', b'G', 0x0D, 0x0A, 0x1A, 0x0A, 0x00, 0x00, 0x00, 0x0D, b'I', b'H', b'D',
        b'R', 0x00, 0x00, 0x00, 0x10, 0x00, 0x00, 0x00, 0x10, 0x08, 0x02, 0x00, 0x00, 0x00,
    ];
    png_bytes.extend_from_slice(&[0u8; 16]);
    fs::write(&png_path, &png_bytes).unwrap();

    let (src, job_id, facts) = run_source_ingestion_sync(
        &dir,
        "image",
        "退款流程图",
        png_path.to_str().unwrap(),
        &serde_json::json!({}),
        None,
    )
    .unwrap();
    assert!(src.locator.starts_with("blob:"));
    let sha = src.locator.trim_start_matches("blob:");
    assert!(dir.join(".fde/blobs").join(sha).is_file());
    assert_eq!(facts.len(), 1);
    assert_eq!(facts[0].fact_type, "visual_flow");
    assert_eq!(facts[0].payload_json["width"], 16);

    let paused = source_control_job_core(&dir, &job_id, "pause").unwrap();
    assert_eq!(paused.status, "paused");
    let resumed = source_control_job_core(&dir, &job_id, "resume").unwrap();
    assert_eq!(resumed.status, "running");
    let cancelled = source_control_job_core(&dir, &job_id, "cancel").unwrap();
    assert_eq!(cancelled.status, "cancelled");

    let ctrl = Arc::new(JobControl::new());
    ctrl.cancel();
    assert!(ctrl.check_point().is_err());

    let _ = fs::remove_dir_all(&dir);
}

#[test]
fn cloud_secret_and_internal_ip_scrubbing_redacts_all_sensitive_tokens() {
    let raw = r#"
Authorization: Bearer eyJhbGciOiJIUzI1NiJ9.secret_payload_12345
api_key: sk-proj1234567890abcdef123456
dev_token = fdetok_abcdef1234567890
internal_url = http://192.168.10.42:8080/api and http://10.0.1.99/admin and 169.254.169.254
aws = AKIAIOSFODNN7EXAMPLE
-----BEGIN RSA PRIVATE KEY-----
MIIEowIBAAKCAQEAnFakeKeyData
-----END RSA PRIVATE KEY-----
"#;
    let scrubbed = scrub_cloud_context(raw);
    assert!(scrubbed.redaction_count >= 7);
    assert!(!scrubbed.text.contains("secret_payload_12345"));
    assert!(!scrubbed.text.contains("sk-proj1234567890abcdef123456"));
    assert!(!scrubbed.text.contains("fdetok_abcdef1234567890"));
    assert!(!scrubbed.text.contains("192.168.10.42"));
    assert!(!scrubbed.text.contains("10.0.1.99"));
    assert!(!scrubbed.text.contains("169.254.169.254"));
    assert!(!scrubbed.text.contains("AKIAIOSFODNN7EXAMPLE"));
    assert!(!scrubbed.text.contains("MIIEowIBAAKCAQEAnFakeKeyData"));

    let blocked_policy = EffectiveStudioPolicy {
        allow_personal_byo_key: false,
        enforced_offline: true,
        tampered: false,
        source: "hub_cached_signed".into(),
        hub_url: "https://hub.corp".into(),
        updated_at: "2026-12-28T00:00:00Z".into(),
        reason: "Disabled by enterprise admin".into(),
    };
    assert!(enforce_cloud_ai_policy(true, Some(&blocked_policy)).is_err());
    assert!(enforce_cloud_ai_policy(false, Some(&blocked_policy)).is_ok());
}

#[test]
fn inspect_local_paths_auto_detects_kinds_and_folder_extracts_code_openapi_and_docs() {
    let pack_dir = temp_dir("inspect-pack");
    let drop_dir = temp_dir("drop-project");

    fs::write(
        drop_dir.join("server.go"),
        "package main\nfunc main(){ mux.HandleFunc(\"/api/v1/orders/list\", h) }\n",
    )
    .unwrap();
    let openapi_path = drop_dir.join("api.yaml");
    fs::write(
        &openapi_path,
        "openapi: 3.0.3\ninfo:\n  title: Drop API\n  version: 1.0.0\npaths:\n  /orders/refund:\n    post:\n      summary: 发起退款\n",
    )
    .unwrap();
    let doc_path = drop_dir.join("rules.md");
    fs::write(&doc_path, "# 退款规则\n超过 500 元需主管审批。\n").unwrap();
    let img_path = drop_dir.join("flow.png");
    fs::write(&img_path, b"\x89PNG\r\n\x1a\n").unwrap();
    let misc_path = drop_dir.join("notes.xyz");
    fs::write(&misc_path, "plain notes").unwrap();

    let inspected = inspect_local_paths_core(&[
        drop_dir.to_string_lossy().to_string(),
        openapi_path.to_string_lossy().to_string(),
        doc_path.to_string_lossy().to_string(),
        img_path.to_string_lossy().to_string(),
        misc_path.to_string_lossy().to_string(),
    ])
    .unwrap();

    assert_eq!(inspected.items.len(), 5);
    assert!(inspected.items[0].is_dir);
    assert_eq!(inspected.items[0].detected_kind, "code_repo");
    assert!(inspected.items[0].summary.contains("5 个文件"));
    assert_eq!(inspected.items[1].detected_kind, "openapi");
    assert_eq!(inspected.items[2].detected_kind, "doc_file");
    assert_eq!(inspected.items[3].detected_kind, "image");
    assert_eq!(inspected.items[4].detected_kind, "doc_file");

    let (_, _, facts) = run_source_ingestion_sync(
        &pack_dir,
        "code_repo",
        "Dropped Project",
        drop_dir.to_str().unwrap(),
        &serde_json::json!({}),
        None,
    )
    .unwrap();
    assert!(facts.iter().any(|f| f.fact_id.starts_with("code:")));
    assert!(facts.iter().any(|f| f.fact_id.starts_with("openapi:")));
    assert!(facts.iter().any(|f| f.fact_id.starts_with("doc:")));

    let _ = fs::remove_dir_all(&pack_dir);
    let _ = fs::remove_dir_all(&drop_dir);
}

#[test]
fn remote_http_openapi_and_doc_ingestion_sends_auth_without_persisting_secrets() {
    let pack_dir = temp_dir("remote-http");
    write_workspace_meta(
        &pack_dir,
        &WorkspaceMetadata {
            schema_version: 1,
            project_id: "proj_rem".into(),
            tenant_id: "t1".into(),
            name: "Remote Test".into(),
            namespace: "rem".into(),
            description: None,
            sources: vec![],
            created_at: now_rfc3339(),
            updated_at: now_rfc3339(),
        },
    )
    .unwrap();

    let listener = TcpListener::bind("127.0.0.1:0").unwrap();
    let addr = listener.local_addr().unwrap();

    let server = thread::spawn(move || {
        for _ in 0..2 {
            let (mut stream, _) = listener.accept().unwrap();
            let mut buf = [0u8; 4096];
            let n = stream.read(&mut buf).unwrap_or(0);
            let req_text = String::from_utf8_lossy(&buf[..n]);
            assert!(
                req_text.contains("Authorization: Bearer top_secret_remote_token_123")
                    || req_text.contains("authorization: Bearer top_secret_remote_token_123")
            );
            let first = req_text.lines().next().unwrap_or("");
            let (ctype, body) = if first.contains("/openapi.yaml") {
                (
                    "application/yaml",
                    "openapi: 3.0.3\nservers:\n  - url: http://10.0.0.5/internal\npaths:\n  /payments/charge:\n    post:\n      summary: 发起扣款\n",
                )
            } else {
                (
                    "text/markdown",
                    "# 远程风控规则\n单笔超过 10000 元需人工复核。\n",
                )
            };
            let resp = format!(
                "HTTP/1.1 200 OK\r\nContent-Type: {ctype}\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{body}",
                body.len()
            );
            let _ = stream.write_all(resp.as_bytes());
        }
    });

    let opts = serde_json::json!({
        "bearerToken": "top_secret_remote_token_123",
        "headers": { "X-Env": "staging" }
    });

    let (src_api, _, api_facts) = run_source_ingestion_sync(
        &pack_dir,
        "openapi",
        "Remote OpenAPI",
        &format!("http://{addr}/openapi.yaml"),
        &opts,
        None,
    )
    .unwrap();
    assert_eq!(api_facts.len(), 1);
    assert!(!serde_json::to_string(&api_facts[0].payload_json)
        .unwrap()
        .contains("10.0.0.5"));

    let (src_doc, _, doc_facts) = run_source_ingestion_sync(
        &pack_dir,
        "doc_file",
        "Remote Rules",
        &format!("http://{addr}/rules.md"),
        &opts,
        None,
    )
    .unwrap();
    assert_eq!(doc_facts.len(), 1);
    assert_eq!(doc_facts[0].fact_type, "rule_chunk");
    server.join().unwrap();

    let ws_raw = fs::read_to_string(pack_dir.join(".fde/workspace.json")).unwrap();
    assert!(!ws_raw.contains("top_secret_remote_token_123"));
    assert!(ws_raw.contains("/openapi.yaml"));

    let listed_before = source_list_core(&pack_dir).unwrap();
    assert_eq!(listed_before.sources.len(), 2);

    let rm_res = source_remove_core(&pack_dir, &src_api.source_id).unwrap();
    assert!(rm_res.removed);
    let listed_after = source_list_core(&pack_dir).unwrap();
    assert_eq!(listed_after.sources.len(), 1);
    assert_eq!(listed_after.sources[0].source_id, src_doc.source_id);

    let db = MapDb::open_for_pack(&pack_dir).unwrap();
    let remaining_api_facts: i64 = db
        .conn()
        .query_row(
            "SELECT COUNT(*) FROM source_facts WHERE source_id = ?1",
            params![src_api.source_id],
            |r| r.get(0),
        )
        .unwrap();
    assert_eq!(remaining_api_facts, 0);
    let remaining_doc_facts: i64 = db
        .conn()
        .query_row(
            "SELECT COUNT(*) FROM source_facts WHERE source_id = ?1",
            params![src_doc.source_id],
            |r| r.get(0),
        )
        .unwrap();
    assert_eq!(remaining_doc_facts, 1);

    let ws_after = read_workspace_meta(&pack_dir).unwrap().unwrap();
    assert_eq!(ws_after.sources.len(), 1);
    assert_eq!(ws_after.sources[0].source_id, src_doc.source_id);

    let _ = fs::remove_dir_all(&pack_dir);
}

#[test]
fn mcp_probe_http_and_stdio_and_ingest_tools_and_resources() {
    let pack_dir = temp_dir("mcp-probe");
    let listener = TcpListener::bind("127.0.0.1:0").unwrap();
    let addr = listener.local_addr().unwrap();

    let server = thread::spawn(move || {
        for _ in 0..6 {
            let Ok((mut stream, _)) = listener.accept() else {
                break;
            };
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
                if let Some(hend) = header_end {
                    if raw.len() >= hend + content_len {
                        break;
                    }
                }
            }
            let req = String::from_utf8_lossy(&raw);
            let body = if req.contains("\"initialize\"") {
                r#"{"jsonrpc":"2.0","id":1,"result":{"serverInfo":{"name":"ERP-MCP"}}}"#
            } else if req.contains("\"tools/list\"") {
                r#"{"jsonrpc":"2.0","id":2,"result":{"tools":[{"name":"orders.query","description":"Query orders"},{"name":"orders.refund","description":"Refund order"}]}}"#
            } else {
                r#"{"jsonrpc":"2.0","id":3,"result":{"resources":[{"uri":"mcp://erp/refund-policy","name":"Refund Policy"}]}}"#
            };
            let resp = format!(
                "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{body}",
                body.len()
            );
            let _ = stream.write_all(resp.as_bytes());
        }
    });

    let endpoint = format!("http://{addr}/mcp");
    let probe_http = probe_mcp_core(&McpProbeRequest {
        transport: "http".into(),
        endpoint: Some(endpoint.clone()),
        command: None,
        args: vec![],
        headers: HashMap::new(),
        bearer_token: Some("mcp_tok_123".into()),
        env: HashMap::new(),
        timeout_secs: None,
    });
    assert!(probe_http.ok, "http probe error: {:?}", probe_http.error);
    assert_eq!(probe_http.server_name.as_deref(), Some("ERP-MCP"));
    assert_eq!(probe_http.tools_count, 2);
    assert_eq!(probe_http.resources_count, 1);

    let (_, _, mcp_facts) = run_source_ingestion_sync(
        &pack_dir,
        "mcp_dev",
        "ERP MCP",
        &endpoint,
        &serde_json::json!({ "transport": "http", "endpoint": endpoint }),
        None,
    )
    .unwrap();
    assert_eq!(mcp_facts.len(), 3);
    assert_eq!(
        mcp_facts.iter().filter(|f| f.fact_type == "mcp_tool").count(),
        2
    );
    assert_eq!(
        mcp_facts
            .iter()
            .filter(|f| f.fact_type == "mcp_resource")
            .count(),
        1
    );
    server.join().unwrap();

    let mut custom_env = HashMap::new();
    custom_env.insert("YAPI_TEST_TOKEN".to_string(), "tok_env_ok".to_string());
    let probe_stdio = probe_mcp_core(&McpProbeRequest {
        transport: "stdio".into(),
        endpoint: None,
        command: Some("sh".into()),
        args: vec![
            "-c".into(),
            r#"seen_init=0
seen_notif=0
while IFS= read -r line; do
  case "$line" in
    *'"method":"initialize"'*)
      seen_init=1
      printf 'non-json npx banner line\n'
      printf '{"jsonrpc":"2.0","id":1,"result":{"serverInfo":{"name":"LocalStdioMCP"}}}\n'
      ;;
    *'"method":"notifications/initialized"'*)
      seen_notif=1
      ;;
    *'"method":"tools/list"'*)
      if [ "$seen_init" = "1" ] && [ "$seen_notif" = "1" ] && [ "$YAPI_TEST_TOKEN" = "tok_env_ok" ]; then
        printf '{"jsonrpc":"2.0","id":2,"result":{"tools":[{"name":"wms.stock","description":"Check stock"}]}}\n'
      fi
      ;;
    *'"method":"resources/list"'*)
      printf '{"jsonrpc":"2.0","id":3,"result":{"resources":[]}}\n'
      ;;
  esac
done"#
                .into(),
        ],
        headers: HashMap::new(),
        bearer_token: None,
        env: custom_env,
        timeout_secs: Some(5),
    });
    assert!(probe_stdio.ok, "stdio probe error: {:?}", probe_stdio.error);
    assert_eq!(probe_stdio.server_name.as_deref(), Some("LocalStdioMCP"));
    assert_eq!(probe_stdio.tools_count, 1);
    assert_eq!(probe_stdio.tools[0].name, "wms.stock");

    let bad = probe_mcp_core(&McpProbeRequest {
        transport: "ftp".into(),
        endpoint: None,
        command: None,
        args: vec![],
        headers: HashMap::new(),
        bearer_token: None,
        env: HashMap::new(),
        timeout_secs: None,
    });
    assert!(!bad.ok);
    assert!(bad.error.is_some());

    let _ = fs::remove_dir_all(&pack_dir);
}

#[test]
fn mcp_stdio_splits_embedded_args_normalizes_unicode_dashes_and_surfaces_stderr() {
    let (bin, args) = resolve_stdio_command_and_args(
        "npx —yes –registry=https://npm.jubaozan.cn/ --package=@zan/yapi-cli@latest \"zan-yapi-cli\"",
        &[],
    )
    .unwrap();
    assert_eq!(bin, "npx");
    assert_eq!(
        args,
        vec![
            "--yes",
            "--registry=https://npm.jubaozan.cn/",
            "--package=@zan/yapi-cli@latest",
            "zan-yapi-cli"
        ]
    );
    assert_eq!(default_stdio_timeout_secs("npx", None), 45);
    assert_eq!(default_stdio_timeout_secs("/opt/homebrew/bin/uvx", None), 45);
    assert_eq!(default_stdio_timeout_secs("node", None), 15);
    assert_eq!(default_stdio_timeout_secs("npx", Some(30)), 30);

    let fail_res = probe_mcp_core(&McpProbeRequest {
        transport: "stdio".into(),
        endpoint: None,
        command: Some("sh".into()),
        args: vec![
            "-c".into(),
            "echo 'ERR! E404 @zan/yapi-cli not found in registry' >&2; exit 2".into(),
        ],
        headers: HashMap::new(),
        bearer_token: None,
        env: HashMap::new(),
        timeout_secs: Some(5),
    });
    assert!(!fail_res.ok);
    let err_msg = fail_res.error.unwrap_or_default();
    assert!(err_msg.contains("ERR! E404 @zan/yapi-cli not found in registry"));
    assert!(err_msg.contains("exited early") || err_msg.contains("exit:"));
}

#[test]
fn bench_10k_repo_incremental_scan_under_5s() {
    let pack_dir = temp_dir("10k-pack");
    let repo_dir = temp_dir("10k-repo");

    fs::write(repo_dir.join(".gitignore"), "node_modules/\nbuild/\n").unwrap();
    let nm = repo_dir.join("node_modules").join("ignored_pkg");
    fs::create_dir_all(&nm).unwrap();
    fs::write(nm.join("ignored.ts"), "app.get('/should/not/be/scanned', fn)").unwrap();

    for d in 0..100usize {
        let sub = repo_dir.join(format!("pkg_{d:02}"));
        fs::create_dir_all(&sub).unwrap();
        for f in 0..100usize {
            let idx = d * 100 + f;
            let content = if f == 0 {
                format!(
                    "package pkg_{d:02}\nfunc HandleOp{idx}() {{ mux.HandleFunc(\"/api/v1/d{d}/op{idx}\", h) }}\n"
                )
            } else {
                format!("package pkg_{d:02}\nconst Version{idx} = 1\n")
            };
            fs::write(sub.join(format!("file_{f:02}.go")), content).unwrap();
        }
    }

    let (_, _, facts_initial) = run_source_ingestion_sync(
        &pack_dir,
        "code_repo",
        "MonoRepo",
        repo_dir.to_str().unwrap(),
        &serde_json::json!({ "sourceId": "src_mono_10k" }),
        None,
    )
    .unwrap();
    assert_eq!(facts_initial.len(), 100);

    for i in 0..10usize {
        let target = repo_dir.join(format!("pkg_{i:02}")).join("file_01.go");
        fs::write(
            &target,
            format!(
                "package pkg_{i:02}\n// updated route\nfunc HandleNew{i}() {{ router.POST(\"/api/v2/d{i}/changed_{i}\", h) }}\n"
            ),
        )
        .unwrap();
    }

    let inc_start = Instant::now();
    let (_, _, facts_after) = run_source_ingestion_sync(
        &pack_dir,
        "code_repo",
        "MonoRepo",
        repo_dir.to_str().unwrap(),
        &serde_json::json!({ "sourceId": "src_mono_10k" }),
        None,
    )
    .unwrap();
    let inc_ms = inc_start.elapsed().as_secs_f64() * 1000.0;

    assert_eq!(facts_after.len(), 110);
    assert!(
        inc_ms < 5000.0,
        "10,000-file incremental scan (10 changes) took {inc_ms:.1}ms (target < 5000ms)"
    );
    eprintln!("[bench_10k_repo_incremental_scan] 10,000 files / 10 changed = {inc_ms:.1}ms");

    let _ = fs::remove_dir_all(&pack_dir);
    let _ = fs::remove_dir_all(&repo_dir);
}
