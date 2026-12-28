use tree_sitter::{Node, Parser};

use super::types::{
    is_noise_method, is_stopword_type, make_edge_id, make_symbol_id, normalize_http_path,
    CodeEdge, CodeSymbol, ParsedFileGraph,
};

fn node_text<'a>(node: Node<'a>, src: &'a [u8]) -> &'a str {
    node.utf8_text(src).unwrap_or("")
}

fn parse_go_route_literal(raw: &str) -> (String, String) {
    let trimmed = raw.trim().trim_matches('"').trim_matches('`');
    let mut parts = trimmed.split_whitespace();
    if let (Some(first), Some(second)) = (parts.next(), parts.next()) {
        if matches!(first, "GET" | "POST" | "PUT" | "PATCH" | "DELETE" | "HEAD") {
            return (first.to_string(), normalize_http_path(second));
        }
    }
    ("GET".to_string(), normalize_http_path(trimmed))
}

fn collect_go_calls_and_routes(
    body: Node<'_>,
    src: &[u8],
    source_id: &str,
    file_path: &str,
    from_sym_id: &str,
    recv_type: Option<&str>,
    symbols: &mut Vec<CodeSymbol>,
    edges: &mut Vec<CodeEdge>,
) {
    let mut stack = vec![body];
    while let Some(cur) = stack.pop() {
        if cur.kind() == "call_expression" {
            let func_txt = cur
                .child_by_field_name("function")
                .map(|n| node_text(n, src).trim().to_string())
                .unwrap_or_default();
            let args_node = cur.child_by_field_name("arguments");
            let method_part = func_txt.rsplit('.').next().unwrap_or(&func_txt);

            // Detect HTTP route registration: mux.Handle("POST /path", h) / r.GET("/path", h)
            if matches!(
                method_part,
                "Handle" | "HandleFunc" | "GET" | "POST" | "PUT" | "PATCH" | "DELETE"
            ) {
                if let Some(args) = args_node {
                    let mut acur = args.walk();
                    let arg_nodes: Vec<Node<'_>> = args
                        .children(&mut acur)
                        .filter(|c| !matches!(c.kind(), "(" | ")" | ","))
                        .collect();
                    if let Some(first_arg) = arg_nodes.first() {
                        let first_txt = node_text(*first_arg, src);
                        if first_txt.starts_with('"') || first_txt.starts_with('`') {
                            let (mut hm, hp) = parse_go_route_literal(first_txt);
                            if matches!(method_part, "GET" | "POST" | "PUT" | "PATCH" | "DELETE") {
                                hm = method_part.to_string();
                            }
                            let handler_name = arg_nodes
                                .get(1)
                                .map(|n| node_text(*n, src).trim().to_string())
                                .unwrap_or_else(|| format!("{hm} {hp}"));
                            let qname = format!("route:{hm}:{hp}");
                            let r_sym_id = make_symbol_id(source_id, file_path, &qname);
                            symbols.push(CodeSymbol {
                                symbol_id: r_sym_id.clone(),
                                source_id: source_id.to_string(),
                                file_path: file_path.to_string(),
                                language: "go".to_string(),
                                kind: "route".to_string(),
                                name: format!("{hm} {hp}"),
                                qualified_name: qname,
                                signature: format!("{hm} {hp} -> {handler_name}"),
                                http_method: Some(hm),
                                http_path: Some(hp),
                                start_line: cur.start_position().row + 1,
                                end_line: cur.end_position().row + 1,
                                in_degree: 0,
                                meta_json: serde_json::json!({ "handler": handler_name }),
                            });
                            let target_fn = handler_name
                                .rsplit('.')
                                .next()
                                .unwrap_or(&handler_name)
                                .trim_end_matches(')')
                                .split('(')
                                .next()
                                .unwrap_or("")
                                .trim();
                            if !target_fn.is_empty() && !is_noise_method(target_fn) {
                                edges.push(CodeEdge {
                                    edge_id: make_edge_id(&r_sym_id, "EXPOSES_HTTP", "", target_fn),
                                    source_id: source_id.to_string(),
                                    file_path: file_path.to_string(),
                                    from_symbol_id: r_sym_id,
                                    to_symbol_id: None,
                                    target_name: target_fn.to_string(),
                                    target_qualifier: recv_type.map(String::from),
                                    edge_kind: "EXPOSES_HTTP".to_string(),
                                    confidence: "high".to_string(),
                                    reason: None,
                                });
                            }
                        }
                    }
                }
            } else if !method_part.is_empty() && !is_noise_method(method_part) {
                let (qualifier, conf) = if func_txt.contains('.') {
                    let q = func_txt.rsplit_once('.').map(|(a, _)| a.trim()).unwrap_or("");
                    if q.ends_with('s') || q == "a" || q == "s" {
                        (recv_type.map(String::from), if recv_type.is_some() { "high" } else { "low" })
                    } else {
                        (Some(q.to_string()), "low")
                    }
                } else {
                    (None, "high")
                };
                edges.push(CodeEdge {
                    edge_id: make_edge_id(
                        from_sym_id,
                        "CALLS",
                        qualifier.as_deref().unwrap_or(""),
                        method_part,
                    ),
                    source_id: source_id.to_string(),
                    file_path: file_path.to_string(),
                    from_symbol_id: from_sym_id.to_string(),
                    to_symbol_id: None,
                    target_name: method_part.to_string(),
                    target_qualifier: qualifier,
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

pub fn parse_go_file(source_id: &str, file_path: &str, content: &str) -> ParsedFileGraph {
    let mut parser = Parser::new();
    if parser.set_language(&tree_sitter_go::LANGUAGE.into()).is_err() {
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
        language: "go".to_string(),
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

    let mut cursor = root.walk();
    for node in root.children(&mut cursor) {
        match node.kind() {
            "type_declaration" => {
                let mut tcur = node.walk();
                for spec in node.children(&mut tcur) {
                    if spec.kind() == "type_spec" {
                        let name = spec
                            .child_by_field_name("name")
                            .map(|n| node_text(n, src).trim().to_string())
                            .unwrap_or_default();
                        let type_kind = spec
                            .child_by_field_name("type")
                            .map(|n| n.kind())
                            .unwrap_or("struct_type");
                        if !name.is_empty() && !is_stopword_type(&name) {
                            let kind = if type_kind == "interface_type" {
                                "interface"
                            } else {
                                "struct"
                            };
                            graph.symbols.push(CodeSymbol {
                                symbol_id: make_symbol_id(source_id, file_path, &name),
                                source_id: source_id.to_string(),
                                file_path: file_path.to_string(),
                                language: "go".to_string(),
                                kind: kind.to_string(),
                                name: name.clone(),
                                qualified_name: name.clone(),
                                signature: format!("type {name} {kind}"),
                                http_method: None,
                                http_path: None,
                                start_line: spec.start_position().row + 1,
                                end_line: spec.end_position().row + 1,
                                in_degree: 0,
                                meta_json: serde_json::json!({}),
                            });
                        }
                    }
                }
            }
            "function_declaration" | "method_declaration" => {
                let fname = node
                    .child_by_field_name("name")
                    .map(|n| node_text(n, src).trim().to_string())
                    .unwrap_or_default();
                if fname.is_empty() {
                    continue;
                }
                let recv_type = node.child_by_field_name("receiver").and_then(|r| {
                    node_text(r, src)
                        .split(|c: char| !c.is_ascii_alphanumeric() && c != '_')
                        .filter(|s| s.chars().next().map(|c| c.is_ascii_uppercase()).unwrap_or(false))
                        .last()
                        .map(String::from)
                });
                let qname = match &recv_type {
                    Some(rt) => format!("{rt}.{fname}"),
                    None => fname.clone(),
                };
                let sym_id = make_symbol_id(source_id, file_path, &qname);
                let sig_head: String = node_text(node, src)
                    .lines()
                    .next()
                    .unwrap_or(&qname)
                    .trim()
                    .chars()
                    .take(240)
                    .collect();
                graph.symbols.push(CodeSymbol {
                    symbol_id: sym_id.clone(),
                    source_id: source_id.to_string(),
                    file_path: file_path.to_string(),
                    language: "go".to_string(),
                    kind: if recv_type.is_some() { "method" } else { "function" }.to_string(),
                    name: fname,
                    qualified_name: qname,
                    signature: sig_head,
                    http_method: None,
                    http_path: None,
                    start_line: node.start_position().row + 1,
                    end_line: node.end_position().row + 1,
                    in_degree: 0,
                    meta_json: serde_json::json!({}),
                });
                if let Some(body) = node.child_by_field_name("body") {
                    collect_go_calls_and_routes(
                        body,
                        src,
                        source_id,
                        file_path,
                        &sym_id,
                        recv_type.as_deref(),
                        &mut graph.symbols,
                        &mut graph.edges,
                    );
                }
            }
            _ => {}
        }
    }

    graph
}
