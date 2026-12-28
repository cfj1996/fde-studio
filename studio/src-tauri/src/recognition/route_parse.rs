use std::collections::{BTreeMap, HashMap};
use std::path::Path;
use tree_sitter::Node;

use super::model::RouteDef;
use super::module_resolver::resolve_import_specifier;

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

fn join_route_path(parent: Option<&str>, child: &str) -> String {
    let c = child.trim();
    if c.starts_with('/') {
        return c.to_string();
    }
    match parent.map(str::trim).filter(|p| !p.is_empty()) {
        Some(p) => {
            let p_clean = p.trim_end_matches('/');
            if c.is_empty() {
                if p_clean.is_empty() { "/".to_string() } else { p_clean.to_string() }
            } else {
                format!("{p_clean}/{c}")
            }
        }
        None => format!("/{c}"),
    }
}

/// Extracts component import specifier from:
/// - `resolve => require(['@/pages/x'], resolve)`
/// - `() => import('@/pages/x')`
/// - `React.lazy(() => import('@/pages/x'))`
/// - direct identifier `CouponPage` resolved via `local_imports`
fn extract_component_specifier(
    val_node: Node<'_>,
    src: &[u8],
    local_imports: &HashMap<String, String>,
) -> Option<String> {
    if val_node.kind() == "identifier" {
        let ident = node_text(val_node, src).trim();
        return local_imports.get(ident).cloned();
    }
    // Walk subtree for `import('...')` or `require(['...'])` or `require('...')`
    let mut stack = vec![val_node];
    while let Some(cur) = stack.pop() {
        if cur.kind() == "call_expression" {
            let f = cur
                .child_by_field_name("function")
                .map(|n| node_text(n, src).trim())
                .unwrap_or("");
            if f == "import" || f == "require" {
                if let Some(args) = cur.child_by_field_name("arguments") {
                    let mut acur = args.walk();
                    for ch in args.children(&mut acur) {
                        if ch.kind() == "string" {
                            let s = unquote(node_text(ch, src));
                            if !s.is_empty() {
                                return Some(s);
                            }
                        } else if ch.kind() == "array" {
                            let mut arr = ch.walk();
                            for el in ch.children(&mut arr) {
                                if el.kind() == "string" {
                                    let s = unquote(node_text(el, src));
                                    if !s.is_empty() {
                                        return Some(s);
                                    }
                                }
                            }
                        }
                    }
                }
            }
        }
        let mut cursor = cur.walk();
        for ch in cur.children(&mut cursor) {
            stack.push(ch);
        }
    }
    None
}

fn parse_meta_object(meta_node: Node<'_>, src: &[u8]) -> (Option<String>, bool) {
    let mut title = None;
    let mut hidden = false;
    if meta_node.kind() != "object" {
        return (title, hidden);
    }
    let mut cur = meta_node.walk();
    for ch in meta_node.children(&mut cur) {
        if ch.kind() != "pair" {
            continue;
        }
        let k = ch
            .child_by_field_name("key")
            .map(|n| unquote(node_text(n, src)))
            .unwrap_or_default();
        let Some(v) = ch.child_by_field_name("value") else {
            continue;
        };
        if k == "title" && v.kind() == "string" {
            let t = unquote(node_text(v, src));
            if !t.is_empty() {
                title = Some(t);
            }
        } else if k == "hidden" && node_text(v, src).trim() == "true" {
            hidden = true;
        }
    }
    (title, hidden)
}

/// Parses a single JS/TS route object literal (and any nested `children` array) into `Vec<RouteDef>`.
#[allow(clippy::too_many_arguments)]
pub fn parse_route_object(
    obj_node: Node<'_>,
    src: &[u8],
    router_file: &str,
    repo_dir: &Path,
    aliases: &BTreeMap<String, String>,
    local_imports: &HashMap<String, String>,
    parent_path: Option<&str>,
    parent_title: Option<&str>,
    heuristic: bool,
    out: &mut Vec<RouteDef>,
) {
    if obj_node.kind() != "object" {
        return;
    }
    let mut raw_path: Option<String> = None;
    let mut name: Option<String> = None;
    let mut direct_title: Option<String> = None;
    let mut meta_title: Option<String> = None;
    let mut hidden = false;
    let mut redirect: Option<String> = None;
    let mut comp_spec: Option<String> = None;
    let mut children_node: Option<Node<'_>> = None;

    let mut cur = obj_node.walk();
    for ch in obj_node.children(&mut cur) {
        if ch.kind() != "pair" {
            continue;
        }
        let k = ch
            .child_by_field_name("key")
            .map(|n| unquote(node_text(n, src)))
            .unwrap_or_default();
        let Some(v) = ch.child_by_field_name("value") else {
            continue;
        };
        match k.as_str() {
            "path" if v.kind() == "string" => raw_path = Some(unquote(node_text(v, src))),
            "name" if v.kind() == "string" => {
                let s = unquote(node_text(v, src));
                if !s.is_empty() {
                    name = Some(s);
                }
            }
            "title" if v.kind() == "string" => {
                let s = unquote(node_text(v, src));
                if !s.is_empty() {
                    direct_title = Some(s);
                }
            }
            "meta" => {
                let (mt, mh) = parse_meta_object(v, src);
                if mt.is_some() {
                    meta_title = mt;
                }
                if mh {
                    hidden = true;
                }
            }
            "hidden" => {
                if node_text(v, src).trim() == "true" {
                    hidden = true;
                }
            }
            "redirect" if v.kind() == "string" => redirect = Some(unquote(node_text(v, src))),
            "component" | "element" => {
                comp_spec = extract_component_specifier(v, src, local_imports);
            }
            "children" if v.kind() == "array" => children_node = Some(v),
            _ => {}
        }
    }

    let Some(rpath) = raw_path else {
        return;
    };
    if rpath == "*" || rpath == "/:pathMatch(.*)*" {
        return;
    }

    let full_path = join_route_path(parent_path, &rpath);
    let title = direct_title.or(meta_title);
    let component_file = comp_spec
        .as_deref()
        .and_then(|sp| resolve_import_specifier(repo_dir, router_file, sp, aliases));

    // Emit route if it has a component or children or meaningful path
    if component_file.is_some() || comp_spec.is_some() {
        out.push(RouteDef {
            path: full_path.clone(),
            name,
            title: title.clone(),
            component_specifier: comp_spec,
            component_file,
            router_file: router_file.to_string(),
            line: obj_node.start_position().row + 1,
            hidden,
            redirect,
            parent_path: parent_path.map(String::from),
            parent_title: parent_title.map(String::from),
            heuristic,
        });
    }

    if let Some(ch_arr) = children_node {
        let mut ccur = ch_arr.walk();
        for el in ch_arr.children(&mut ccur) {
            if el.kind() == "object" {
                parse_route_object(
                    el,
                    src,
                    router_file,
                    repo_dir,
                    aliases,
                    local_imports,
                    Some(&full_path),
                    title.as_deref().or(parent_title),
                    heuristic,
                    out,
                );
            }
        }
    }
}
