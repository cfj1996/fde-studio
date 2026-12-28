use std::collections::HashMap;

use crate::code_graph::normalize_http_path;
use crate::map_db::MapDb;

use super::model::{BsgEdge, FeatureOperation};

/// Resolves effective source role from `(kind, explicit_role)` per `data-model.md` §1.
pub fn resolve_effective_source_role(kind: &str, role: &str) -> &'static str {
    match role.trim().to_ascii_lowercase().as_str() {
        "structure" => "structure",
        "contract" => "contract",
        "knowledge" => "knowledge",
        "tooling" => "tooling",
        _ => match kind {
            "code_repo" => "structure",
            "openapi" => "contract",
            "mcp_dev" => "tooling",
            _ => "knowledge",
        },
    }
}

struct ContractFact {
    fact_id: String,
    source_name: String,
    method: String,
    norm_path: String,
}

/// Aligns frontend `FeatureOperation`s against `contract` sources (OpenAPI or MCP marked `contract`)
/// using exact `(METHOD, norm_path)` or path suffix matching (`research.md` R7).
pub fn align_operations_with_contracts(
    db: &MapDb,
    ops: &mut [FeatureOperation],
    edges: &mut Vec<BsgEdge>,
) -> Result<usize, String> {
    let mut contracts: Vec<ContractFact> = Vec::new();
    {
        let mut stmt = db
            .conn()
            .prepare(
                r#"
                SELECT f.fact_id, s.kind, s.role, s.name, f.payload_json
                FROM source_facts f
                JOIN sources s ON s.source_id = f.source_id
                WHERE f.ignored = 0 AND f.fact_type IN ('endpoint', 'mcp_tool')
                "#,
            )
            .map_err(|e| format!("prepare contract facts: {e}"))?;
        let rows = stmt
            .query_map([], |r| {
                Ok((
                    r.get::<_, String>(0)?,
                    r.get::<_, String>(1)?,
                    r.get::<_, String>(2)?,
                    r.get::<_, String>(3)?,
                    r.get::<_, String>(4)?,
                ))
            })
            .map_err(|e| format!("query contract facts: {e}"))?;
        for (fact_id, kind, role, src_name, payload_str) in rows.flatten() {
            if resolve_effective_source_role(&kind, &role) != "contract" {
                continue;
            }
            let val: serde_json::Value =
                serde_json::from_str(&payload_str).unwrap_or(serde_json::Value::Null);
            let Some(raw_path) = val.get("path").and_then(|v| v.as_str()) else {
                continue;
            };
            let method = val
                .get("method")
                .and_then(|v| v.as_str())
                .unwrap_or("GET")
                .to_ascii_uppercase();
            contracts.push(ContractFact {
                fact_id,
                source_name: src_name,
                method,
                norm_path: normalize_http_path(raw_path),
            });
        }
    }

    if contracts.is_empty() {
        return Ok(0);
    }

    let mut exact_map: HashMap<(String, String), &ContractFact> = HashMap::new();
    for c in &contracts {
        exact_map.insert((c.method.clone(), c.norm_path.clone()), c);
    }

    let mut aligned = 0usize;
    for op in ops.iter_mut() {
        let Some(rest) = op.op_key.strip_prefix("op:") else {
            continue;
        };
        let Some((method, path)) = rest.split_once(' ') else {
            continue;
        };
        let matched = exact_map
            .get(&(method.to_string(), path.to_string()))
            .map(|c| (*c, 0.95f64))
            .or_else(|| {
                contracts
                    .iter()
                    .find(|c| {
                        (c.method == method || method == "UNKNOWN")
                            && (c.norm_path.ends_with(path) || path.ends_with(&c.norm_path))
                    })
                    .map(|c| (c, 0.75f64))
            });

        if let Some((cf, conf)) = matched {
            op.contract_status = "confirmed".to_string();
            op.contract_fact_id = Some(cf.fact_id.clone());
            edges.push(BsgEdge {
                from_key: op.op_key.clone(),
                to_key: cf.fact_id.clone(),
                kind: "aligns_with".to_string(),
                confidence: conf,
                evidence_json: serde_json::json!({ "source": cf.source_name }),
            });
            aligned += 1;
        }
    }

    Ok(aligned)
}
