use std::fs;
use std::time::{SystemTime, UNIX_EPOCH};

use crate::map_db::MapDb;

use super::{
    align_code_routes_with_facts, build_graphrag_subgraph, index_repo_into_code_graph,
    list_low_confidence_edges, normalize_http_path, update_edge_verification,
};

fn make_temp_dir(prefix: &str) -> std::path::PathBuf {
    let ts = SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .unwrap_or_default()
        .as_nanos();
    let dir = std::env::temp_dir().join(format!("fde_cg_{prefix}_{ts}"));
    fs::create_dir_all(&dir).expect("create temp dir");
    dir
}

#[test]
fn java_spring_and_openapi_align_and_trace_downstream_call_chain() {
    let root = make_temp_dir("java_spring");
    let repo = root.join("mall-service");
    fs::create_dir_all(repo.join("src/main/java/com/mall")).unwrap();

    fs::write(
        repo.join("src/main/java/com/mall/RefundController.java"),
        r#"
package com.mall;
import com.mall.RefundService;
import com.mall.RefundReqDTO;

@RequestMapping("/api/v1/orders")
public class RefundController {
    private RefundService refundService;

    @PostMapping("/{orderId}/refund")
    public RefundRespDTO applyRefund(RefundReqDTO req) {
        return refundService.executeRefund(req);
    }
}
"#,
    )
    .unwrap();

    fs::write(
        repo.join("src/main/java/com/mall/RefundService.java"),
        r#"
package com.mall;
public class RefundService {
    private AfterSaleRepo afterSaleRepo;

    public RefundRespDTO executeRefund(RefundReqDTO req) {
        return afterSaleRepo.insertAfterSale(req);
    }
}
"#,
    )
    .unwrap();

    fs::write(
        repo.join("src/main/java/com/mall/AfterSaleRepo.java"),
        r#"
package com.mall;
public class AfterSaleRepo {
    public RefundRespDTO insertAfterSale(RefundReqDTO req) {
        return null;
    }
}
"#,
    )
    .unwrap();

    let mut db = MapDb::open_in_memory().unwrap();
    // Seed an OpenAPI source_fact with a different path param name `{id}` to test normalization alignment
    db.conn()
        .execute(
            "INSERT INTO sources(source_id,kind,name,locator,digest,status,fact_count,last_synced_at) VALUES ('src_api','openapi','Mall API','api.yaml','d1','ready',1,'2026-12-28T00:00:00Z')",
            [],
        )
        .unwrap();
    db.conn()
        .execute(
            r#"INSERT INTO source_facts(fact_id,source_id,fact_type,title,anchor,digest,payload_json,mapped_count,ignored)
               VALUES ('fact_refund','src_api','endpoint','发起订单退款','POST /api/v1/orders/{id}/refund','d2','{"method":"POST","path":"/api/v1/orders/{id}/refund"}',0,0)"#,
            [],
        )
        .unwrap();

    let sum = index_repo_into_code_graph(&mut db, "src_repo", &repo).unwrap();
    assert_eq!(sum.files_scanned, 3);
    assert_eq!(sum.files_updated, 3);
    assert_eq!(sum.aligned_routes, 1, "Java @PostMapping should align with OpenAPI fact");

    // Re-running with zero file modifications should skip all 3 files
    let sum2 = index_repo_into_code_graph(&mut db, "src_repo", &repo).unwrap();
    assert_eq!(sum2.files_updated, 0);
    assert_eq!(sum2.files_skipped, 3);

    // Verify 3-hop downstream call chain: applyRefund -> executeRefund -> insertAfterSale
    let route_sid: String = db
        .conn()
        .query_row(
            "SELECT symbol_id FROM code_symbols WHERE kind = 'route' AND name = 'applyRefund'",
            [],
            |r| r.get(0),
        )
        .unwrap();
    let sub = build_graphrag_subgraph(&db, &[route_sid], 3, 20, 8000).unwrap();
    let names: Vec<&str> = sub.reachable_symbols.iter().map(|s| s.name.as_str()).collect();
    assert!(names.contains(&"executeRefund"), "missing hop 1: {names:?}");
    assert!(names.contains(&"insertAfterSale"), "missing hop 2: {names:?}");
    assert!(sub.aligned_fact_ids.contains(&"fact_refund".to_string()));

    let _ = fs::remove_dir_all(&root);
}

#[test]
fn go_and_typescript_ast_extract_routes_and_hub_node_blocking() {
    let root = make_temp_dir("go_ts_hub");
    let repo = root.join("polyglot");
    fs::create_dir_all(&repo).unwrap();

    fs::write(
        repo.join("server.go"),
        r#"
package main
type OrderHandler struct{}
func (h *OrderHandler) Register(mux *http.ServeMux) {
    mux.Handle("GET /orders/{id}", h.GetOrder)
}
func (h *OrderHandler) GetOrder() {
    queryOrderFromDB()
}
func queryOrderFromDB() {}
"#,
    )
    .unwrap();

    fs::write(
        repo.join("store.ts"),
        r#"
import { stockRepo } from './stockRepo';
@Controller('/stores')
export class StoreController {
  @Post('/:id/replenish')
  replenishStore() {
    return stockRepo.saveReplenish();
  }
}
"#,
    )
    .unwrap();

    let mut db = MapDb::open_in_memory().unwrap();
    let sum = index_repo_into_code_graph(&mut db, "src_poly", &repo).unwrap();
    assert_eq!(sum.files_scanned, 2);

    let go_route: String = db
        .conn()
        .query_row(
            "SELECT http_path FROM code_symbols WHERE language = 'go' AND kind = 'route'",
            [],
            |r| r.get(0),
        )
        .unwrap();
    assert_eq!(go_route, "/orders/{}");

    let ts_route: String = db
        .conn()
        .query_row(
            "SELECT http_path FROM code_symbols WHERE language = 'typescript' AND kind = 'route'",
            [],
            |r| r.get(0),
        )
        .unwrap();
    assert_eq!(ts_route, "/stores/{}/replenish");

    // Simulate a Hub Node with in_degree = 120 (> 80) and verify traversal blocks it
    db.conn()
        .execute(
            "UPDATE code_symbols SET in_degree = 120 WHERE name = 'queryOrderFromDB'",
            [],
        )
        .unwrap();
    let seed: String = db
        .conn()
        .query_row("SELECT symbol_id FROM code_symbols WHERE name = 'GetOrder'", [], |r| r.get(0))
        .unwrap();
    let sub = build_graphrag_subgraph(&db, &[seed], 3, 20, 8000).unwrap();
    assert!(
        !sub.reachable_symbols.iter().any(|s| s.name == "queryOrderFromDB"),
        "Hub node with in_degree > 80 must be blocked from GraphRAG expansion"
    );

    let _ = fs::remove_dir_all(&root);
}

#[test]
fn low_confidence_edges_can_be_listed_and_updated_by_llm_verdicts() {
    let mut db = MapDb::open_in_memory().unwrap();
    db.conn()
        .execute_batch(
            r#"
            INSERT INTO code_symbols(symbol_id,source_id,file_path,language,kind,name,qualified_name,signature,start_line,end_line,in_degree)
            VALUES
              ('s1','src','a.java','java','route','applyRefund','RefundController.applyRefund','void applyRefund()',1,5,0),
              ('s2','src','b.java','java','method','checkLimit','RiskService.checkLimit','bool checkLimit()',1,5,1);
            INSERT INTO code_edges(edge_id,source_id,file_path,from_symbol_id,to_symbol_id,target_name,edge_kind,confidence)
            VALUES ('e1','src','a.java','s1','s2','checkLimit','CALLS','low');
            "#,
        )
        .unwrap();

    let lows = list_low_confidence_edges(&db, 50).unwrap();
    assert_eq!(lows.len(), 1);
    assert_eq!(lows[0].edge_id, "e1");

    let (v, r) = update_edge_verification(&db, &[("e1".into(), true, "confirmed by LLM".into())]).unwrap();
    assert_eq!((v, r), (1, 0));

    let lows_after = list_low_confidence_edges(&db, 50).unwrap();
    assert!(lows_after.is_empty());

    assert_eq!(normalize_http_path("https://api.prod.internal/orders/:id/refund/"), "/orders/{}/refund");
    assert_eq!(align_code_routes_with_facts(&mut db).unwrap(), 0);
}
