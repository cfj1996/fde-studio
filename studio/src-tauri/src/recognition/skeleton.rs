use std::collections::{BTreeMap, HashMap, HashSet};

use crate::llm::zh_naming::{has_cjk, translate_business_token};
use crate::map_db::now_rfc3339;

use super::model::{BsgEdge, BsgNode, RouteDef};

fn slugify(raw: &str) -> String {
    let mut out = String::new();
    let mut prev_us = false;
    for ch in raw.chars() {
        if ch.is_ascii_alphanumeric() {
            out.push(ch.to_ascii_lowercase());
            prev_us = false;
        } else if !prev_us && !out.is_empty() {
            out.push('_');
            prev_us = true;
        }
    }
    let trimmed = out.trim_matches('_').to_string();
    if trimmed.is_empty() { "core".to_string() } else { trimmed }
}

fn is_subpage_route(r: &RouteDef) -> bool {
    if r.hidden {
        return true;
    }
    let lower = r.path.to_ascii_lowercase();
    if lower.contains("/:") || lower.contains("/{") {
        return true;
    }
    if let Some(last) = lower.trim_end_matches('/').rsplit('/').next() {
        if matches!(
            last,
            "detail" | "edit" | "add" | "create" | "info" | "view" | "new" | "update"
        ) {
            return true;
        }
    }
    false
}

fn derive_domain(r: &RouteDef) -> (String, String, &'static str, f64) {
    // 1. Nested parent route title
    if let Some(pt) = r.parent_title.as_deref().map(str::trim).filter(|s| !s.is_empty()) {
        return (slugify(pt), pt.to_string(), "route_title", 0.95);
    }
    // 2. Router file name (e.g. `src/router/marketingRouter.js` -> `marketing`)
    let rfile = r.router_file.rsplit('/').next().unwrap_or(&r.router_file);
    let stem = rfile.split('.').next().unwrap_or("");
    let cleaned_router = stem
        .trim_end_matches("Router")
        .trim_end_matches("Routes")
        .trim_end_matches("router")
        .trim_end_matches("routes")
        .trim_matches('_')
        .trim_matches('-');
    if !cleaned_router.is_empty()
        && !matches!(cleaned_router.to_ascii_lowercase().as_str(), "index" | "main" | "app")
    {
        let slug = slugify(cleaned_router);
        if let Some(zh) = translate_business_token(&slug) {
            return (slug, zh.to_string(), "router_file", 0.9);
        }
        return (slug, cleaned_router.to_string(), "router_file", 0.8);
    }
    // 3. First directory under `pages/` or `views/` or `modules/`
    if let Some(comp) = r.component_file.as_deref().or(r.component_specifier.as_deref()) {
        let segs: Vec<&str> = comp
            .split('/')
            .filter(|s| !s.is_empty() && *s != "@" && *s != "src" && *s != "pages" && *s != "views" && *s != "modules")
            .collect();
        if let Some(first) = segs.first() {
            let clean = first.split('.').next().unwrap_or(first);
            let slug = slugify(clean);
            if let Some(zh) = translate_business_token(&slug) {
                return (slug, zh.to_string(), "directory", 0.75);
            }
            return (slug, clean.to_string(), "directory", 0.65);
        }
    }
    ("general".to_string(), "通用模块".to_string(), "lexicon", 0.5)
}

fn derive_module(
    r: &RouteDef,
    dom_slug: &str,
    dom_title: &str,
    dir_index_titles: &HashMap<String, String>,
) -> (String, String, &'static str, f64) {
    if let Some(comp) = r.component_file.as_deref().or(r.component_specifier.as_deref()) {
        let segs: Vec<&str> = comp
            .split('/')
            .filter(|s| !s.is_empty() && *s != "@" && *s != "src" && *s != "pages" && *s != "views" && *s != "modules")
            .collect();
        if segs.len() >= 2 {
            let dir_key = format!("{}/{}", segs[0], segs[1]);
            if let Some(idx_title) = dir_index_titles.get(&dir_key) {
                return (slugify(segs[1]), idx_title.clone(), "route_title", 0.9);
            }
            let slug = slugify(segs[1]);
            if let Some(zh) = translate_business_token(&slug) {
                return (slug, zh.to_string(), "directory", 0.8);
            }
            return (slug, segs[1].to_string(), "directory", 0.65);
        }
    }
    if let Some(pt) = r.parent_title.as_deref().map(str::trim).filter(|s| !s.is_empty()) {
        return (slugify(pt), pt.to_string(), "route_title", 0.9);
    }
    (
        format!("{dom_slug}_default"),
        format!("{dom_title}功能"),
        "lexicon",
        0.55,
    )
}

fn derive_feature_title(r: &RouteDef) -> (String, &'static str, f64) {
    if let Some(t) = r.title.as_deref().map(str::trim).filter(|s| !s.is_empty()) {
        let src = if r.heuristic { "heuristic" } else { "route_title" };
        let conf = if r.heuristic { 0.6 } else { 0.95 };
        return (t.to_string(), src, conf);
    }
    if let Some(n) = r.name.as_deref().map(str::trim).filter(|s| !s.is_empty()) {
        if has_cjk(n) {
            return (n.to_string(), "route_name", 0.85);
        }
        if let Some(zh) = translate_business_token(n) {
            return (zh.to_string(), "lexicon", 0.7);
        }
        return (n.to_string(), "route_name", 0.7);
    }
    let fallback = r
        .path
        .trim_matches('/')
        .rsplit('/')
        .next()
        .unwrap_or("未命名页面");
    (fallback.to_string(), "directory", 0.5)
}

fn component_dir(comp: Option<&str>) -> Option<String> {
    let c = comp?;
    let trimmed = c.trim_start_matches("@/").trim_start_matches("src/");
    trimmed.rsplit_once('/').map(|(d, _)| d.to_string())
}

/// Builds BSG `domain -> module -> feature -> subpage` nodes and `contains` edges from `RouteDef`s.
pub fn build_skeleton_from_routes(
    source_id: &str,
    routes: &[RouteDef],
) -> (Vec<BsgNode>, Vec<BsgEdge>) {
    let now = now_rfc3339();
    let mut dir_index_titles: HashMap<String, String> = HashMap::new();
    for r in routes {
        if let (Some(comp), Some(title)) = (r.component_file.as_deref(), r.title.as_deref()) {
            let lower = comp.to_ascii_lowercase();
            if lower.ends_with("/index.vue") || lower.ends_with("/index.tsx") || lower.ends_with("/index.js") {
                let segs: Vec<&str> = comp
                    .split('/')
                    .filter(|s| !s.is_empty() && *s != "src" && *s != "pages" && *s != "views" && *s != "modules")
                    .collect();
                if segs.len() >= 2 {
                    dir_index_titles.insert(format!("{}/{}", segs[0], segs[1]), title.trim().to_string());
                }
            }
        }
    }

    let (sub_routes, main_routes): (Vec<&RouteDef>, Vec<&RouteDef>) =
        routes.iter().partition(|r| is_subpage_route(r));

    let mut nodes: Vec<BsgNode> = Vec::new();
    let mut edges: Vec<BsgEdge> = Vec::new();
    let mut seen_domains: BTreeMap<String, String> = BTreeMap::new();
    let mut seen_modules: HashSet<String> = HashSet::new();
    let mut features_index: Vec<(String, String, Option<String>)> = Vec::new(); // (feat_key, route_path, comp_dir)

    for r in &main_routes {
        let (dom_slug, dom_title, dom_src, dom_conf) = derive_domain(r);
        let dom_key = format!("{source_id}:dom:{dom_slug}");
        if !seen_domains.contains_key(&dom_key) {
            seen_domains.insert(dom_key.clone(), dom_title.clone());
            nodes.push(BsgNode {
                key: dom_key.clone(),
                kind: "domain".to_string(),
                parent_key: None,
                title: dom_title.clone(),
                title_source: dom_src.to_string(),
                confidence: dom_conf,
                source_id: source_id.to_string(),
                permission_key: None,
                evidence_json: serde_json::json!({ "routerFile": r.router_file }),
                updated_at: now.clone(),
            });
        }

        let (mod_slug, mod_title, mod_src, mod_conf) =
            derive_module(r, &dom_slug, &dom_title, &dir_index_titles);
        let mod_key = format!("{source_id}:mod:{dom_slug}/{mod_slug}");
        if seen_modules.insert(mod_key.clone()) {
            nodes.push(BsgNode {
                key: mod_key.clone(),
                kind: "module".to_string(),
                parent_key: Some(dom_key.clone()),
                title: mod_title,
                title_source: mod_src.to_string(),
                confidence: mod_conf,
                source_id: source_id.to_string(),
                permission_key: None,
                evidence_json: serde_json::json!({ "routerFile": r.router_file }),
                updated_at: now.clone(),
            });
            edges.push(BsgEdge {
                from_key: dom_key.clone(),
                to_key: mod_key.clone(),
                kind: "contains".to_string(),
                confidence: mod_conf,
                evidence_json: serde_json::json!({}),
            });
        }

        let (feat_title, feat_src, feat_conf) = derive_feature_title(r);
        let feat_key = format!("{source_id}:feat:{}", r.path);
        features_index.push((
            feat_key.clone(),
            r.path.clone(),
            component_dir(r.component_file.as_deref()),
        ));
        nodes.push(BsgNode {
            key: feat_key.clone(),
            kind: "feature".to_string(),
            parent_key: Some(mod_key.clone()),
            title: feat_title,
            title_source: feat_src.to_string(),
            confidence: feat_conf,
            source_id: source_id.to_string(),
            permission_key: None,
            evidence_json: serde_json::json!({
                "routePath": r.path,
                "routeName": r.name,
                "routerFile": r.router_file,
                "line": r.line,
                "component": r.component_file,
            }),
            updated_at: now.clone(),
        });
        edges.push(BsgEdge {
            from_key: mod_key,
            to_key: feat_key,
            kind: "contains".to_string(),
            confidence: feat_conf,
            evidence_json: serde_json::json!({}),
        });
    }

    // Merge detail / edit / hidden subpage routes under their owning feature
    for sr in &sub_routes {
        let sr_dir = component_dir(sr.component_file.as_deref());
        let parent_feat = features_index
            .iter()
            .filter(|(_, fpath, _)| sr.path.starts_with(&format!("{}/", fpath.trim_end_matches('/'))))
            .max_by_key(|(_, fpath, _)| fpath.len())
            .or_else(|| {
                sr_dir.as_ref().and_then(|d| {
                    features_index
                        .iter()
                        .find(|(_, _, fdir)| fdir.as_ref() == Some(d))
                })
            })
            .map(|(fk, _, _)| fk.clone());

        if let Some(pfk) = parent_feat {
            let (stitle, ssrc, sconf) = derive_feature_title(sr);
            let sub_key = format!("{source_id}:sub:{}", sr.path);
            nodes.push(BsgNode {
                key: sub_key.clone(),
                kind: "subpage".to_string(),
                parent_key: Some(pfk.clone()),
                title: stitle,
                title_source: ssrc.to_string(),
                confidence: sconf,
                source_id: source_id.to_string(),
                permission_key: None,
                evidence_json: serde_json::json!({
                    "routePath": sr.path,
                    "routerFile": sr.router_file,
                    "line": sr.line,
                    "component": sr.component_file,
                }),
                updated_at: now.clone(),
            });
            edges.push(BsgEdge {
                from_key: pfk,
                to_key: sub_key,
                kind: "contains".to_string(),
                confidence: sconf,
                evidence_json: serde_json::json!({}),
            });
        }
    }

    (nodes, edges)
}
