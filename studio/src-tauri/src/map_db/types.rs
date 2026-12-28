use serde::{Deserialize, Serialize};
use std::time::{SystemTime, UNIX_EPOCH};

/// Returns current UTC timestamp in RFC3339 format (`YYYY-MM-DDTHH:MM:SSZ`) with zero external deps.
pub fn now_rfc3339() -> String {
    let secs = SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map(|d| d.as_secs() as i64)
        .unwrap_or(0);
    format_unix_rfc3339(secs)
}

fn format_unix_rfc3339(unix_secs: i64) -> String {
    let days = unix_secs.div_euclid(86_400);
    let rem = unix_secs.rem_euclid(86_400);
    let hour = rem / 3600;
    let minute = (rem % 3600) / 60;
    let second = rem % 60;

    // Howard Hinnant's civil_from_days algorithm (exact Gregorian calendar)
    let z = days + 719_468;
    let era = if z >= 0 { z } else { z - 146_096 } / 146_097;
    let doe = (z - era * 146_097) as u64;
    let yoe = (doe - doe / 1460 + doe / 36524 - doe / 146_096) / 365;
    let y = (yoe as i64) + era * 400;
    let doy = doe - (365 * yoe + yoe / 4 - yoe / 100);
    let mp = (5 * doy + 2) / 153;
    let d = doy - (153 * mp + 2) / 5 + 1;
    let m = if mp < 10 { mp + 3 } else { mp - 9 };
    let year = if m <= 2 { y + 1 } else { y };

    format!("{year:04}-{m:02}-{d:02}T{hour:02}:{minute:02}:{second:02}Z")
}

#[derive(Debug, Clone, Copy, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct Point2D {
    pub x: f64,
    pub y: f64,
}

#[derive(Debug, Clone, Copy, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct ViewportBounds {
    pub min_x: f64,
    pub min_y: f64,
    pub max_x: f64,
    pub max_y: f64,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct MissingCheckItem {
    pub code: String,
    pub message: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub field_path: Option<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct MapNodeView {
    pub node_id: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub parent_id: Option<String>,
    pub level: u8,
    pub domain_id: String,
    pub title: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub subtitle: Option<String>,
    pub light_state: String,
    pub excluded: bool,
    pub origin: String,
    pub review_status: String,
    pub locked_fields: Vec<String>,
    pub missing: Vec<MissingCheckItem>,
    pub missing_count: usize,
    pub fact_count: usize,
    pub lit_child_count: usize,
    pub total_child_count: usize,
    pub x: f64,
    pub y: f64,
    pub w: f64,
    pub h: f64,
    pub local_x: f64,
    pub local_y: f64,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub last_released_version: Option<String>,
    pub updated_at: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub operation_count: Option<usize>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub lit_operation_count: Option<usize>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub confirmed_contract_count: Option<usize>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub knowledge_count: Option<usize>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub route_path: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub permission_key: Option<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct MapEdgeView {
    pub edge_id: String,
    pub source_node_id: String,
    pub target_node_id: String,
    pub edge_kind: String,
    pub level: u8,
    pub weight: f64,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub meta: Option<serde_json::Value>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq, Default)]
#[serde(rename_all = "camelCase")]
pub struct MapStatsSummary {
    pub total_count: usize,
    pub lit_count: usize,
    pub released_count: usize,
    pub pending_proposals: usize,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct MapViewportResponse {
    pub lod_level: u8,
    pub nodes: Vec<MapNodeView>,
    pub edges: Vec<MapEdgeView>,
    pub stats: MapStatsSummary,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct SearchHitView {
    pub entity_type: String,
    pub entity_id: String,
    pub domain_id: String,
    pub title: String,
    pub snippet: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub position: Option<Point2D>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct MapSearchFtsResponse {
    pub hits: Vec<SearchHitView>,
    pub elapsed_ms: f64,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq, Default)]
#[serde(rename_all = "camelCase")]
pub struct NodePatch {
    #[serde(default)]
    pub title: Option<String>,
    #[serde(default)]
    pub subtitle: Option<String>,
    #[serde(default)]
    pub excluded: Option<bool>,
    #[serde(default)]
    pub position: Option<Point2D>,
    #[serde(default)]
    pub domain_id: Option<String>,
    #[serde(default)]
    pub parent_id: Option<String>,
    #[serde(default)]
    pub capability: Option<serde_json::Value>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct DomainProgressSummary {
    pub domain_id: String,
    pub lit_count: usize,
    pub total_count: usize,
    pub released_count: usize,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct MapMutateNodeResponse {
    pub node: MapNodeView,
    pub domain_stats: DomainProgressSummary,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct InlineFactSnapshot {
    pub fact_id: String,
    pub source_id: String,
    pub fact_type: String,
    pub title: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub anchor: Option<String>,
    pub digest: String,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct NodeOverrideRecord {
    pub node_id: String,
    pub domain_id: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub parent_id: Option<String>,
    pub level: u8,
    pub title: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub subtitle: Option<String>,
    pub excluded: bool,
    pub review_status: String,
    #[serde(default)]
    pub locked_fields: Vec<String>,
    pub local_x: f64,
    pub local_y: f64,
    pub w: f64,
    pub h: f64,
    #[serde(default)]
    pub fact_snapshots: Vec<InlineFactSnapshot>,
    pub updated_at: String,
}

#[derive(Debug, Clone)]
pub struct UpsertMapNode {
    pub node_id: String,
    pub parent_id: Option<String>,
    pub level: u8,
    pub domain_id: String,
    pub title: String,
    pub subtitle: Option<String>,
    pub light_state: String,
    pub excluded: bool,
    pub origin: String,
    pub review_status: String,
    pub locked_fields: Vec<String>,
    pub missing: Vec<MissingCheckItem>,
    pub fact_count: usize,
    pub x: f64,
    pub y: f64,
    pub w: f64,
    pub h: f64,
    pub last_released_version: Option<String>,
}
