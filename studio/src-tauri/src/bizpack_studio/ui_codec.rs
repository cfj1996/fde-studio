use serde::{Deserialize, Serialize};
use serde_yaml::Value as YamlValue;
use std::fs;
use std::path::Path;

use crate::bizpack_studio::types::BIZPACK_API_VERSION;
use crate::bizpack_studio::yaml_codec::{list_yaml_files, parse_multi_yaml, ystr};

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct BizUISectionDraft {
    pub id: String,
    pub for_operation: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub extends: Option<String>,
    #[serde(default)]
    pub title: String,
    #[serde(default = "default_surface")]
    pub preferred_surface: String,
    #[serde(default)]
    pub overrides: serde_json::Value,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct BizUIViewDraft {
    pub id: String,
    pub for_operation: String,
    #[serde(default)]
    pub title: String,
    #[serde(default = "default_surface")]
    pub preferred_surface: String,
    #[serde(default)]
    pub blocks: Vec<serde_json::Value>,
}

fn default_surface() -> String {
    "side_panel".into()
}

pub fn load_ui_files(ui_dir: &Path) -> Result<(Vec<BizUISectionDraft>, Vec<BizUIViewDraft>), String> {
    let mut sections = Vec::new();
    let mut views = Vec::new();
    for file in list_yaml_files(ui_dir)? {
        let text = fs::read_to_string(&file).map_err(|e| e.to_string())?;
        for doc in parse_multi_yaml(&text)? {
            match ystr(&doc, "kind").as_str() {
                "ui_section" => {
                    let id = ystr(&doc, "id");
                    if id.is_empty() {
                        continue;
                    }
                    let overrides_val = doc
                        .get("overrides")
                        .map(|v| serde_json::to_value(v).unwrap_or(serde_json::Value::Null))
                        .unwrap_or(serde_json::json!({}));
                    let extends = {
                        let s = ystr(&doc, "extends");
                        if s.is_empty() { None } else { Some(s) }
                    };
                    let pref = ystr(&doc, "preferred_surface");
                    sections.push(BizUISectionDraft {
                        id,
                        for_operation: ystr(&doc, "for_operation"),
                        extends,
                        title: ystr(&doc, "title"),
                        preferred_surface: if pref.is_empty() { default_surface() } else { pref },
                        overrides: overrides_val,
                    });
                }
                "ui_view" => {
                    let id = ystr(&doc, "id");
                    if id.is_empty() {
                        continue;
                    }
                    let blocks_val = doc
                        .get("blocks")
                        .and_then(|v| v.as_sequence())
                        .map(|seq| {
                            seq.iter()
                                .filter_map(|item| serde_json::to_value(item).ok())
                                .collect::<Vec<_>>()
                        })
                        .unwrap_or_default();
                    let pref = ystr(&doc, "preferred_surface");
                    views.push(BizUIViewDraft {
                        id,
                        for_operation: ystr(&doc, "for_operation"),
                        title: ystr(&doc, "title"),
                        preferred_surface: if pref.is_empty() { default_surface() } else { pref },
                        blocks: blocks_val,
                    });
                }
                _ => {}
            }
        }
    }
    Ok((sections, views))
}

pub fn serialize_ui_section_yaml(sec: &BizUISectionDraft) -> Result<String, String> {
    if sec.id.trim().is_empty() || sec.for_operation.trim().is_empty() {
        return Err("ui_section requires non-empty id and for_operation".into());
    }
    let mut map = serde_yaml::Mapping::new();
    map.insert("apiVersion".into(), BIZPACK_API_VERSION.into());
    map.insert("kind".into(), "ui_section".into());
    map.insert("id".into(), sec.id.trim().into());
    map.insert("for_operation".into(), sec.for_operation.trim().into());
    if let Some(ext) = sec.extends.as_deref().map(str::trim).filter(|s| !s.is_empty()) {
        map.insert("extends".into(), ext.into());
    } else {
        map.insert("extends".into(), "auto".into());
    }
    if !sec.title.trim().is_empty() {
        map.insert("title".into(), sec.title.trim().into());
    }
    if !sec.preferred_surface.trim().is_empty() {
        map.insert("preferred_surface".into(), sec.preferred_surface.trim().into());
    }
    if !sec.overrides.is_null() {
        let ov_yaml: YamlValue =
            serde_yaml::to_value(&sec.overrides).map_err(|e| format!("serialize overrides: {e}"))?;
        if let Some(ov_map) = ov_yaml.as_mapping() {
            if !ov_map.is_empty() {
                map.insert("overrides".into(), ov_yaml);
            }
        }
    }
    serde_yaml::to_string(&YamlValue::Mapping(map)).map_err(|e| e.to_string())
}

pub fn serialize_ui_view_yaml(view: &BizUIViewDraft) -> Result<String, String> {
    if view.id.trim().is_empty() || view.for_operation.trim().is_empty() {
        return Err("ui_view requires non-empty id and for_operation".into());
    }
    let mut map = serde_yaml::Mapping::new();
    map.insert("apiVersion".into(), BIZPACK_API_VERSION.into());
    map.insert("kind".into(), "ui_view".into());
    map.insert("id".into(), view.id.trim().into());
    map.insert("for_operation".into(), view.for_operation.trim().into());
    if !view.title.trim().is_empty() {
        map.insert("title".into(), view.title.trim().into());
    }
    if !view.preferred_surface.trim().is_empty() {
        map.insert("preferred_surface".into(), view.preferred_surface.trim().into());
    }
    if !view.blocks.is_empty() {
        let blocks_yaml: YamlValue =
            serde_yaml::to_value(&view.blocks).map_err(|e| format!("serialize blocks: {e}"))?;
        map.insert("blocks".into(), blocks_yaml);
    }
    serde_yaml::to_string(&YamlValue::Mapping(map)).map_err(|e| e.to_string())
}
