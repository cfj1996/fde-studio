use regex::Regex;
use std::sync::OnceLock;

use super::project_config::ProjectProfile;
use super::types::{DetectDecision, ExtractorKind, LangRule, LanguageId};

pub const MAX_SOURCE_FILE_BYTES: usize = 2 * 1024 * 1024;

fn jsx_tag_regex() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| {
        Regex::new(r"(?:return\s*\(?\s*<[A-Za-z][A-Za-z0-9_.-]*[\s/>]|<[A-Z][A-Za-z0-9_]*[\s/>])")
            .unwrap()
    })
}

/// Simple glob matcher supporting `*`, `**`, and `?` for user `LangRule` and doc exclusions.
pub fn glob_matches(pattern: &str, path: &str) -> bool {
    let pat = pattern.replace('\\', "/");
    let norm = path.replace('\\', "/");
    let mut regex_str = String::from("^");
    let chars: Vec<char> = pat.chars().collect();
    let mut i = 0;
    while i < chars.len() {
        if chars[i] == '*' && i + 1 < chars.len() && chars[i + 1] == '*' {
            if i + 2 < chars.len() && chars[i + 2] == '/' {
                regex_str.push_str("(?:.*/)?");
                i += 3;
            } else {
                regex_str.push_str(".*");
                i += 2;
            }
        } else if chars[i] == '*' {
            regex_str.push_str("[^/]*");
            i += 1;
        } else if chars[i] == '?' {
            regex_str.push_str("[^/]");
            i += 1;
        } else {
            regex_str.push_str(&regex::escape(&chars[i].to_string()));
            i += 1;
        }
    }
    regex_str.push('$');
    Regex::new(&regex_str)
        .map(|re| re.is_match(&norm))
        .unwrap_or(false)
}

fn is_minified_or_generated(rel_path: &str, text: &str) -> Option<&'static str> {
    let lower = rel_path.to_ascii_lowercase();
    if lower.contains(".min.") || lower.ends_with(".bundle.js") {
        return Some("minified");
    }
    let first_lines: Vec<&str> = text.lines().take(5).collect();
    for line in &first_lines {
        let l = line.to_ascii_lowercase();
        if l.contains("@generated") || l.contains("do not edit") || l.contains("auto-generated") {
            return Some("generated");
        }
    }
    let line_count = text.lines().count().max(1);
    if text.len() > 2048 && (text.len() / line_count) > 500 {
        return Some("minified");
    }
    None
}

fn match_user_rule<'a>(rel_path: &str, rules: &'a [LangRule]) -> Option<&'a LangRule> {
    rules.iter().find(|r| glob_matches(&r.glob, rel_path))
}

/// Four-layer file classifier (research.md R1):
/// 0. Exclusions (>2MB, binary, minified, generated)
/// 1. User rules (`.fde/recognition.json` `langRules`, highest priority)
/// 2. Extension baseline
/// 3. Content refinement (JS with JSX -> `AstTsx`)
/// 4. Project config refinement (`allowJs` / stack) + fallback (`TextFallback` for unknown text files)
pub fn detect_file(
    rel_path: &str,
    bytes: &[u8],
    profile: &ProjectProfile,
) -> DetectDecision {
    let ext = rel_path
        .rsplit('.')
        .next()
        .filter(|_| rel_path.contains('.'))
        .map(|s| s.to_ascii_lowercase())
        .unwrap_or_default();

    if bytes.len() > MAX_SOURCE_FILE_BYTES {
        return DetectDecision {
            language: LanguageId::Unknown,
            extractor: ExtractorKind::None,
            status: "excluded".to_string(),
            reason: "over_2mb".to_string(),
            decided_by: "content".to_string(),
            confidence: 1.0,
        };
    }
    if bytes.contains(&0) {
        return DetectDecision {
            language: LanguageId::Unknown,
            extractor: ExtractorKind::None,
            status: "excluded".to_string(),
            reason: "binary".to_string(),
            decided_by: "content".to_string(),
            confidence: 1.0,
        };
    }

    let text = String::from_utf8_lossy(bytes);

    // Layer 4 (highest priority): explicit user rule overrides
    if let Some(rule) = match_user_rule(rel_path, &profile.lang_rules) {
        let language = LanguageId::from_str_loose(&rule.language);
        let extractor = ExtractorKind::from_str_loose(&rule.extractor);
        let status = match extractor {
            ExtractorKind::None => "excluded",
            ExtractorKind::TextFallback => "text_fallback",
            _ => "parsed",
        };
        return DetectDecision {
            language,
            extractor,
            status: status.to_string(),
            reason: format!("user_rule:{}", rule.glob),
            decided_by: "user_rule".to_string(),
            confidence: 1.0,
        };
    }

    // Minified / generated exclusion
    if let Some(reason) = is_minified_or_generated(rel_path, &text) {
        return DetectDecision {
            language: LanguageId::Unknown,
            extractor: ExtractorKind::None,
            status: "excluded".to_string(),
            reason: reason.to_string(),
            decided_by: "content".to_string(),
            confidence: 0.95,
        };
    }

    // Layer 1: extension baseline
    let (mut language, mut extractor, mut decided_by) = match ext.as_str() {
        "ts" => (LanguageId::TypeScript, ExtractorKind::AstTs, "extension"),
        "tsx" => (LanguageId::Tsx, ExtractorKind::AstTsx, "extension"),
        "js" | "mjs" | "cjs" => (LanguageId::JavaScript, ExtractorKind::AstTs, "extension"),
        "jsx" => (LanguageId::Jsx, ExtractorKind::AstTsx, "extension"),
        "vue" => (LanguageId::VueSfc, ExtractorKind::Sfc, "extension"),
        "svelte" => (LanguageId::SvelteSfc, ExtractorKind::Sfc, "extension"),
        "astro" => (LanguageId::AstroSfc, ExtractorKind::Sfc, "extension"),
        "java" => (LanguageId::Java, ExtractorKind::AstJava, "extension"),
        "go" => (LanguageId::Go, ExtractorKind::AstGo, "extension"),
        "md" => (LanguageId::Markdown, ExtractorKind::None, "extension"),
        "json" => (LanguageId::Json, ExtractorKind::None, "extension"),
        "yaml" | "yml" => (LanguageId::Yaml, ExtractorKind::None, "extension"),
        // Known static assets / styles -> excluded cleanly
        "css" | "scss" | "sass" | "less" | "styl" | "svg" | "png" | "jpg" | "jpeg" | "gif"
        | "ico" | "webp" | "woff" | "woff2" | "ttf" | "eot" | "map" | "lock" => {
            return DetectDecision {
                language: LanguageId::Unknown,
                extractor: ExtractorKind::None,
                status: "excluded".to_string(),
                reason: "asset_or_style".to_string(),
                decided_by: "extension".to_string(),
                confidence: 0.95,
            };
        }
        _ => (LanguageId::Unknown, ExtractorKind::TextFallback, "extension"),
    };

    // Layer 2: content refinement (JS containing JSX -> AstTsx)
    if language == LanguageId::JavaScript && jsx_tag_regex().is_match(&text) {
        language = LanguageId::Jsx;
        extractor = ExtractorKind::AstTsx;
        decided_by = "content";
    }

    // Layer 3: project config refinement
    if language == LanguageId::JavaScript && profile.has_react && !profile.has_vue {
        extractor = ExtractorKind::AstTsx;
        decided_by = "project_config";
    }

    let status = match extractor {
        ExtractorKind::None => "excluded",
        ExtractorKind::TextFallback => "text_fallback",
        _ => "parsed",
    };

    DetectDecision {
        language,
        extractor,
        status: status.to_string(),
        reason: String::new(),
        decided_by: decided_by.to_string(),
        confidence: if status == "parsed" { 0.95 } else { 0.5 },
    }
}
