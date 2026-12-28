use tree_sitter::{Node, Parser};

use super::types::{
    is_noise_method, is_stopword_type, make_edge_id, make_symbol_id, normalize_http_path,
    CodeEdge, CodeSymbol, ParsedFileGraph,
};

fn node_text<'a>(node: Node<'a>, src: &'a [u8]) -> &'a str {
    node.utf8_text(src).unwrap_or("")
}

fn unquote_js_str(raw: &str) -> String {
    raw.trim()
        .trim_matches('\'')
        .trim_matches('"')
        .trim_matches('`')
        .to_string()
}

fn parse_nest_decorator(text: &str) -> Option<(Option<String>, String)> {
    let trimmed = text.trim();
    let method = if trimmed.starts_with("@Get") {
        Some("GET".to_string())
    } else if trimmed.starts_with("@Post") {
        Some("POST".to_string())
    } else if trimmed.starts_with("@Put") {
        Some("PUT".to_string())
    } else if trimmed.starts_with("@Delete") {
        Some("DELETE".to_string())
    } else if trimmed.starts_with("@Patch") {
        Some("PATCH".to_string())
    } else if trimmed.starts_with("@Controller") {
        None
    } else {
        return None;
    };
    let path = trimmed
        .split('(')
        .nth(1)
        .and_then(|rest| rest.split(')').next())
        .map(unquote_js_str)
        .unwrap_or_default();
    Some((method, path))
}

fn collect_ts_calls_and_routes(
    scope: Node<'_>,
    src: &[u8],
    source_id: &str,
    file_path: &str,
    from_sym_id: &str,
    class_name: Option<&str>,
    symbols: &mut Vec<CodeSymbol>,
    edges: &mut Vec<CodeEdge>,
) {
    let mut stack = vec![scope];
    while let Some(cur) = stack.pop() {
        if cur.kind() == "call_expression" {
            let func_txt = cur
                .child_by_field_name("function")
                .map(|n| node_text(n, src).trim().to_string())
                .unwrap_or_default();
            let method_part = func_txt.rsplit('.').next().unwrap_or(&func_txt);
            let lower_m = method_part.to_ascii_lowercase();

            if matches!(lower_m.as_str(), "get" | "post" | "put" | "patch" | "delete")
                && (func_txt.contains("router.")
                    || func_txt.contains("app.")
                    || func_txt.contains("fastify."))
            {
                if let Some(args) = cur.child_by_field_name("arguments") {
                    let mut acur = args.walk();
                    let arg_nodes: Vec<Node<'_>> = args
                        .children(&mut acur)
                        .filter(|c| !matches!(c.kind(), "(" | ")" | ","))
                        .collect();
                    if let Some(first) = arg_nodes.first() {
                        let raw_path = unquote_js_str(node_text(*first, src));
                        if raw_path.starts_with('/') {
                            let hm = lower_m.to_ascii_uppercase();
                            let hp = normalize_http_path(&raw_path);
                            let qname = format!("route:{hm}:{hp}");
                            let r_sym_id = make_symbol_id(source_id, file_path, &qname);
                            symbols.push(CodeSymbol {
                                symbol_id: r_sym_id.clone(),
                                source_id: source_id.to_string(),
                                file_path: file_path.to_string(),
                                language: "typescript".to_string(),
                                kind: "route".to_string(),
                                name: format!("{hm} {hp}"),
                                qualified_name: qname,
                                signature: format!("{hm} {hp}"),
                                http_method: Some(hm),
                                http_path: Some(hp),
                                start_line: cur.start_position().row + 1,
                                end_line: cur.end_position().row + 1,
                                in_degree: 0,
                                meta_json: serde_json::json!({}),
                            });
                            if let Some(handler) = arg_nodes.last() {
                                let htxt = node_text(*handler, src).trim();
                                let target = htxt.rsplit('.').next().unwrap_or(htxt);
                                if target.chars().all(|c| c.is_ascii_alphanumeric() || c == '_')
                                    && !target.is_empty()
                                    && !is_noise_method(target)
                                {
                                    edges.push(CodeEdge {
                                        edge_id: make_edge_id(&r_sym_id, "EXPOSES_HTTP", "", target),
                                        source_id: source_id.to_string(),
                                        file_path: file_path.to_string(),
                                        from_symbol_id: r_sym_id,
                                        to_symbol_id: None,
                                        target_name: target.to_string(),
                                        target_qualifier: None,
                                        edge_kind: "EXPOSES_HTTP".to_string(),
                                        confidence: "high".to_string(),
                                        reason: None,
                                    });
                                }
                            }
                        }
                    }
                }
            } else if !method_part.is_empty() && !is_noise_method(method_part) {
                let (qual, conf) = if func_txt.starts_with("this.") {
                    (class_name.map(String::from), "high")
                } else if func_txt.contains('.') {
                    let q = func_txt.rsplit_once('.').map(|(a, _)| a.trim()).unwrap_or("");
                    (Some(q.to_string()), "low")
                } else {
                    (None, "high")
                };
                edges.push(CodeEdge {
                    edge_id: make_edge_id(
                        from_sym_id,
                        "CALLS",
                        qual.as_deref().unwrap_or(""),
                        method_part,
                    ),
                    source_id: source_id.to_string(),
                    file_path: file_path.to_string(),
                    from_symbol_id: from_sym_id.to_string(),
                    to_symbol_id: None,
                    target_name: method_part.to_string(),
                    target_qualifier: qual,
                    edge_kind: "CALLS".to_string(),
                    confidence: conf.to_string(),
                    reason: None,
                });
            }
        }
        let mut cursor = cur.walk();
        for ch in cur.children(&mut cursor) {
            stack.push(ch);
        }
    }
}

pub fn parse_ts_file(source_id: &str, file_path: &str, content: &str, is_tsx: bool) -> ParsedFileGraph {
    let mut parser = Parser::new();
    let lang = if is_tsx {
        tree_sitter_typescript::LANGUAGE_TSX.into()
    } else {
        tree_sitter_typescript::LANGUAGE_TYPESCRIPT.into()
    };
    if parser.set_language(&lang).is_err() {
        return ParsedFileGraph::default();
    }
    let Some(tree) = parser.parse(content, None) else {
        return ParsedFileGraph::default();
    };
    let src = content.as_bytes();
    let root = tree.root_node();
    let mut graph = ParsedFileGraph::default();

    let file_sym_id = make_symbol_id(source_id, file_path, file_path);
    graph.symbols.push(CodeSymbol {
        symbol_id: file_sym_id.clone(),
        source_id: source_id.to_string(),
        file_path: file_path.to_string(),
        language: "typescript".to_string(),
        kind: "file".to_string(),
        name: file_path.rsplit('/').next().unwrap_or(file_path).to_string(),
        qualified_name: file_path.to_string(),
        signature: String::new(),
        http_method: None,
        http_path: None,
        start_line: 1,
        end_line: content.lines().count().max(1),
        in_degree: 0,
        meta_json: serde_json::json!({}),
    });

    let mut stack = vec![root];
    while let Some(node) = stack.pop() {
        match node.kind() {
            "import_statement" => {
                if let Some(src_node) = node.child_by_field_name("source") {
                    let mod_path = unquote_js_str(node_text(src_node, src));
                    if mod_path.starts_with('.') {
                        let target = mod_path.rsplit('/').next().unwrap_or(&mod_path);
                        graph.edges.push(CodeEdge {
                            edge_id: make_edge_id(&file_sym_id, "FILE_IMPORTS", "", target),
                            source_id: source_id.to_string(),
                            file_path: file_path.to_string(),
                            from_symbol_id: file_sym_id.clone(),
                            to_symbol_id: None,
                            target_name: target.to_string(),
                            target_qualifier: Some(mod_path),
                            edge_kind: "FILE_IMPORTS".to_string(),
                            confidence: "high".to_string(),
                            reason: None,
                        });
                    }
                }
            }
            "interface_declaration" => {
                let name = node
                    .child_by_field_name("name")
                    .map(|n| node_text(n, src).trim().to_string())
                    .unwrap_or_default();
                if !name.is_empty() && !is_stopword_type(&name) {
                    graph.symbols.push(CodeSymbol {
                        symbol_id: make_symbol_id(source_id, file_path, &name),
                        source_id: source_id.to_string(),
                        file_path: file_path.to_string(),
                        language: "typescript".to_string(),
                        kind: "interface".to_string(),
                        name: name.clone(),
                        qualified_name: name.clone(),
                        signature: format!("interface {name}"),
                        http_method: None,
                        http_path: None,
                        start_line: node.start_position().row + 1,
                        end_line: node.end_position().row + 1,
                        in_degree: 0,
                        meta_json: serde_json::json!({}),
                    });
                }
            }
            "class_declaration" => {
                let cname = node
                    .child_by_field_name("name")
                    .map(|n| node_text(n, src).trim().to_string())
                    .unwrap_or_default();
                if cname.is_empty() {
                    continue;
                }
                let mut prefix = String::new();
                let mut ccur = node.walk();
                for ch in node.children(&mut ccur) {
                    if ch.kind() == "decorator" {
                        if let Some((None, p)) = parse_nest_decorator(node_text(ch, src)) {
                            prefix = p;
                        }
                    }
                }
                if prefix.is_empty() {
                    if let Some(parent) = node.parent() {
                        if parent.kind() == "export_statement" {
                            let mut pcur = parent.walk();
                            for pch in parent.children(&mut pcur) {
                                if pch.kind() == "decorator" {
                                    if let Some((None, p)) = parse_nest_decorator(node_text(pch, src)) {
                                        prefix = p;
                                    }
                                }
                            }
                        }
                    }
                }
                let c_sym_id = make_symbol_id(source_id, file_path, &cname);
                graph.symbols.push(CodeSymbol {
                    symbol_id: c_sym_id.clone(),
                    source_id: source_id.to_string(),
                    file_path: file_path.to_string(),
                    language: "typescript".to_string(),
                    kind: "class".to_string(),
                    name: cname.clone(),
                    qualified_name: cname.clone(),
                    signature: format!("class {cname}"),
                    http_method: None,
                    http_path: None,
                    start_line: node.start_position().row + 1,
                    end_line: node.end_position().row + 1,
                    in_degree: 0,
                    meta_json: serde_json::json!({}),
                });
                if let Some(body) = node.child_by_field_name("body") {
                    let mut mcur = body.walk();
                    let mut pending_route: Option<(String, String)> = None;
                    for member in body.children(&mut mcur) {
                        if member.kind() == "decorator" {
                            if let Some((Some(m), p)) = parse_nest_decorator(node_text(member, src)) {
                                pending_route = Some((m, p));
                            }
                            continue;
                        }
                        if member.kind() == "method_definition" {
                            let mname = member
                                .child_by_field_name("name")
                                .map(|n| node_text(n, src).trim().to_string())
                                .unwrap_or_default();
                            if mname.is_empty() || mname == "constructor" {
                                pending_route = None;
                                continue;
                            }
                            let mut dec_route = pending_route.take();
                            if dec_route.is_none() {
                                let mut dcur = member.walk();
                                for d in member.children(&mut dcur) {
                                    if d.kind() == "decorator" {
                                        if let Some((Some(m), p)) =
                                            parse_nest_decorator(node_text(d, src))
                                        {
                                            dec_route = Some((m, p));
                                        }
                                    }
                                }
                            }
                            let (hm, hp, skind) = match dec_route {
                                Some((m, p)) => (
                                    Some(m),
                                    Some(normalize_http_path(&format!("{prefix}/{p}"))),
                                    "route",
                                ),
                                None => (None, None, "method"),
                            };
                            let qname = format!("{cname}.{mname}");
                            let m_sym_id = make_symbol_id(source_id, file_path, &qname);
                            graph.symbols.push(CodeSymbol {
                                symbol_id: m_sym_id.clone(),
                                source_id: source_id.to_string(),
                                file_path: file_path.to_string(),
                                language: "typescript".to_string(),
                                kind: skind.to_string(),
                                name: mname,
                                qualified_name: qname.clone(),
                                signature: node_text(member, src)
                                    .lines()
                                    .next()
                                    .unwrap_or(&qname)
                                    .trim()
                                    .chars()
                                    .take(240)
                                    .collect(),
                                http_method: hm,
                                http_path: hp,
                                start_line: member.start_position().row + 1,
                                end_line: member.end_position().row + 1,
                                in_degree: 0,
                                meta_json: serde_json::json!({}),
                            });
                            if let Some(mbody) = member.child_by_field_name("body") {
                                collect_ts_calls_and_routes(
                                    mbody,
                                    src,
                                    source_id,
                                    file_path,
                                    &m_sym_id,
                                    Some(&cname),
                                    &mut graph.symbols,
                                    &mut graph.edges,
                                );
                            }
                        }
                    }
                }
            }
            "function_declaration" => {
                let fname = node
                    .child_by_field_name("name")
                    .map(|n| node_text(n, src).trim().to_string())
                    .unwrap_or_default();
                if !fname.is_empty() {
                    let sym_id = make_symbol_id(source_id, file_path, &fname);
                    graph.symbols.push(CodeSymbol {
                        symbol_id: sym_id.clone(),
                        source_id: source_id.to_string(),
                        file_path: file_path.to_string(),
                        language: "typescript".to_string(),
                        kind: "function".to_string(),
                        name: fname.clone(),
                        qualified_name: fname.clone(),
                        signature: node_text(node, src)
                            .lines()
                            .next()
                            .unwrap_or(&fname)
                            .trim()
                            .chars()
                            .take(240)
                            .collect(),
                        http_method: None,
                        http_path: None,
                        start_line: node.start_position().row + 1,
                        end_line: node.end_position().row + 1,
                        in_degree: 0,
                        meta_json: serde_json::json!({}),
                    });
                    if let Some(body) = node.child_by_field_name("body") {
                        collect_ts_calls_and_routes(
                            body,
                            src,
                            source_id,
                            file_path,
                            &sym_id,
                            None,
                            &mut graph.symbols,
                            &mut graph.edges,
                        );
                    }
                }
            }
            "expression_statement" => {
                collect_ts_calls_and_routes(
                    node,
                    src,
                    source_id,
                    file_path,
                    &file_sym_id,
                    None,
                    &mut graph.symbols,
                    &mut graph.edges,
                );
            }
            _ => {
                let mut cursor = node.walk();
                for ch in node.children(&mut cursor) {
                    stack.push(ch);
                }
            }
        }
    }

    graph
}
