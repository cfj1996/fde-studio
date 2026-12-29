//! Unit tests for `CodeEvidenceProvider` (T011).

use std::fs;
use std::path::PathBuf;
use std::time::{SystemTime, UNIX_EPOCH};

use crate::code_graph::evidence_provider::{
    validate_external_graph_tool, CodeEvidenceProvider, LocalCodeEvidenceProvider,
    MAX_SOURCE_SLICE_LINES,
};
use crate::map_db::MapDb;

fn make_temp_dir(tag: &str) -> PathBuf {
    let nanos = SystemTime::now().duration_since(UNIX_EPOCH).unwrap().as_nanos();
    let dir = std::env::temp_dir().join(format!("fde_006_{tag}_{nanos}"));
    fs::create_dir_all(&dir).unwrap();
    dir
}

#[test]
fn external_graph_tool_allowlist_blocks_write_or_unknown_tools() {
    assert!(validate_external_graph_tool("module_changes").is_ok());
    assert!(validate_external_graph_tool("query_graph").is_ok());
    assert!(validate_external_graph_tool("get_node").is_ok());
    assert!(validate_external_graph_tool("get_neighbors").is_ok());
    assert!(validate_external_graph_tool("delete_repo").is_err());
    assert!(validate_external_graph_tool("evolve_wiki").is_err());
}

#[test]
fn local_provider_caps_slice_to_120_lines_scrubs_secrets_and_blocks_path_escape() {
    let tmp = make_temp_dir("ev_provider");
    let repo = tmp.join("repo");
    fs::create_dir_all(&repo).unwrap();
    let mut big = String::new();
    for i in 1..=200 {
        if i == 5 {
            big.push_str("const key = \"sk-1234567890abcdef1234567890\";\n");
        } else {
            big.push_str(&format!("line_{i}();\n"));
        }
    }
    fs::write(repo.join("adjust.ts"), big).unwrap();
    let _ = MapDb::open_for_pack(&tmp).unwrap();

    let provider = LocalCodeEvidenceProvider::new(&tmp, Some(&repo));
    let slice = provider.read_source_slice("adjust.ts", 1, 200).unwrap();
    assert!(slice.truncated);
    assert_eq!(slice.end_line - slice.start_line + 1, MAX_SOURCE_SLICE_LINES);
    assert!(!slice.content.contains("sk-1234567890abcdef1234567890"));

    // Path traversal blocked
    let esc = provider.read_source_slice("../etc/passwd", 1, 10);
    assert!(esc.is_err());
    let _ = fs::remove_dir_all(&tmp);
}
