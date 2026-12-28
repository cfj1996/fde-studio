/// Lightweight state-machine splitter for Single-File Components (`.vue`, `.svelte`, `.astro`).
/// Extracts top-level `<script ...>` blocks with exact 0-based `line_offset` and declared `lang`,
/// safely ignoring `</script>` inside JS strings, template literals, and comments.

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct SfcBlock {
    pub block_kind: String, // "script" | "template"
    pub lang: String,       // "js" | "ts" | "jsx" | "tsx"
    pub is_setup: bool,
    pub content: String,
    /// Number of newlines preceding the first byte of `content` (add to 1-based AST row).
    pub line_offset: usize,
}

fn parse_lang_attr(tag_attrs: &str) -> String {
    let lower = tag_attrs.to_ascii_lowercase();
    for pat in ["lang=\"", "lang='"] {
        if let Some(pos) = lower.find(pat) {
            let quote = pat.chars().last().unwrap();
            let rest = &lower[pos + pat.len()..];
            if let Some(end) = rest.find(quote) {
                let val = rest[..end].trim();
                if !val.is_empty() {
                    return val.to_string();
                }
            }
        }
    }
    "js".to_string()
}

/// Finds the byte offset of the real closing `</script>` tag starting at `body_start`,
/// skipping JS single/double/template strings and `//` or `/* */` comments.
fn find_script_close(bytes: &[u8], body_start: usize) -> Option<usize> {
    let n = bytes.len();
    let mut i = body_start;
    let mut in_single = false;
    let mut in_double = false;
    let mut in_template = false;
    let mut in_line_comment = false;
    let mut in_block_comment = false;

    while i < n {
        let b = bytes[i];
        if in_line_comment {
            if b == b'\n' {
                in_line_comment = false;
            }
            i += 1;
            continue;
        }
        if in_block_comment {
            if b == b'*' && i + 1 < n && bytes[i + 1] == b'/' {
                in_block_comment = false;
                i += 2;
                continue;
            }
            i += 1;
            continue;
        }
        if in_single {
            if b == b'\\' {
                i += 2;
                continue;
            }
            if b == b'\'' || b == b'\n' {
                in_single = false;
            }
            i += 1;
            continue;
        }
        if in_double {
            if b == b'\\' {
                i += 2;
                continue;
            }
            if b == b'"' || b == b'\n' {
                in_double = false;
            }
            i += 1;
            continue;
        }
        if in_template {
            if b == b'\\' {
                i += 2;
                continue;
            }
            if b == b'`' {
                in_template = false;
            }
            i += 1;
            continue;
        }

        if b == b'/' && i + 1 < n {
            if bytes[i + 1] == b'/' {
                in_line_comment = true;
                i += 2;
                continue;
            }
            if bytes[i + 1] == b'*' {
                in_block_comment = true;
                i += 2;
                continue;
            }
        }
        match b {
            b'\'' => {
                in_single = true;
                i += 1;
            }
            b'"' => {
                in_double = true;
                i += 1;
            }
            b'`' => {
                in_template = true;
                i += 1;
            }
            b'<' if i + 9 <= n => {
                let slice = &bytes[i..i + 9];
                if slice.eq_ignore_ascii_case(b"</script>") {
                    return Some(i);
                }
                i += 1;
            }
            _ => i += 1,
        }
    }
    None
}

/// Extracts all top-level `<script ...>...</script>` blocks from an SFC source file.
pub fn extract_sfc_script_blocks(content: &str) -> Vec<SfcBlock> {
    let bytes = content.as_bytes();
    let n = bytes.len();
    let mut blocks = Vec::new();
    let mut i = 0;

    while i < n {
        // Skip HTML comments <!-- ... -->
        if i + 4 <= n && &bytes[i..i + 4] == b"<!--" {
            if let Some(rel_end) = content[i + 4..].find("-->") {
                i = i + 4 + rel_end + 3;
                continue;
            }
            break;
        }
        if bytes[i] == b'<' && i + 7 <= n && bytes[i..i + 7].eq_ignore_ascii_case(b"<script") {
            let next_ch = bytes.get(i + 7).copied().unwrap_or(b' ');
            if next_ch == b'>' || next_ch.is_ascii_whitespace() {
                if let Some(rel_gt) = content[i + 7..].find('>') {
                    let attrs = &content[i + 7..i + 7 + rel_gt];
                    let body_start = i + 7 + rel_gt + 1;
                    // Self-closing <script ... /> has no body
                    if attrs.trim_end().ends_with('/') {
                        i = body_start;
                        continue;
                    }
                    if let Some(close_idx) = find_script_close(bytes, body_start) {
                        let line_offset =
                            bytes[..body_start].iter().filter(|&&c| c == b'\n').count();
                        let lang = parse_lang_attr(attrs);
                        let is_setup = attrs
                            .split_whitespace()
                            .any(|tok| tok.eq_ignore_ascii_case("setup"));
                        blocks.push(SfcBlock {
                            block_kind: "script".to_string(),
                            lang,
                            is_setup,
                            content: content[body_start..close_idx].to_string(),
                            line_offset,
                        });
                        i = close_idx + 9;
                        continue;
                    }
                }
            }
        }
        i += 1;
    }
    blocks
}
