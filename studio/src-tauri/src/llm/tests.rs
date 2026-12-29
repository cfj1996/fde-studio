use std::fs;
use std::io::{Read, Write};
use std::net::TcpListener;
use std::thread;
use std::time::{SystemTime, UNIX_EPOCH};

use crate::map_db::MapDb;
use crate::workspace_store::{write_workspace_meta, WorkspaceMetadata};

use super::apply_plan::{apply_map_plan_preview_core, create_manual_node_core};
use super::map_planner::plan_map_with_ai_core;
use super::types::{LlmConnectionConfig, MapPlanRequest};

fn make_temp_pack(prefix: &str) -> std::path::PathBuf {
    let ts = SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .unwrap_or_default()
        .as_nanos();
    let dir = std::env::temp_dir().join(format!("fde_llm_{prefix}_{ts}"));
    fs::create_dir_all(&dir).unwrap();
    write_workspace_meta(
        &dir,
        &WorkspaceMetadata {
            schema_version: 1,
            project_id: "p1".into(),
            tenant_id: "ten-1".into(),
            name: "Mall".into(),
            namespace: "mall".into(),
            description: None,
            sources: vec![],
            created_at: "2026-12-28T00:00:00Z".into(),
            updated_at: "2026-12-28T00:00:00Z".into(),
        },
    )
    .unwrap();
    dir
}

fn spawn_mock_hub_llm(response_json: String) -> (String, thread::JoinHandle<String>) {
    let listener = TcpListener::bind("127.0.0.1:0").unwrap();
    let addr = listener.local_addr().unwrap();
    let handle = thread::spawn(move || {
        let mut captured = String::new();
        if let Ok((mut stream, _)) = listener.accept() {
            let _ = stream.set_read_timeout(Some(std::time::Duration::from_secs(2)));
            let mut buf = [0u8; 4096];
            loop {
                match stream.read(&mut buf) {
                    Ok(0) => break,
                    Ok(n) => {
                        captured.push_str(&String::from_utf8_lossy(&buf[..n]));
                        if let Some(sep) = captured.find("\r\n\r\n") {
                            let headers = &captured[..sep];
                            let body_len = headers
                                .lines()
                                .find_map(|l| {
                                    let (k, v) = l.split_once(':')?;
                                    if k.eq_ignore_ascii_case("content-length") {
                                        v.trim().parse::<usize>().ok()
                                    } else {
                                        None
                                    }
                                })
                                .unwrap_or(0);
                            if captured.len() >= sep + 4 + body_len {
                                break;
                            }
                        }
                    }
                    Err(_) => break,
                }
            }
            let reply = format!(
                "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{}",
                response_json.len(),
                response_json
            );
            let _ = stream.write_all(reply.as_bytes());
        }
        captured
    });
    (format!("http://{addr}"), handle)
}

#[test]
fn ai_planner_calls_hub_proxy_enforces_fk_guard_and_creates_handoff_edges() {
    let pack = make_temp_pack("hub_plan");
    let db = MapDb::open_for_pack(&pack).unwrap();
    db.conn()
        .execute(
            "INSERT INTO sources(source_id,kind,name,locator,digest,status,fact_count,last_synced_at) VALUES ('s1','openapi','Mall API','api.yaml','d1','ready',2,'2026-12-28T00:00:00Z')",
            [],
        )
        .unwrap();
    db.conn()
        .execute_batch(
            r#"
            INSERT INTO source_facts(fact_id,source_id,fact_type,title,anchor,digest,payload_json,mapped_count,ignored) VALUES
              ('fact_get_order','s1','endpoint','查询订单','GET /orders/{id}','d1','{"method":"GET","path":"/orders/{id}","kind":"query"}',0,0),
              ('fact_refund','s1','endpoint','发起退款','POST /orders/{id}/refund','d2','{"method":"POST","path":"/orders/{id}/refund","kind":"mutation"}',0,0);
            "#,
        )
        .unwrap();
    drop(db);

    // Mock LLM returns 2 valid nodes + 1 hallucinated node referencing non-existent fact_id + 1 handoff edge
    let llm_content = serde_json::json!({
        "capabilities": [
            {
                "node_id": "mall.orders.detail",
                "domain_id": "dom.orders",
                "module_id": "mod.orders.core",
                "title": "查询订单详情",
                "fact_ids": ["fact_get_order"],
                "role": "query"
            },
            {
                "node_id": "mall.orders.refund",
                "domain_id": "dom.orders",
                "module_id": "mod.orders.core",
                "title": "发起订单退款",
                "fact_ids": ["fact_refund"],
                "role": "save",
                "readback_fact_id": "fact_get_order"
            },
            {
                "node_id": "mall.orders.ghost",
                "domain_id": "dom.orders",
                "module_id": "mod.orders.core",
                "title": "AI编造的假节点",
                "fact_ids": ["fact_does_not_exist"],
                "role": "query"
            }
        ],
        "edges": [
            {
                "from_node_id": "mall.orders.detail",
                "to_node_id": "mall.orders.refund",
                "title": "查订单后发起退款"
            }
        ]
    });
    let hub_resp = serde_json::json!({
        "choices": [{ "message": { "role": "assistant", "content": llm_content.to_string() } }]
    })
    .to_string();

    let (mock_url, handle) = spawn_mock_hub_llm(hub_resp);

    let preview = plan_map_with_ai_core(&MapPlanRequest {
        pack_dir: pack.to_string_lossy().to_string(),
        source_ids: None,
        user_intent: "梳理订单查询与退款能力，忽略定时任务".into(),
        llm: LlmConnectionConfig {
            mode: "hub_gateway".into(),
            hub_url: Some(mock_url),
            access_token: Some("jwt_dev_123".into()),
            base_url: None,
            api_key: None,
            model: None,
            ollama_url: None,
            ollama_model: None,
            thinking_level: "high".into(),
        },
        verify_low_confidence_edges: false,
    })
    .unwrap();

    let captured_http = handle.join().unwrap();
    assert!(captured_http.contains("POST /control/v1/llm/chat"));
    assert!(captured_http.contains("studio_map_plan"));
    assert!(captured_http.contains("\"thinking_level\":\"high\""));
    assert_eq!(preview.mode_used, "hub_gateway");
    // Hallucinated node MUST be dropped by FK guard
    assert_eq!(preview.capabilities.len(), 2);
    assert!(!preview.capabilities.iter().any(|c| c.node_id.contains("ghost")));
    assert_eq!(preview.edges.len(), 1);

    let applied = apply_map_plan_preview_core(&pack, &preview).unwrap();
    assert_eq!(applied.created_nodes, 2);
    assert_eq!(applied.created_edges, 1);

    let _ = fs::remove_dir_all(&pack);
}

#[test]
fn doc_only_sources_and_manual_node_creation_both_produce_visible_nodes() {
    let pack = make_temp_pack("doc_manual");
    let db = MapDb::open_for_pack(&pack).unwrap();
    db.conn()
        .execute(
            "INSERT INTO sources(source_id,kind,name,locator,digest,status,fact_count,last_synced_at) VALUES ('s_doc','doc_file','Refund Policy','policy.md','d1','ready',1,'2026-12-28T00:00:00Z')",
            [],
        )
        .unwrap();
    db.conn()
        .execute(
            "INSERT INTO source_facts(fact_id,source_id,fact_type,title,anchor,digest,payload_json,mapped_count,ignored) VALUES ('f_rule_1','s_doc','rule_chunk','退款金额上限规则','#s1','d2','{\"heading\":\"退款金额上限\"}',0,0)",
            [],
        )
        .unwrap();
    drop(db);

    // Deterministic mode must now include rule_chunk / docs (fixing old 0-node bug)
    let preview = plan_map_with_ai_core(&MapPlanRequest {
        pack_dir: pack.to_string_lossy().to_string(),
        source_ids: None,
        user_intent: String::new(),
        llm: LlmConnectionConfig::default(),
        verify_low_confidence_edges: false,
    })
    .unwrap();
    assert_eq!(preview.capabilities.len(), 1);

    // Manual node creation creates a real L2 node directly
    let manual = create_manual_node_core(&pack, "首个手动能力", Some("orders")).unwrap();
    assert_eq!(manual.level, 2);
    assert_eq!(manual.origin, "manual");
    assert_eq!(manual.title, "首个手动能力");

    let _ = fs::remove_dir_all(&pack);
}

#[test]
fn chinese_comments_and_lexicon_build_readable_chinese_domains_modules_and_l2_containers() {
    let pack = make_temp_pack("zh_naming");
    let repo = pack.join("order-svc");
    fs::create_dir_all(&repo).unwrap();
    fs::write(
        repo.join("OrderController.java"),
        r#"
public class OrderController {
    @Operation(summary = "查询订单列表")
    @GetMapping("/api/v1/orders")
    public Object listOrders() { return null; }

    // 发起订单售后退款
    @PostMapping("/api/v1/orders/{id}/refund")
    public Object refundOrder() { return null; }
}
"#,
    )
    .unwrap();

    crate::ingestion::run_source_ingestion_sync(
        &pack,
        "code_repo",
        "订单服务源码",
        repo.to_str().unwrap(),
        &serde_json::json!({}),
        None,
    )
    .unwrap();

    let preview = plan_map_with_ai_core(&MapPlanRequest {
        pack_dir: pack.to_string_lossy().to_string(),
        source_ids: None,
        user_intent: "梳理订单与退款功能".into(),
        llm: LlmConnectionConfig::default(),
        verify_low_confidence_edges: false,
    })
    .unwrap();

    assert_eq!(preview.capabilities.len(), 2);
    assert!(preview.domains.iter().any(|d| d.title.contains("订单")));
    assert!(preview.capabilities.iter().any(|c| c.title.contains("查询订单列表")));
    assert!(preview.capabilities.iter().any(|c| c.title.contains("发起订单售后退款")));
    assert!(preview.capabilities.iter().all(|c| !c.title.starts_with("Route /")));

    apply_map_plan_preview_core(&pack, &preview).unwrap();
    let db = MapDb::open_for_pack(&pack).unwrap();
    let vp = db
        .query_viewport(
            crate::map_db::ViewportBounds {
                min_x: -1000.0,
                min_y: -1000.0,
                max_x: 10000.0,
                max_y: 10000.0,
            },
            0.85,
            None,
            None,
            None,
        )
        .unwrap();
    assert!(vp.nodes.iter().any(|n| n.level == 0 && n.title.contains("订单")));
    assert!(vp.nodes.iter().any(|n| n.level == 1 && n.title.contains("模块")));
    assert!(vp.nodes.iter().any(|n| n.level == 2 && n.title.contains("发起订单售后退款")));

    let _ = fs::remove_dir_all(&pack);
}
