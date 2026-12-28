use serde::{Deserialize, Serialize};
use sha2::{Digest, Sha256};

pub const HUB_NODE_IN_DEGREE_LIMIT: usize = 80;
pub const MAX_LOW_CONFIDENCE_FANOUT: usize = 5;
pub const DEFAULT_MAX_HOPS: usize = 3;
pub const DEFAULT_MAX_NODES_PER_SEED: usize = 40;
pub const DEFAULT_PROMPT_TOKEN_BUDGET: usize = 12_000;

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct CodeSymbol {
    pub symbol_id: String,
    pub source_id: String,
    pub file_path: String,
    pub language: String,
    pub kind: String, // file | class | interface | struct | method | function | route | dto | entity
    pub name: String,
    pub qualified_name: String,
    pub signature: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub http_method: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub http_path: Option<String>,
    pub start_line: usize,
    pub end_line: usize,
    #[serde(default)]
    pub in_degree: usize,
    #[serde(default)]
    pub meta_json: serde_json::Value,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct CodeEdge {
    pub edge_id: String,
    pub source_id: String,
    pub file_path: String,
    pub from_symbol_id: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub to_symbol_id: Option<String>,
    pub target_name: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub target_qualifier: Option<String>,
    pub edge_kind: String, // EXPOSES_HTTP | FILE_IMPORTS | IMPLEMENTS | METHOD_USES_TYPE | CALLS | ALIGNS_WITH
    pub confidence: String, // high | low | verified | rejected
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub reason: Option<String>,
}

#[derive(Debug, Clone, Default)]
pub struct ParsedFileGraph {
    pub symbols: Vec<CodeSymbol>,
    pub edges: Vec<CodeEdge>,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
#[serde(rename_all = "camelCase")]
pub struct GraphIndexSummary {
    pub files_scanned: usize,
    pub files_updated: usize,
    pub files_skipped: usize,
    pub symbols_count: usize,
    pub edges_count: usize,
    pub low_confidence_edges: usize,
    pub aligned_routes: usize,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct LowConfidenceEdgeView {
    pub edge_id: String,
    pub from_symbol_id: String,
    pub from_qualified_name: String,
    pub from_file_path: String,
    pub from_signature: String,
    pub to_symbol_id: String,
    pub to_qualified_name: String,
    pub to_file_path: String,
    pub to_signature: String,
    pub edge_kind: String,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct CallChainNode {
    pub symbol_id: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub source_id: Option<String>,
    pub kind: String,
    pub name: String,
    pub qualified_name: String,
    pub file_path: String,
    pub start_line: usize,
    pub hop: usize,
    pub confidence: String,
    pub edge_kind: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub http_method: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub http_path: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub aligned_fact_title: Option<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct NodeCallChainResponse {
    pub node_id: String,
    pub entry_symbols: Vec<CallChainNode>,
    pub chain: Vec<CallChainNode>,
    pub total_symbols_in_graph: usize,
    pub low_confidence_count: usize,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
#[serde(rename_all = "camelCase")]
pub struct CodeGraphSubgraph {
    pub seed_symbols: Vec<CodeSymbol>,
    pub reachable_symbols: Vec<CodeSymbol>,
    pub edges: Vec<CodeEdge>,
    pub aligned_fact_ids: Vec<String>,
    pub estimated_tokens: usize,
}

/// Normalizes REST paths so `/orders/{orderId}/refund`, `/orders/:id/refund`, and
/// `https://api.example.com/orders/{id}/refund/` all align to `/orders/{}/refund`.
pub fn normalize_http_path(raw: &str) -> String {
    let trimmed = raw.trim();
    let without_host = if trimmed.starts_with("http://") || trimmed.starts_with("https://") {
        url::Url::parse(trimmed)
            .map(|u| u.path().to_string())
            .unwrap_or_else(|_| trimmed.to_string())
    } else {
        trimmed.split('?').next().unwrap_or(trimmed).to_string()
    };
    let mut parts: Vec<String> = Vec::new();
    for seg in without_host.split('/') {
        let s = seg.trim();
        if s.is_empty() {
            continue;
        }
        if (s.starts_with('{') && s.ends_with('}'))
            || s.starts_with(':')
            || (s.starts_with('<') && s.ends_with('>'))
        {
            parts.push("{}".to_string());
        } else {
            parts.push(s.to_ascii_lowercase());
        }
    }
    format!("/{}", parts.join("/"))
}

pub fn make_symbol_id(source_id: &str, file_path: &str, qualified: &str) -> String {
    let digest = hex::encode(Sha256::digest(
        format!("{source_id}:{file_path}:{qualified}").as_bytes(),
    ));
    format!("sym_{}", &digest[..16])
}

pub fn make_edge_id(from_id: &str, edge_kind: &str, qualifier: &str, target_name: &str) -> String {
    let digest = hex::encode(Sha256::digest(
        format!("{from_id}:{edge_kind}:{qualifier}:{target_name}").as_bytes(),
    ));
    format!("cedge_{}", &digest[..16])
}

/// Filters noisy utility/stdlib calls and common base/wrapper types to prevent false edges.
pub fn is_noise_method(name: &str) -> bool {
    matches!(
        name,
        "toString"
            | "equals"
            | "hashCode"
            | "getClass"
            | "valueOf"
            | "length"
            | "size"
            | "isEmpty"
            | "add"
            | "put"
            | "get"
            | "set"
            | "remove"
            | "contains"
            | "stream"
            | "map"
            | "filter"
            | "collect"
            | "forEach"
            | "orElse"
            | "of"
            | "from"
            | "push"
            | "join"
            | "split"
            | "trim"
            | "format"
            | "println"
            | "printf"
            | "info"
            | "debug"
            | "warn"
            | "error"
            | "log"
            | "len"
            | "append"
            | "make"
            | "new"
            | "Error"
            | "String"
    )
}

pub fn is_stopword_type(name: &str) -> bool {
    matches!(
        name,
        "String"
            | "Integer"
            | "Long"
            | "Boolean"
            | "Double"
            | "BigDecimal"
            | "Object"
            | "List"
            | "Map"
            | "Set"
            | "Optional"
            | "Result"
            | "ResponseEntity"
            | "ApiResponse"
            | "BaseEntity"
            | "Page"
            | "PageResult"
            | "Logger"
            | "Context"
            | "UserContext"
            | "StringUtils"
            | "Date"
            | "LocalDateTime"
            | "Promise"
            | "Array"
            | "Record"
            | "Error"
            | "error"
            | "string"
            | "number"
            | "boolean"
            | "void"
            | "any"
            | "int"
            | "int64"
            | "bool"
    )
}
