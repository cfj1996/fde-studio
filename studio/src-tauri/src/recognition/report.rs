use std::collections::{HashMap, HashSet};

use crate::map_db::MapDb;

use super::model::{
    BsgNode, CallSiteReportMetrics, ContractReportMetrics, EntryReportMetrics, FeatureOperation,
    FileReportMetrics, NamingReportMetrics, RecognitionReport, RouteReportMetrics,
};

const VERB_ONLY_TITLES: &[&str] = &[
    "查询列表",
    "查看详情",
    "创建/提交",
    "新增提交",
    "更新保存",
    "删除记录",
    "删除业务数据",
    "批量处理",
    "查询服务",
];

pub fn build_file_and_callsite_metrics(
    db: &MapDb,
    source_ids: &[String],
) -> (FileReportMetrics, CallSiteReportMetrics) {
    let mut files = FileReportMetrics::default();
    let mut cs = CallSiteReportMetrics::default();
    let filter: HashSet<&str> = source_ids.iter().map(String::as_str).collect();

    if let Ok(mut stmt) = db
        .conn()
        .prepare("SELECT source_id, ext, status FROM file_inventory")
    {
        if let Ok(rows) = stmt.query_map([], |r| {
            Ok((
                r.get::<_, String>(0)?,
                r.get::<_, String>(1)?,
                r.get::<_, String>(2)?,
            ))
        }) {
            for (sid, ext, status) in rows.flatten() {
                if !filter.is_empty() && !filter.contains(sid.as_str()) {
                    continue;
                }
                match status.as_str() {
                    "parsed" => files.parsed += 1,
                    "text_fallback" => {
                        files.text_fallback += 1;
                        let key = if ext.is_empty() { "(none)".to_string() } else { ext };
                        *files.unparsed_by_ext.entry(key).or_insert(0) += 1;
                    }
                    "excluded" => files.excluded += 1,
                    _ => files.failed += 1,
                }
            }
        }
    }

    let mut unique_ops: HashSet<(String, String)> = HashSet::new();
    if let Ok(mut stmt) = db
        .conn()
        .prepare("SELECT source_id, method, norm_path, style FROM call_sites")
    {
        if let Ok(rows) = stmt.query_map([], |r| {
            Ok((
                r.get::<_, String>(0)?,
                r.get::<_, String>(1)?,
                r.get::<_, Option<String>>(2)?,
                r.get::<_, String>(3)?,
            ))
        }) {
            for (sid, method, norm_path, style) in rows.flatten() {
                if !filter.is_empty() && !filter.contains(sid.as_str()) {
                    continue;
                }
                cs.total += 1;
                if style == "dynamic" || norm_path.is_none() {
                    cs.dynamic += 1;
                } else if let Some(np) = norm_path {
                    unique_ops.insert((method.clone(), np));
                }
                if method == "UNKNOWN" {
                    cs.method_unknown += 1;
                }
            }
        }
    }
    cs.unique_operations = unique_ops.len();

    (files, cs)
}

pub fn build_full_report(
    db: &MapDb,
    source_ids: &[String],
    nodes: &[BsgNode],
    ops: &[FeatureOperation],
    entry: EntryReportMetrics,
    duplicate_route_conflicts: usize,
) -> RecognitionReport {
    let (files, call_sites) = build_file_and_callsite_metrics(db, source_ids);

    let features: Vec<&BsgNode> = nodes.iter().filter(|n| n.kind == "feature").collect();
    let subpages = nodes.iter().filter(|n| n.kind == "subpage").count();
    let title_from_route = features
        .iter()
        .filter(|n| n.title_source == "route_title")
        .count();

    let routes = RouteReportMetrics {
        total: features.len() + subpages,
        features: features.len(),
        subpages,
        title_from_route,
        duplicate_conflicts: duplicate_route_conflicts,
    };

    let owned_ops: Vec<&FeatureOperation> = ops
        .iter()
        .filter(|o| o.relation == "owned" && o.feature_key != "unassigned")
        .collect();
    let unassigned_ops = ops
        .iter()
        .filter(|o| o.relation == "owned" && o.feature_key == "unassigned")
        .count();
    let total_ops = owned_ops.len() + unassigned_ops;
    let binding_rate = if total_ops == 0 {
        0.0
    } else {
        (owned_ops.len() as f64) / (total_ops as f64)
    };

    let mut title_counts: HashMap<&str, usize> = HashMap::new();
    let mut verb_only = 0usize;
    for f in &features {
        *title_counts.entry(f.title.as_str()).or_insert(0) += 1;
        if VERB_ONLY_TITLES.contains(&f.title.as_str()) {
            verb_only += 1;
        }
    }
    let dup_features: usize = title_counts
        .values()
        .filter(|&&c| c > 1)
        .map(|&c| c - 1)
        .sum();
    let duplicate_title_rate = if features.is_empty() {
        0.0
    } else {
        (dup_features as f64) / (features.len() as f64)
    };

    let confirmed = owned_ops
        .iter()
        .filter(|o| o.contract_status == "confirmed")
        .count();
    let draft = owned_ops.len().saturating_sub(confirmed);

    RecognitionReport {
        files,
        call_sites,
        routes,
        binding: super::model::BindingReportMetrics {
            owned_operations: owned_ops.len(),
            unassigned_operations: unassigned_ops,
            binding_rate,
        },
        naming: NamingReportMetrics {
            duplicate_title_rate,
            verb_only_titles: verb_only,
        },
        contracts: ContractReportMetrics { confirmed, draft },
        entry,
    }
}
