use regex::Regex;
use std::collections::BTreeMap;
use std::fs;
use std::path::Path;

use super::types::LangRule;

#[derive(Debug, Clone, Default)]
pub struct ProjectProfile {
    pub has_vue: bool,
    pub has_vue_router: bool,
    pub has_react: bool,
    pub has_react_router: bool,
    pub allow_js: bool,
    pub aliases: BTreeMap<String, String>,
    pub entry_candidates: Vec<String>,
    pub lang_rules: Vec<LangRule>,
}

fn strip_json_comments(raw: &str) -> String {
    let mut out = String::with_capacity(raw.len());
    for line in raw.lines() {
        let trimmed = line.trim_start();
        if trimmed.starts_with("//") {
            continue;
        }
        out.push_str(line);
        out.push('\n');
    }
    out
}

fn load_package_json(repo_dir: &Path, profile: &mut ProjectProfile) {
    let Ok(raw) = fs::read_to_string(repo_dir.join("package.json")) else {
        return;
    };
    let Ok(val) = serde_json::from_str::<serde_json::Value>(&raw) else {
        return;
    };
    let has_dep = |name: &str| {
        val.get("dependencies")
            .and_then(|d| d.get(name))
            .is_some()
            || val
                .get("devDependencies")
                .and_then(|d| d.get(name))
                .is_some()
    };
    profile.has_vue = has_dep("vue");
    profile.has_vue_router = has_dep("vue-router");
    profile.has_react = has_dep("react");
    profile.has_react_router = has_dep("react-router") || has_dep("react-router-dom");
}

fn load_ts_js_config(repo_dir: &Path, profile: &mut ProjectProfile) {
    for cfg in ["tsconfig.json", "jsconfig.json"] {
        let Ok(raw) = fs::read_to_string(repo_dir.join(cfg)) else {
            continue;
        };
        let Ok(val) = serde_json::from_str::<serde_json::Value>(&strip_json_comments(&raw)) else {
            continue;
        };
        if val
            .pointer("/compilerOptions/allowJs")
            .and_then(|v| v.as_bool())
            == Some(true)
        {
            profile.allow_js = true;
        }
        if let Some(paths) = val
            .pointer("/compilerOptions/paths")
            .and_then(|v| v.as_object())
        {
            for (k, v) in paths {
                let key = k.trim_end_matches("/*").trim_end_matches('/').to_string();
                if let Some(first) = v.as_array().and_then(|a| a.first()).and_then(|x| x.as_str()) {
                    let target = first
                        .trim_start_matches("./")
                        .trim_end_matches("/*")
                        .trim_end_matches('/')
                        .to_string();
                    if !key.is_empty() && !target.is_empty() && !target.contains("..") {
                        profile.aliases.entry(key).or_insert(target);
                    }
                }
            }
        }
    }
}

fn load_bundler_config(repo_dir: &Path, profile: &mut ProjectProfile) {
    let alias_re = Regex::new(
        r#"['"]([@~][^'"]*)['"]\s*:\s*(?:path\.)?resolve\(\s*__dirname\s*,\s*['"]([^'"]+)['"]"#,
    )
    .unwrap();
    let simple_alias_re = Regex::new(r#"['"]([@~][^'"]*)['"]\s*:\s*['"]\.?/([^'"]+)['"]"#).unwrap();
    let entry_re = Regex::new(r#"entry\s*:\s*['"]([^'"]+)['"]"#).unwrap();

    for cfg in ["vue.config.js", "vite.config.ts", "vite.config.js"] {
        let Ok(raw) = fs::read_to_string(repo_dir.join(cfg)) else {
            continue;
        };
        for cap in alias_re.captures_iter(&raw) {
            let k = cap[1].trim_end_matches('/').to_string();
            let v = cap[2].trim_start_matches("./").trim_end_matches('/').to_string();
            if !v.contains("..") {
                profile.aliases.insert(k, v);
            }
        }
        for cap in simple_alias_re.captures_iter(&raw) {
            let k = cap[1].trim_end_matches('/').to_string();
            let v = cap[2].trim_start_matches("./").trim_end_matches('/').to_string();
            if !v.contains("..") {
                profile.aliases.entry(k).or_insert(v);
            }
        }
        for cap in entry_re.captures_iter(&raw) {
            let e = cap[1].trim_start_matches("./").to_string();
            if !e.contains("..") && !profile.entry_candidates.contains(&e) {
                profile.entry_candidates.push(e);
            }
        }
    }

    // Check index.html <script type="module" src="...">
    for html in ["index.html", "public/index.html"] {
        let Ok(raw) = fs::read_to_string(repo_dir.join(html)) else {
            continue;
        };
        let scr_re = Regex::new(r#"<script[^>]+src=['"]([^'"]+)['"]"#).unwrap();
        for cap in scr_re.captures_iter(&raw) {
            let src = cap[1].trim_start_matches('/').trim_start_matches("./");
            if src.starts_with("src/") && !profile.entry_candidates.contains(&src.to_string()) {
                profile.entry_candidates.push(src.to_string());
            }
        }
    }
}

pub fn load_project_profile(
    repo_dir: &Path,
    user_aliases: &BTreeMap<String, String>,
    user_entries: &[String],
    user_lang_rules: &[LangRule],
) -> ProjectProfile {
    let mut profile = ProjectProfile::default();
    load_package_json(repo_dir, &mut profile);
    load_ts_js_config(repo_dir, &mut profile);
    load_bundler_config(repo_dir, &mut profile);

    // Default `@` -> `src` when `src/` exists
    if repo_dir.join("src").is_dir() {
        profile
            .aliases
            .entry("@".to_string())
            .or_insert_with(|| "src".to_string());
    }

    // User aliases override project config
    for (k, v) in user_aliases {
        let clean_v = v.trim_start_matches("./").trim_end_matches('/').to_string();
        if !clean_v.contains("..") && !clean_v.starts_with('/') {
            profile
                .aliases
                .insert(k.trim_end_matches('/').to_string(), clean_v);
        }
    }

    // User entry files come first
    let mut entries: Vec<String> = user_entries
        .iter()
        .map(|s| s.trim_start_matches("./").to_string())
        .filter(|s| !s.is_empty() && !s.contains(".."))
        .collect();
    for e in profile.entry_candidates {
        if !entries.contains(&e) {
            entries.push(e);
        }
    }
    for std_entry in [
        "src/main.ts",
        "src/main.js",
        "src/index.tsx",
        "src/index.ts",
        "src/index.jsx",
        "src/index.js",
    ] {
        if repo_dir.join(std_entry).is_file() && !entries.contains(&std_entry.to_string()) {
            entries.push(std_entry.to_string());
        }
    }
    profile.entry_candidates = entries;
    profile.lang_rules = user_lang_rules.to_vec();
    profile
}
