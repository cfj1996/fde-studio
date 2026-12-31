use serde::Deserialize;
use serde_yaml::{Mapping, Value as YamlValue};
use std::collections::BTreeMap;
use std::fs;
use std::path::{Path, PathBuf};

use crate::bizpack_studio::types::{
    BizFieldDraft, BizObjectDraft, BizObjectValidation, BizOperationDraft, BizRelationDraft,
    BizRequestDraft, BizRuleDraft, ConflictClaim, ConflictRecord, ConflictResolution, EvidenceItem,
    ScopeItem, BIZPACK_API_VERSION,
};
use crate::bizpack_studio::workspace::slugify_id;

pub(crate) fn parse_scopes(root: &YamlValue) -> Vec<ScopeItem> {
    root.get("scope").and_then(|v| v.as_sequence()).into_iter().flatten().filter_map(|item| {
        let (id, menu) = (ystr(item, "id"), ystr(item, "menu"));
        if id.is_empty() && menu.is_empty() { return None; }
        Some(ScopeItem {
            id: if id.is_empty() { slugify_id(&menu) } else { id }, menu, path: yopt(item, "path"),
            status: or_default(ystr(item, "status"), "in_scope"),
            phase: item.get("phase").and_then(|v| v.as_u64()).map(|n| n as u32),
            fallback_note: yopt(item, "fallback_note").or_else(|| yopt(item, "fallback_hint")),
            legacy_page_path: yopt(item, "legacy_page_path"), object_ids: yvec(item, "object_ids"),
        })
    }).collect()
}

pub(crate) fn load_objects(dir: &Path) -> Result<Vec<BizObjectDraft>, String> {
    let mut objects = Vec::new();
    let mut mappings: BTreeMap<String, (String, BTreeMap<String, (String, Option<String>)>)> = BTreeMap::new();
    for doc in load_yaml_docs(dir)? {
        match ystr(&doc, "kind").as_str() {
            "object" => objects.push(parse_object_doc(&doc)),
            "mapping" => {
                let f_map = doc.get("fields").and_then(|v| v.as_mapping()).into_iter().flatten()
                    .filter_map(|(k, v)| Some((k.as_str()?.to_string(), (ystr(v, "wire"), yopt(v, "codec"))))).collect();
                let obj_id = ystr(&doc, "object");
                if !obj_id.is_empty() { mappings.insert(obj_id, (ystr(&doc, "id"), f_map)); }
            }
            _ => {}
        }
    }
    for obj in &mut objects {
        if let Some((mid, fm)) = mappings.get(&obj.id) {
            obj.mapping_id = mid.clone();
            for f in &mut obj.fields {
                if let Some((w, c)) = fm.get(&f.name) {
                    if !w.is_empty() { f.wire = Some(w.clone()); }
                    if c.is_some() { f.codec = c.clone(); }
                }
            }
        }
    }
    Ok(objects)
}

fn parse_object_doc(doc: &YamlValue) -> BizObjectDraft {
    let fields: Vec<BizFieldDraft> = doc.get("fields").and_then(|v| v.as_mapping()).into_iter().flatten()
        .filter_map(|(k, v)| k.as_str().map(|n| BizFieldDraft {
            name: n.into(), title: or_default(ystr(v, "title"), n),
            field_type: or_default(ystr(v, "type"), "string"), wire: yopt(v, "wire"),
            codec: yopt(v, "codec"), r#ref: yopt(v, "$ref"), enum_values: yvec(v, "enum"),
            sensitivity: yopt(v, "sensitivity"),
            opaque_to_llm: v.get("opaque_to_llm").and_then(|b| b.as_bool()).unwrap_or(false),
            required: v.get("required").and_then(|b| b.as_bool()).unwrap_or(false),
        })).collect();
    let relations: Vec<BizRelationDraft> = doc.get("relations").and_then(|v| v.as_mapping()).into_iter().flatten()
        .filter_map(|(k, v)| k.as_str().map(|n| BizRelationDraft {
            name: n.into(), to: ystr(v, "to"), cardinality: or_default(ystr(v, "cardinality"), "one"),
            load_request: yopt(v, "load_request"),
            out_of_scope: v.get("out_of_scope").and_then(|b| b.as_bool()).unwrap_or(false),
            fallback_hint: yopt(v, "fallback_hint"), legacy_page_path: yopt(v, "legacy_page_path"),
        })).collect();
    let (identity, evidence, id) = (doc.get("identity"), yvec(doc, "evidence"), ystr(doc, "id"));
    BizObjectDraft {
        title: or_default(ystr(doc, "title"), &id), id, scope_ref: ystr(doc, "scope_ref"),
        identity_key: identity.map(|i| or_default(ystr(i, "key"), "id")).unwrap_or_else(|| "id".into()),
        identity_display: identity.map(|i| or_default(ystr(i, "display"), "name")).unwrap_or_else(|| "name".into()),
        summary_fields: identity.map(|i| yvec(i, "summary_fields")).unwrap_or_default(),
        mapping_id: String::new(),
        validation: BizObjectValidation { structure_ok: !fields.is_empty(), evidence_ok: !evidence.is_empty(), tested_ok: false, issues: vec![] },
        fields, relations, evidence,
    }
}

pub(crate) fn load_requests(dir: &Path) -> Result<Vec<BizRequestDraft>, String> {
    Ok(load_yaml_docs(dir)?.into_iter().filter(|d| ystr(d, "kind") == "request").map(|doc| BizRequestDraft {
        id: ystr(&doc, "id"), effect: or_default(ystr(&doc, "effect"), "read"),
        method: or_default(ystr(&doc, "method"), "GET"), path: ystr(&doc, "path"),
        content_type: yopt(&doc, "content_type"), path_params: ymap(&doc, "path_params"),
        query: ymap(&doc, "query"), headers: ymap(&doc, "headers"),
        body_fields: doc.get("body").map(|b| ymap(b, "fields")).unwrap_or_default(),
        evidence: yvec(&doc, "evidence"),
    }).collect())
}

pub(crate) fn load_operations(dir: &Path) -> Result<Vec<BizOperationDraft>, String> {
    Ok(load_yaml_docs(dir)?.into_iter().filter(|d| ystr(d, "kind") == "operation").map(|doc| {
        let id = ystr(&doc, "id");
        let perm_keys = doc.get("permission_keys").map(|p| {
            let all = yvec(p, "all_of");
            if all.is_empty() { yvec(p, "any_of") } else { all }
        }).unwrap_or_default();
        let rules = doc.get("rules").and_then(|v| v.as_sequence()).into_iter().flatten().map(|r| BizRuleDraft {
            id: ystr(r, "id"), expr: ystr(r, "expr"), message: ystr(r, "message"),
            evidence: yvec(r, "evidence"), confirmed_by: yopt(r, "confirmed_by"),
        }).collect();
        let commit = doc.get("commit");
        BizOperationDraft {
            title: or_default(ystr(&doc, "title"), &id), id, object: ystr(&doc, "object"),
            role: or_default(ystr(&doc, "role"), "action"), aspect: ystr(&doc, "aspect"),
            when_to_use: ystr(&doc, "when_to_use"), permission_keys: perm_keys,
            confirm: or_default(ystr(&doc, "confirm"), "required"),
            commit_mode: commit.map(|c| or_default(ystr(c, "mode"), "direct")).unwrap_or_else(|| "direct".into()),
            commit_call: commit.map(|c| ystr(c, "call")).unwrap_or_default(),
            merge_group: yopt(&doc, "merge_group"), rules, evidence: yvec(&doc, "evidence"),
        }
    }).collect())
}

pub(crate) fn load_evidence_and_conflicts(dir: &Path) -> Result<(Vec<EvidenceItem>, Vec<ConflictRecord>), String> {
    let (mut evidence, mut conflicts) = (Vec::new(), Vec::new());
    for doc in load_yaml_docs(dir)? {
        match ystr(&doc, "kind").as_str() {
            "evidence" => {
                let loc = doc.get("locator");
                evidence.push(EvidenceItem {
                    id: ystr(&doc, "id"), source_type: or_default(ystr(&doc, "source_type"), "code"),
                    material: ystr(&doc, "material"),
                    file: loc.map(|l| ystr(l, "file")).unwrap_or_default(),
                    symbol: loc.map(|l| ystr(l, "symbol")).unwrap_or_default(),
                    lines: loc.map(|l| ystr(l, "lines")).unwrap_or_default(),
                    content_hash: ystr(&doc, "content_hash"), status: "ok".into(),
                });
            }
            "conflict" => conflicts.push(parse_conflict_doc(&doc)),
            _ => {}
        }
    }
    Ok((evidence, conflicts))
}

pub(crate) fn parse_conflict_doc(doc: &YamlValue) -> ConflictRecord {
    let resolution = doc.get("resolution").and_then(|r| {
        let adopted = ystr(r, "adopted");
        (!adopted.is_empty()).then(|| ConflictResolution {
            adopted, resolved_by: ystr(r, "resolved_by"),
            resolved_at: ystr(r, "resolved_at"), note: ystr(r, "note"),
        })
    });
    let claim = |k: &str| ConflictClaim {
        text: doc.get(k).map(|c| ystr(c, "text")).unwrap_or_default(),
        evidence: doc.get(k).map(|c| ystr(c, "evidence")).unwrap_or_default(),
    };
    ConflictRecord {
        id: ystr(doc, "id"), subject: ystr(doc, "subject"),
        code_says: claim("code_says"), doc_says: claim("doc_says"),
        status: or_default(ystr(doc, "status"), "open"), resolution,
    }
}

pub(crate) fn scope_to_yaml(s: &ScopeItem) -> YamlValue {
    let mut m = ymap_of(&[("id", s.id.clone().into()), ("menu", s.menu.clone().into()), ("status", s.status.clone().into())]);
    if let Some(p) = &s.path { m.insert("path".into(), p.clone().into()); }
    if let Some(ph) = s.phase { m.insert("phase".into(), (ph as u64).into()); }
    if let Some(fb) = &s.fallback_note { m.insert("fallback_note".into(), fb.clone().into()); }
    if let Some(lp) = &s.legacy_page_path { m.insert("legacy_page_path".into(), lp.clone().into()); }
    if !s.object_ids.is_empty() { m.insert("object_ids".into(), yseq(&s.object_ids)); }
    YamlValue::Mapping(m)
}

pub(crate) fn serialize_object_yaml(obj: &BizObjectDraft) -> Result<String, String> {
    let mut id_map = ymap_of(&[("key", obj.identity_key.clone().into()), ("display", obj.identity_display.clone().into())]);
    if !obj.summary_fields.is_empty() { id_map.insert("summary_fields".into(), yseq(&obj.summary_fields)); }
    let mut doc = ymap_of(&[
        ("apiVersion", BIZPACK_API_VERSION.into()), ("kind", "object".into()),
        ("id", obj.id.clone().into()), ("title", obj.title.clone().into()),
        ("identity", YamlValue::Mapping(id_map)), ("evidence", yseq(&obj.evidence)),
    ]);
    if !obj.scope_ref.is_empty() { doc.insert("scope_ref".into(), obj.scope_ref.clone().into()); }
    doc.insert("fields".into(), serialize_object_fields(&obj.fields));
    if !obj.relations.is_empty() { doc.insert("relations".into(), serialize_object_relations(&obj.relations)); }
    serde_yaml::to_string(&YamlValue::Mapping(doc)).map_err(|e| e.to_string())
}

fn serialize_object_fields(fields: &[BizFieldDraft]) -> YamlValue {
    let mut map = Mapping::new();
    for f in fields {
        let mut fm = ymap_of(&[("type", f.field_type.clone().into()), ("title", f.title.clone().into())]);
        if let Some(w) = &f.wire { fm.insert("wire".into(), w.clone().into()); }
        if let Some(c) = &f.codec { fm.insert("codec".into(), c.clone().into()); }
        if let Some(r) = &f.r#ref { fm.insert("$ref".into(), r.clone().into()); }
        if !f.enum_values.is_empty() { fm.insert("enum".into(), yseq(&f.enum_values)); }
        if let Some(s) = &f.sensitivity { fm.insert("sensitivity".into(), s.clone().into()); }
        if f.opaque_to_llm { fm.insert("opaque_to_llm".into(), true.into()); }
        if f.required { fm.insert("required".into(), true.into()); }
        map.insert(f.name.clone().into(), YamlValue::Mapping(fm));
    }
    YamlValue::Mapping(map)
}

fn serialize_object_relations(relations: &[BizRelationDraft]) -> YamlValue {
    let mut map = Mapping::new();
    for rel in relations {
        let mut rm = ymap_of(&[("to", rel.to.clone().into()), ("cardinality", rel.cardinality.clone().into())]);
        if let Some(lr) = &rel.load_request { rm.insert("load_request".into(), lr.clone().into()); }
        if rel.out_of_scope { rm.insert("out_of_scope".into(), true.into()); }
        if let Some(fh) = &rel.fallback_hint { rm.insert("fallback_hint".into(), fh.clone().into()); }
        if let Some(lp) = &rel.legacy_page_path { rm.insert("legacy_page_path".into(), lp.clone().into()); }
        map.insert(rel.name.clone().into(), YamlValue::Mapping(rm));
    }
    YamlValue::Mapping(map)
}

pub(crate) fn serialize_operation_yaml(op: &BizOperationDraft) -> Result<String, String> {
    let mut doc = ymap_of(&[
        ("apiVersion", BIZPACK_API_VERSION.into()), ("kind", "operation".into()),
        ("id", op.id.clone().into()), ("object", op.object.clone().into()),
        ("role", op.role.clone().into()), ("title", op.title.clone().into()),
        ("confirm", op.confirm.clone().into()), ("evidence", yseq(&op.evidence)),
    ]);
    if !op.aspect.is_empty() { doc.insert("aspect".into(), op.aspect.clone().into()); }
    if !op.when_to_use.is_empty() { doc.insert("when_to_use".into(), op.when_to_use.clone().into()); }
    if !op.permission_keys.is_empty() {
        doc.insert("permission_keys".into(), YamlValue::Mapping(ymap_of(&[("all_of", yseq(&op.permission_keys))])));
    }
    if let Some(mg) = op.merge_group.as_deref().filter(|s| !s.trim().is_empty()) {
        doc.insert("merge_group".into(), mg.into());
    }
    if !op.commit_call.is_empty() {
        doc.insert("commit".into(), YamlValue::Mapping(ymap_of(&[("mode", op.commit_mode.clone().into()), ("call", op.commit_call.clone().into())])));
    }
    if !op.rules.is_empty() {
        doc.insert("rules".into(), YamlValue::Sequence(op.rules.iter().map(|r| {
            let mut rm = ymap_of(&[
                ("id", r.id.clone().into()), ("expr", r.expr.clone().into()),
                ("message", r.message.clone().into()), ("evidence", yseq(&r.evidence)),
            ]);
            if let Some(cb) = &r.confirmed_by { rm.insert("confirmed_by".into(), cb.clone().into()); }
            YamlValue::Mapping(rm)
        }).collect()));
    }
    serde_yaml::to_string(&YamlValue::Mapping(doc)).map_err(|e| e.to_string())
}

pub(crate) fn load_yaml_docs(dir: &Path) -> Result<Vec<YamlValue>, String> {
    let mut out = Vec::new();
    for file in list_yaml_files(dir)? {
        out.extend(parse_multi_yaml(&fs::read_to_string(&file).map_err(|e| e.to_string())?)?);
    }
    Ok(out)
}

pub(crate) fn list_yaml_files(dir: &Path) -> Result<Vec<PathBuf>, String> {
    if !dir.is_dir() { return Ok(vec![]); }
    let mut files: Vec<PathBuf> = fs::read_dir(dir).map_err(|e| e.to_string())?
        .filter_map(|e| e.ok().map(|x| x.path()))
        .filter(|p| p.is_file() && matches!(p.extension().and_then(|e| e.to_str()), Some("yaml" | "yml" | "YAML" | "YML")))
        .collect();
    files.sort();
    Ok(files)
}

pub(crate) fn parse_multi_yaml(text: &str) -> Result<Vec<YamlValue>, String> {
    serde_yaml::Deserializer::from_str(text)
        .map(|d| YamlValue::deserialize(d).map_err(|e| format!("YAML parse error: {e}")))
        .collect::<Result<Vec<_>, _>>()
        .map(|v| v.into_iter().filter(|x| !x.is_null()).collect())
}

pub(crate) fn ymap_of(entries: &[(&str, YamlValue)]) -> Mapping {
    entries.iter().map(|(k, v)| (YamlValue::String((*k).into()), v.clone())).collect()
}
pub(crate) fn yseq(items: &[String]) -> YamlValue { YamlValue::Sequence(items.iter().cloned().map(Into::into).collect()) }
pub(crate) fn ystr(v: &YamlValue, k: &str) -> String {
    v.get(k).and_then(|x| x.as_str().map(String::from).or_else(|| x.as_i64().map(|n| n.to_string()))).unwrap_or_default()
}
pub(crate) fn yopt(v: &YamlValue, k: &str) -> Option<String> { let s = ystr(v, k); (!s.is_empty()).then_some(s) }
pub(crate) fn yvec(v: &YamlValue, k: &str) -> Vec<String> {
    v.get(k).and_then(|x| x.as_sequence()).into_iter().flatten().filter_map(|i| i.as_str().map(String::from)).collect()
}
pub(crate) fn ymap(v: &YamlValue, k: &str) -> BTreeMap<String, String> {
    v.get(k).and_then(|x| x.as_mapping()).into_iter().flatten()
        .filter_map(|(k, v)| Some((k.as_str()?.to_string(), v.as_str()?.to_string()))).collect()
}
pub(crate) fn or_default(s: String, fallback: &str) -> String { if s.trim().is_empty() { fallback.into() } else { s } }
