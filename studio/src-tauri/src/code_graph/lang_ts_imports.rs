use tree_sitter::{Node, Parser};

use crate::recognition::model::FileImport;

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

fn collect_import_names(import_stmt: Node<'_>, src: &[u8]) -> Vec<String> {
    let mut names = Vec::new();
    let mut stack = vec![import_stmt];
    while let Some(cur) = stack.pop() {
        match cur.kind() {
            "import_specifier" => {
                if let Some(n) = cur.child_by_field_name("name") {
                    let s = node_text(n, src).trim();
                    if !s.is_empty() {
                        names.push(s.to_string());
                    }
                }
            }
            "namespace_import" => {
                names.push("*".to_string());
            }
            "import_clause" => {
                let mut c = cur.walk();
                for ch in cur.children(&mut c) {
                    if ch.kind() == "identifier" {
                        names.push("default".to_string());
                    } else {
                        stack.push(ch);
                    }
                }
            }
            _ => {
                let mut c = cur.walk();
                for ch in cur.children(&mut c) {
                    if ch.kind() != "string" {
                        stack.push(ch);
                    }
                }
            }
        }
    }
    if names.is_empty() {
        names.push("*".to_string());
    }
    names
}

/// Extracts all static `import`, dynamic `import()`, CommonJS `require()`, and Vue2 async
/// `require(['@/pages/x'], resolve)` file imports with full specifiers and imported names.
pub fn extract_ts_file_imports(
    source_id: &str,
    file_path: &str,
    content: &str,
    is_tsx: bool,
    line_offset: usize,
) -> Vec<FileImport> {
    let mut parser = Parser::new();
    let lang = if is_tsx {
        tree_sitter_typescript::LANGUAGE_TSX.into()
    } else {
        tree_sitter_typescript::LANGUAGE_TYPESCRIPT.into()
    };
    if parser.set_language(&lang).is_err() {
        return vec![];
    }
    let Some(tree) = parser.parse(content, None) else {
        return vec![];
    };

    let src = content.as_bytes();
    let mut imports = Vec::new();
    let mut stack = vec![tree.root_node()];

    while let Some(node) = stack.pop() {
        match node.kind() {
            "import_statement" | "export_statement" => {
                if let Some(src_node) = node.child_by_field_name("source") {
                    let spec = unquote(node_text(src_node, src));
                    if !spec.is_empty() {
                        let names = if node.kind() == "import_statement" {
                            collect_import_names(node, src)
                        } else {
                            vec!["*".to_string()]
                        };
                        imports.push(FileImport {
                            source_id: source_id.to_string(),
                            from_file: file_path.to_string(),
                            specifier: spec,
                            to_file: None,
                            imported_names: names,
                            kind: "static".to_string(),
                            line: node.start_position().row + 1 + line_offset,
                        });
                    }
                }
            }
            "call_expression" => {
                let func_node = node.child_by_field_name("function");
                let func_txt = func_node
                    .map(|n| node_text(n, src).trim())
                    .unwrap_or("");
                if func_txt == "import" || func_txt == "require" {
                    if let Some(args) = node.child_by_field_name("arguments") {
                        let mut acur = args.walk();
                        let first_arg = args
                            .children(&mut acur)
                            .find(|c| !matches!(c.kind(), "(" | ")" | ","));
                        if let Some(arg) = first_arg {
                            if arg.kind() == "string" {
                                let spec = unquote(node_text(arg, src));
                                if !spec.is_empty() {
                                    imports.push(FileImport {
                                        source_id: source_id.to_string(),
                                        from_file: file_path.to_string(),
                                        specifier: spec,
                                        to_file: None,
                                        imported_names: vec!["default".to_string()],
                                        kind: if func_txt == "import" {
                                            "dynamic_import"
                                        } else {
                                            "require"
                                        }
                                        .to_string(),
                                        line: node.start_position().row + 1 + line_offset,
                                    });
                                }
                            } else if func_txt == "require" && arg.kind() == "array" {
                                let mut arr_cur = arg.walk();
                                for el in arg.children(&mut arr_cur) {
                                    if el.kind() == "string" {
                                        let spec = unquote(node_text(el, src));
                                        if !spec.is_empty() {
                                            imports.push(FileImport {
                                                source_id: source_id.to_string(),
                                                from_file: file_path.to_string(),
                                                specifier: spec,
                                                to_file: None,
                                                imported_names: vec!["default".to_string()],
                                                kind: "require_async".to_string(),
                                                line: node.start_position().row + 1 + line_offset,
                                            });
                                        }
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

    imports
}
