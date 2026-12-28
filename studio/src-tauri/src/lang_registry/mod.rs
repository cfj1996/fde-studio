pub mod detect;
pub mod project_config;
pub mod sfc;
pub mod types;

#[cfg(test)]
mod tests;

pub use detect::{detect_file, glob_matches, MAX_SOURCE_FILE_BYTES};
pub use project_config::{load_project_profile, ProjectProfile};
pub use sfc::{extract_sfc_script_blocks, SfcBlock};
pub use types::{DetectDecision, ExtractorKind, LangRule, LanguageId};
