use serde::{Deserialize, Serialize};

#[derive(Debug, Clone, Copy, Serialize, Deserialize, PartialEq, Eq, Hash)]
#[serde(rename_all = "snake_case")]
pub enum LanguageId {
    TypeScript,
    Tsx,
    JavaScript,
    Jsx,
    VueSfc,
    SvelteSfc,
    AstroSfc,
    Java,
    Go,
    Markdown,
    Json,
    Yaml,
    Unknown,
}

impl LanguageId {
    pub fn as_str(&self) -> &'static str {
        match self {
            Self::TypeScript => "typescript",
            Self::Tsx => "tsx",
            Self::JavaScript => "javascript",
            Self::Jsx => "jsx",
            Self::VueSfc => "vue_sfc",
            Self::SvelteSfc => "svelte_sfc",
            Self::AstroSfc => "astro_sfc",
            Self::Java => "java",
            Self::Go => "go",
            Self::Markdown => "markdown",
            Self::Json => "json",
            Self::Yaml => "yaml",
            Self::Unknown => "unknown",
        }
    }

    pub fn from_str_loose(raw: &str) -> Self {
        match raw.trim().to_ascii_lowercase().as_str() {
            "ts" | "typescript" => Self::TypeScript,
            "tsx" => Self::Tsx,
            "js" | "javascript" | "mjs" | "cjs" => Self::JavaScript,
            "jsx" => Self::Jsx,
            "vue" | "vue_sfc" => Self::VueSfc,
            "svelte" | "svelte_sfc" => Self::SvelteSfc,
            "astro" | "astro_sfc" => Self::AstroSfc,
            "java" => Self::Java,
            "go" | "golang" => Self::Go,
            "md" | "markdown" => Self::Markdown,
            "json" => Self::Json,
            "yaml" | "yml" => Self::Yaml,
            _ => Self::Unknown,
        }
    }
}

#[derive(Debug, Clone, Copy, Serialize, Deserialize, PartialEq, Eq, Hash)]
#[serde(rename_all = "snake_case")]
pub enum ExtractorKind {
    AstTs,
    AstTsx,
    Sfc,
    AstJava,
    AstGo,
    TextFallback,
    None,
}

impl ExtractorKind {
    pub fn as_str(&self) -> &'static str {
        match self {
            Self::AstTs => "ast_ts",
            Self::AstTsx => "ast_tsx",
            Self::Sfc => "sfc",
            Self::AstJava => "ast_java",
            Self::AstGo => "ast_go",
            Self::TextFallback => "text_fallback",
            Self::None => "none",
        }
    }

    pub fn from_str_loose(raw: &str) -> Self {
        match raw.trim().to_ascii_lowercase().as_str() {
            "ast_ts" => Self::AstTs,
            "ast_tsx" => Self::AstTsx,
            "sfc" => Self::Sfc,
            "ast_java" => Self::AstJava,
            "ast_go" => Self::AstGo,
            "text_fallback" => Self::TextFallback,
            _ => Self::None,
        }
    }
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct LangRule {
    pub glob: String,
    pub language: String,
    pub extractor: String,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct DetectDecision {
    pub language: LanguageId,
    pub extractor: ExtractorKind,
    /// "parsed" | "text_fallback" | "excluded" | "failed"
    pub status: String,
    pub reason: String,
    /// "extension" | "content" | "project_config" | "user_rule"
    pub decided_by: String,
    pub confidence: f64,
}
