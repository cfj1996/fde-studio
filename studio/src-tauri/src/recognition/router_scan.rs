use std::collections::{BTreeMap, HashMap, HashSet, VecDeque};
use std::fs;
use std::path::Path;
use tree_sitter::{Node, Parser};

use crate::lang_registry::ProjectProfile;
use crate::map_db::MapDb;

use super::model::{EntryReportMetrics, RouteDef};
use super::module_resolver::resolve_import_specifier;
use super::route_parse::parse_route_object;
use super::store::load_file_imports;

const MAX_ROUTER_DEPTH: usize = 6;

#[derive(Debug, Clone, Default)]
pub struct RouterScanResult {
    pub routes: Vec<RouteDef>,
    pub entry: EntryReportMetrics,
    pub duplicate_conflicts: usize,
    pub warnings: Vec<String>,
}

fn node_text<'a>(node: Node<'a>, src: &'a [u8]) -> &'a str {
    node.utf8_text(src).unwrap_or("")
}

fn unquote(raw: &str) -> String {
    raw.trim()
        .trim_matches('\'')
        .trim_matches('"')
        .trim_matches('`')
        .to_string()
}

fn parse_ast(content: &str, is_tsx: bool) -> Option<tree_sitter::Tree> {
    let mut parser = Parser::new();
    let lang = if is_tsx {
        tree_sitter_typescript::LANGUAGE_TSX.into()
    } else {
        tree_sitter_typescript::LANGUAGE_TYPESCRIPT.into()
    };
    parser.set_language(&lang).ok()?;
    parser.parse(content, None)
}

/// Collects local `import Foo from '...'` and `const Foo = require('...')` bindings in a file.
fn collect_local_imports(root: Node<'_>, src: &[u8]) -> HashMap<String, String> {
    let mut map = HashMap::new();
    let mut stack = vec![root];
    while let Some(node) = stack.pop() {
        if node.kind() == "import_statement" {
            let spec = node
                .child_by_field_name("source")
                .map(|n| unquote(node_text(n, src)))
                .unwrap_or_default();
            if !spec.is_empty() {
                let mut cur = node.walk();
                for ch in node.children(&mut cur) {
                    if ch.kind() == "import_clause" {
                        let mut ic = ch.walk();
                        for ich in ch.children(&mut ic) {
                            if ich.kind() == "identifier" {
                                map.insert(node_text(ich, src).trim().to_string(), spec.clone());
                            } else if ich.kind() == "named_imports" {
                                let mut nc = ich.walk();
                                for nch in ich.children(&mut nc) {
                                    if nch.kind() == "import_specifier" {
                                        let local = nch
                                            .child_by_field_name("alias")
                                            .or_else(|| nch.child_by_field_name("name"))
                                            .map(|n| node_text(n, src).trim().to_string())
                                            .unwrap_or_default();
                                        if !local.is_empty() {
                                            map.insert(local, spec.clone());
                                        }
                                    }
                                }
                            }
                        }
                    }
                }
            }
        } else if node.kind() == "variable_declarator" {
            if let (Some(name_n), Some(val_n)) = (
                node.child_by_field_name("name"),
                node.child_by_field_name("value"),
            ) {
                if val_n.kind() == "call_expression" {
                    let f = val_n
                        .child_by_field_name("function")
                        .map(|n| node_text(n, src).trim())
                        .unwrap_or("");
                    if f == "require" {
                        if let Some(args) = val_n.child_by_field_name("arguments") {
                            let mut ac = args.walk();
                            if let Some(s) = args.children(&mut ac).find(|c| c.kind() == "string") {
                                map.insert(
                                    node_text(name_n, src).trim().to_string(),
                                    unquote(node_text(s, src)),
                                );
                            };
                        }
                    }
                }
            }
        }
        let mut cursor = node.walk();
        for ch in node.children(&mut cursor) {
            stack.push(ch);
        }
    }
    map
}

/// Expands a router module file, following spread `...xxxRouter`, imported identifiers, and `.concat(...)`.
#[allow(clippy::too_many_arguments)]
fn scan_router_file(
    rel_file: &str,
    repo_dir: &Path,
    aliases: &BTreeMap<String, String>,
    depth: usize,
    visited: &mut HashSet<String>,
    heuristic: bool,
    router_files: &mut Vec<String>,
    out_routes: &mut Vec<RouteDef>,
) {
    if depth > MAX_ROUTER_DEPTH || !visited.insert(rel_file.to_string()) {
        return;
    }
    let Ok(content) = fs::read_to_string(repo_dir.join(rel_file)) else {
        return;
    };
    let is_tsx = rel_file.ends_with(".tsx") || rel_file.ends_with(".jsx");
    let Some(tree) = parse_ast(&content, is_tsx) else {
        return;
    };
    let src = content.as_bytes();
    let root = tree.root_node();
    let local_imports = collect_local_imports(root, src);

    if !router_files.contains(&rel_file.to_string()) {
        router_files.push(rel_file.to_string());
    }

    let mut sub_modules: Vec<String> = Vec::new();
    let mut stack = vec![root];
    while let Some(node) = stack.pop() {
        match node.kind() {
            "object" => {
                // Only parse objects that directly contain a `path` pair
                let mut has_path = false;
                let mut cur = node.walk();
                for ch in node.children(&mut cur) {
                    if ch.kind() == "pair" {
                        if let Some(k) = ch.child_by_field_name("key") {
                            if unquote(node_text(k, src)) == "path" {
                                has_path = true;
                                break;
                            }
                        }
                    }
                }
                if has_path {
                    parse_route_object(
                        node,
                        src,
                        rel_file,
                        repo_dir,
                        aliases,
                        &local_imports,
                        None,
                        None,
                        heuristic,
                        out_routes,
                    );
                    continue; // children already traversed recursively
                }
            }
            "spread_element" => {
                let ident = node_text(node, src).trim().trim_start_matches("...").trim();
                if let Some(spec) = local_imports.get(ident) {
                    if let Some(target) = resolve_import_specifier(repo_dir, rel_file, spec, aliases) {
                        sub_modules.push(target);
                    }
                }
            }
            "call_expression" => {
                let f = node
                    .child_by_field_name("function")
                    .map(|n| node_text(n, src).trim())
                    .unwrap_or("");
                if f.ends_with(".concat") {
                    if let Some(args) = node.child_by_field_name("arguments") {
                        let mut ac = args.walk();
                        for ch in args.children(&mut ac) {
                            if ch.kind() == "identifier" {
                                let ident = node_text(ch, src).trim();
                                if let Some(spec) = local_imports.get(ident) {
                                    if let Some(target) =
                                        resolve_import_specifier(repo_dir, rel_file, spec, aliases)
                                    {
                                        sub_modules.push(target);
                                    }
                                }
                            }
                        }
                    }
                }
            }
            _ => {}
        }
        let mut cursor = node.walk();
        for ch in node.children(&mut cursor) {
            stack.push(ch);
        }
    }

    // Also follow any imported identifier referenced inside an array literal (`[a, b]`) or `routes: foo`
    for (ident, spec) in &local_imports {
        let lower_spec = spec.to_ascii_lowercase();
        let lower_id = ident.to_ascii_lowercase();
        if lower_spec.contains("router") || lower_spec.contains("route") || lower_id.contains("router") || lower_id.contains("route") {
            if let Some(target) = resolve_import_specifier(repo_dir, rel_file, spec, aliases) {
                if !sub_modules.contains(&target) {
                    sub_modules.push(target);
                }
            }
        }
    }

    for sub in sub_modules {
        scan_router_file(
            &sub,
            repo_dir,
            aliases,
            depth + 1,
            visited,
            heuristic,
            router_files,
            out_routes,
        );
    }
}

fn file_declares_router(content: &str) -> bool {
    content.contains("new Router")
        || content.contains("new VueRouter")
        || content.contains("createRouter(")
        || content.contains("createBrowserRouter(")
        || content.contains("createHashRouter(")
        || content.contains("useRoutes(")
}

/// Discovers routes starting from project entry files (`research.md` R4), with heuristic fallback
/// and duplicate-route conflict deduplication (first registration wins).
pub fn scan_project_routes(
    db: &MapDb,
    source_id: &str,
    repo_dir: &Path,
    profile: &ProjectProfile,
) -> Result<RouterScanResult, String> {
    let imports = load_file_imports(db, source_id)?;
    let mut adj: HashMap<String, Vec<String>> = HashMap::new();
    for imp in imports {
        if let Some(to) = imp.to_file {
            adj.entry(imp.from_file).or_default().push(to);
        }
    }

    let mut result = RouterScanResult::default();
    result.entry.entry_files = profile.entry_candidates.clone();

    // BFS from entry files (depth <= 4) to find router creation files
    let mut router_roots: Vec<String> = Vec::new();
    let mut seen: HashSet<String> = HashSet::new();
    let mut queue: VecDeque<(String, usize)> = VecDeque::new();
    for e in &profile.entry_candidates {
        if seen.insert(e.clone()) {
            queue.push_back((e.clone(), 0));
        }
    }

    while let Some((file, depth)) = queue.pop_front() {
        if let Ok(content) = fs::read_to_string(repo_dir.join(&file)) {
            if file_declares_router(&content) {
                router_roots.push(file.clone());
            }
        }
        if depth < 4 {
            if let Some(nexts) = adj.get(&file) {
                for nxt in nexts {
                    if seen.insert(nxt.clone()) {
                        queue.push_back((nxt.clone(), depth + 1));
                    }
                }
            }
        }
    }

    let mut raw_routes: Vec<RouteDef> = Vec::new();
    let mut visited_routers: HashSet<String> = HashSet::new();

    if !router_roots.is_empty() {
        for rroot in &router_roots {
            scan_router_file(
                rroot,
                repo_dir,
                &profile.aliases,
                0,
                &mut visited_routers,
                false,
                &mut result.entry.router_files,
                &mut raw_routes,
            );
        }
    } else {
        // Heuristic fallback: scan files under `src/router` or files containing `path:` + `component`
        result.entry.fallback_heuristic = true;
        result.warnings.push("未从入口定位到路由注册文件，已降级为启发式路由扫描".to_string());
        let mut stmt = db
            .conn()
            .prepare("SELECT file_path FROM file_inventory WHERE source_id = ?1 AND status = 'parsed'")
            .map_err(|e| format!("prepare heuristic router scan: {e}"))?;
        let candidate_files: Vec<String> = stmt
            .query_map([source_id], |r| r.get::<_, String>(0))
            .map_err(|e| format!("query heuristic router scan: {e}"))?
            .flatten()
            .filter(|p| p.to_ascii_lowercase().contains("router") || p.to_ascii_lowercase().contains("route"))
            .collect();
        for cf in candidate_files {
            scan_router_file(
                &cf,
                repo_dir,
                &profile.aliases,
                0,
                &mut visited_routers,
                true,
                &mut result.entry.router_files,
                &mut raw_routes,
            );
        }
    }

    // Deduplicate duplicate route paths (first registration wins, record conflicts)
    let mut seen_paths: HashSet<String> = HashSet::new();
    for r in raw_routes {
        let norm_p = r.path.trim().to_string();
        if seen_paths.insert(norm_p.clone()) {
            result.routes.push(r);
        } else {
            result.duplicate_conflicts += 1;
            result.warnings.push(format!(
                "路由路径 '{norm_p}' 在 {} 重复注册，已保留首次注册定义",
                r.router_file
            ));
        }
    }

    Ok(result)
}
