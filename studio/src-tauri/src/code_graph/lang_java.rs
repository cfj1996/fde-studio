use std::collections::HashMap;
use tree_sitter::{Node, Parser};

use super::types::{
    is_noise_method, is_stopword_type, make_edge_id, make_symbol_id, normalize_http_path,
    CodeEdge, CodeSymbol, ParsedFileGraph,
};

fn node_text<'a>(node: Node<'a>, src: &'a [u8]) -> &'a str {
    node.utf8_text(src).unwrap_or("")
}

fn extract_quoted_path(text: &str) -> Option<String> {
    let bytes = text.as_bytes();
    let start = bytes.iter().position(|&b| b == b'"')?;
    let rest = &text[start + 1..];
    let end = rest.as_bytes().iter().position(|&b| b == b'"')?;
    Some(rest[..end].to_string())
}

fn parse_spring_mapping(ann_text: &str) -> Option<(Option<String>, String)> {
    let trimmed = ann_text.trim();
    let method = if trimmed.starts_with("@GetMapping") {
        Some("GET".to_string())
    } else if trimmed.starts_with("@PostMapping") {
        Some("POST".to_string())
    } else if trimmed.starts_with("@PutMapping") {
        Some("PUT".to_string())
    } else if trimmed.starts_with("@DeleteMapping") {
        Some("DELETE".to_string())
    } else if trimmed.starts_with("@PatchMapping") {
        Some("PATCH".to_string())
    } else if trimmed.starts_with("@RequestMapping") {
        if trimmed.contains("RequestMethod.POST") {
            Some("POST".to_string())
        } else if trimmed.contains("RequestMethod.PUT") {
            Some("PUT".to_string())
        } else if trimmed.contains("RequestMethod.DELETE") {
            Some("DELETE".to_string())
        } else if trimmed.contains("RequestMethod.PATCH") {
            Some("PATCH".to_string())
        } else if trimmed.contains("RequestMethod.GET") {
            Some("GET".to_string())
        } else {
            None
        }
    } else {
        return None;
    };
    let path = extract_quoted_path(trimmed).unwrap_or_default();
    Some((method, path))
}

fn join_http_paths(prefix: &str, suffix: &str) -> String {
    let combined = format!("{}/{}", prefix.trim_end_matches('/'), suffix.trim_start_matches('/'));
    normalize_http_path(&combined)
}

fn collect_annotations(node: Node<'_>, src: &[u8]) -> Vec<String> {
    let mut out = Vec::new();
    let mut cursor = node.walk();
    for child in node.children(&mut cursor) {
        if child.kind() == "modifiers" {
            let mut mcur = child.walk();
            for mc in child.children(&mut mcur) {
                if mc.kind() == "annotation" || mc.kind() == "marker_annotation" {
                    out.push(node_text(mc, src).to_string());
                }
            }
        }
    }
    out
}

fn collect_calls_in_body(
    body: Node<'_>,
    src: &[u8],
    source_id: &str,
    file_path: &str,
    from_sym_id: &str,
    class_name: &str,
    field_types: &HashMap<String, String>,
    edges: &mut Vec<CodeEdge>,
) {
    let mut stack = vec![body];
    while let Some(cur) = stack.pop() {
        if cur.kind() == "method_invocation" {
            if let Some(name_node) = cur.child_by_field_name("name") {
                let method_name = node_text(name_node, src).trim();
                if !method_name.is_empty() && !is_noise_method(method_name) {
                    let obj_raw = cur
                        .child_by_field_name("object")
                        .map(|n| node_text(n, src).trim().to_string())
                        .unwrap_or_default();
                    let (qualifier, conf) = if obj_raw.is_empty() || obj_raw == "this" {
                        (Some(class_name.to_string()), "high")
                    } else if let Some(ty) = field_types.get(&obj_raw) {
                        (Some(ty.clone()), "high")
                    } else if obj_raw
                        .chars()
                        .next()
                        .map(|c| c.is_ascii_uppercase())
                        .unwrap_or(false)
                    {
                        (Some(obj_raw.clone()), "high")
                    } else {
                        (None, "low")
                    };
                    let q_str = qualifier.as_deref().unwrap_or("");
                    if !is_stopword_type(q_str) {
                        edges.push(CodeEdge {
                            edge_id: make_edge_id(from_sym_id, "CALLS", q_str, method_name),
                            source_id: source_id.to_string(),
                            file_path: file_path.to_string(),
                            from_symbol_id: from_sym_id.to_string(),
                            to_symbol_id: None,
                            target_name: method_name.to_string(),
                            target_qualifier: qualifier,
                            edge_kind: "CALLS".to_string(),
                            confidence: conf.to_string(),
                            reason: None,
                        });
                    }
                }
            }
        }
        let mut cursor = cur.walk();
        for ch in cur.children(&mut cursor) {
            stack.push(ch);
        }
    }
}

pub fn parse_java_file(source_id: &str, file_path: &str, content: &str) -> ParsedFileGraph {
    let mut parser = Parser::new();
    if parser.set_language(&tree_sitter_java::LANGUAGE.into()).is_err() {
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
        language: "java".to_string(),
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
            "import_declaration" => {
                let raw = node_text(node, src)
                    .trim_start_matches("import")
                    .trim_end_matches(';')
                    .trim();
                if let Some(simple) = raw.rsplit('.').next() {
                    if simple != "*" && !is_stopword_type(simple) {
                        graph.edges.push(CodeEdge {
                            edge_id: make_edge_id(&file_sym_id, "FILE_IMPORTS", "", simple),
                            source_id: source_id.to_string(),
                            file_path: file_path.to_string(),
                            from_symbol_id: file_sym_id.clone(),
                            to_symbol_id: None,
                            target_name: simple.to_string(),
                            target_qualifier: Some(raw.to_string()),
                            edge_kind: "FILE_IMPORTS".to_string(),
                            confidence: "high".to_string(),
                            reason: None,
                        });
                    }
                }
            }
            "class_declaration" | "interface_declaration" => {
                let is_iface = node.kind() == "interface_declaration";
                let class_name = node
                    .child_by_field_name("name")
                    .map(|n| node_text(n, src).trim().to_string())
                    .unwrap_or_default();
                if class_name.is_empty() {
                    continue;
                }
                let class_anns = collect_annotations(node, src);
                let class_prefix = class_anns
                    .iter()
                    .find_map(|a| parse_spring_mapping(a).map(|(_, p)| p))
                    .unwrap_or_default();
                let kind = if is_iface {
                    "interface"
                } else if class_name.ends_with("DTO")
                    || class_name.ends_with("Req")
                    || class_name.ends_with("Request")
                    || class_name.ends_with("Resp")
                {
                    "dto"
                } else if class_name.ends_with("Entity") || class_name.ends_with("DO") {
                    "entity"
                } else {
                    "class"
                };
                let class_sym_id = make_symbol_id(source_id, file_path, &class_name);
                graph.symbols.push(CodeSymbol {
                    symbol_id: class_sym_id.clone(),
                    source_id: source_id.to_string(),
                    file_path: file_path.to_string(),
                    language: "java".to_string(),
                    kind: kind.to_string(),
                    name: class_name.clone(),
                    qualified_name: class_name.clone(),
                    signature: format!("{kind} {class_name}"),
                    http_method: None,
                    http_path: None,
                    start_line: node.start_position().row + 1,
                    end_line: node.end_position().row + 1,
                    in_degree: 0,
                    meta_json: serde_json::json!({ "prefix": class_prefix }),
                });

                // Extract implements / extends edges
                let mut ccur = node.walk();
                for ch in node.children(&mut ccur) {
                    if ch.kind() == "super_interfaces" || ch.kind() == "superclass" {
                        let txt = node_text(ch, src);
                        for tok in txt.split(|c: char| !c.is_ascii_alphanumeric() && c != '_') {
                            if tok.chars().next().map(|c| c.is_ascii_uppercase()).unwrap_or(false)
                                && !is_stopword_type(tok)
                            {
                                graph.edges.push(CodeEdge {
                                    edge_id: make_edge_id(&class_sym_id, "IMPLEMENTS", "", tok),
                                    source_id: source_id.to_string(),
                                    file_path: file_path.to_string(),
                                    from_symbol_id: class_sym_id.clone(),
                                    to_symbol_id: None,
                                    target_name: tok.to_string(),
                                    target_qualifier: None,
                                    edge_kind: "IMPLEMENTS".to_string(),
                                    confidence: "high".to_string(),
                                    reason: None,
                                });
                            }
                        }
                    }
                }

                // Collect field-injected dependency types (`private OrderService orderService;`)
                let mut field_types: HashMap<String, String> = HashMap::new();
                if let Some(body) = node.child_by_field_name("body") {
                    let mut bcur = body.walk();
                    for member in body.children(&mut bcur) {
                        if member.kind() == "field_declaration" {
                            let ty = member
                                .child_by_field_name("type")
                                .map(|n| {
                                    node_text(n, src)
                                        .split('<')
                                        .next()
                                        .unwrap_or("")
                                        .trim()
                                        .to_string()
                                })
                                .unwrap_or_default();
                            if !ty.is_empty() && !is_stopword_type(&ty) {
                                let mut dcur = member.walk();
                                for d in member.children(&mut dcur) {
                                    if d.kind() == "variable_declarator" {
                                        if let Some(vn) = d.child_by_field_name("name") {
                                            field_types.insert(
                                                node_text(vn, src).trim().to_string(),
                                                ty.clone(),
                                            );
                                        }
                                    }
                                }
                            }
                        }
                    }

                    // Extract methods + routes + calls
                    let mut mcur = body.walk();
                    for member in body.children(&mut mcur) {
                        if member.kind() != "method_declaration" {
                            continue;
                        }
                        let mname = member
                            .child_by_field_name("name")
                            .map(|n| node_text(n, src).trim().to_string())
                            .unwrap_or_default();
                        if mname.is_empty() {
                            continue;
                        }
                        let m_anns = collect_annotations(member, src);
                        let mapping = m_anns.iter().find_map(|a| parse_spring_mapping(a));
                        let (http_method, http_path, sym_kind) = match mapping {
                            Some((m, p)) => (
                                Some(m.unwrap_or_else(|| "GET".to_string())),
                                Some(join_http_paths(&class_prefix, &p)),
                                "route",
                            ),
                            None => (None, None, "method"),
                        };
                        let qname = format!("{class_name}.{mname}");
                        let m_sym_id = make_symbol_id(source_id, file_path, &qname);
                        let params_text = member
                            .child_by_field_name("parameters")
                            .map(|n| node_text(n, src).trim())
                            .unwrap_or("()");
                        let ret_text = member
                            .child_by_field_name("type")
                            .map(|n| node_text(n, src).trim())
                            .unwrap_or("void");
                        let sig = format!("{ret_text} {qname}{params_text}");

                        graph.symbols.push(CodeSymbol {
                            symbol_id: m_sym_id.clone(),
                            source_id: source_id.to_string(),
                            file_path: file_path.to_string(),
                            language: "java".to_string(),
                            kind: sym_kind.to_string(),
                            name: mname.clone(),
                            qualified_name: qname,
                            signature: sig.chars().take(240).collect(),
                            http_method: http_method.clone(),
                            http_path: http_path.clone(),
                            start_line: member.start_position().row + 1,
                            end_line: member.end_position().row + 1,
                            in_degree: 0,
                            meta_json: serde_json::json!({ "class": class_name }),
                        });

                        if sym_kind == "route" {
                            graph.edges.push(CodeEdge {
                                edge_id: make_edge_id(&class_sym_id, "EXPOSES_HTTP", "", &mname),
                                source_id: source_id.to_string(),
                                file_path: file_path.to_string(),
                                from_symbol_id: class_sym_id.clone(),
                                to_symbol_id: Some(m_sym_id.clone()),
                                target_name: mname.clone(),
                                target_qualifier: Some(class_name.clone()),
                                edge_kind: "EXPOSES_HTTP".to_string(),
                                confidence: "high".to_string(),
                                reason: None,
                            });
                        }

                        // Parameter / return type references
                        for tok in format!("{ret_text} {params_text}")
                            .split(|c: char| !c.is_ascii_alphanumeric() && c != '_')
                        {
                            if tok.len() >= 3
                                && tok.chars().next().map(|c| c.is_ascii_uppercase()).unwrap_or(false)
                                && !is_stopword_type(tok)
                            {
                                graph.edges.push(CodeEdge {
                                    edge_id: make_edge_id(&m_sym_id, "METHOD_USES_TYPE", "", tok),
                                    source_id: source_id.to_string(),
                                    file_path: file_path.to_string(),
                                    from_symbol_id: m_sym_id.clone(),
                                    to_symbol_id: None,
                                    target_name: tok.to_string(),
                                    target_qualifier: None,
                                    edge_kind: "METHOD_USES_TYPE".to_string(),
                                    confidence: "high".to_string(),
                                    reason: None,
                                });
                            }
                        }

                        if let Some(mbody) = member.child_by_field_name("body") {
                            collect_calls_in_body(
                                mbody,
                                src,
                                source_id,
                                file_path,
                                &m_sym_id,
                                &class_name,
                                &field_types,
                                &mut graph.edges,
                            );
                        }
                    }
                }
            }
            _ => {
                let mut cursor = node.walk();
                for child in node.children(&mut cursor) {
                    stack.push(child);
                }
            }
        }
    }

    graph
}
