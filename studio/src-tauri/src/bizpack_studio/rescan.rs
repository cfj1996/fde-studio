use sha2::{Digest, Sha256};
use std::collections::{BTreeSet, HashSet};
use std::fs;
use std::path::{Component, Path, PathBuf};

use crate::bizpack_studio::secret_vault::{unix_timestamp_string, LocalSecretVault};
use crate::bizpack_studio::types::{
    BizObjectDraft, BizOperationDraft, BizRequestDraft, RescanEntry, RescanReport,
};
use crate::bizpack_studio::workspace::load_bizpack_workspace;

/// Normalizes `\r\n` -> `\n` on `content`, slices 1-indexed inclusive `lines_spec`
/// (`"42"`, `"42-58"`, or `""`), and computes `"sha256:<hex>"`.
pub fn normalize_and_hash_slice(
    content: &[u8],
    lines_spec: &str,
    symbol: &str,
    expected_hash: &str,
) -> Result<(String, bool), String> {
    let norm = String::from_utf8_lossy(content).replace("\r\n", "\n");
    let spec = lines_spec.trim();
    if spec.is_empty() {
        return Ok((sha256_digest(norm.as_bytes()), false));
    }
    let (start, end) = parse_lines_spec(spec)?;
    let lines = split_normalized_lines(&norm);
    let window_len = end - start + 1;
    let sym = symbol.trim();
    if end > lines.len() {
        if !expected_hash.is_empty() && !sym.is_empty()
            && detect_symbol_shift(&lines, window_len, sym, expected_hash)
        {
            return Ok((expected_hash.to_string(), true));
        }
        return Err(format!("line range '{spec}' out of bounds for {}-line content", lines.len()));
    }
    let actual_hash = hash_line_window(&lines, start - 1, window_len);
    let shifted = !expected_hash.is_empty()
        && actual_hash != expected_hash
        && !sym.is_empty()
        && detect_symbol_shift(&lines, window_len, sym, expected_hash);
    Ok((actual_hash, shifted))
}

pub fn rescan_evidence(pack_dir: &Path, source_root: &Path) -> Result<RescanReport, String> {
    let dummy_vault = LocalSecretVault::with_dir(std::env::temp_dir().join("fde-rescan-ro-vault"));
    let snapshot = load_bizpack_workspace(pack_dir, &dummy_vault)?;
    let (mut entries, mut impacted) = (Vec::with_capacity(snapshot.evidence.len()), HashSet::new());
    let (mut drifted_count, mut shifted_count, mut missing_count) = (0usize, 0usize, 0usize);

    for ev in &snapshot.evidence {
        let (status, actual_hash) = match resolve_evidence_file(source_root, &ev.material, &ev.file)
            .and_then(|p| fs::read(&p).ok())
        {
            None => { missing_count += 1; impacted.insert(ev.id.clone()); ("missing".into(), String::new()) }
            Some(bytes) => match normalize_and_hash_slice(&bytes, &ev.lines, &ev.symbol, &ev.content_hash) {
                Ok((actual, true)) => { shifted_count += 1; impacted.insert(ev.id.clone()); ("shifted".into(), actual) }
                Ok((actual, false)) if actual == ev.content_hash => ("ok".into(), actual),
                Ok((actual, false)) => { drifted_count += 1; impacted.insert(ev.id.clone()); ("drifted".into(), actual) }
                Err(_) => { drifted_count += 1; impacted.insert(ev.id.clone()); ("drifted".into(), String::new()) }
            },
        };
        entries.push(RescanEntry {
            evidence_id: ev.id.clone(), file: ev.file.clone(), symbol: ev.symbol.clone(),
            lines: ev.lines.clone(), status, expected_hash: ev.content_hash.clone(), actual_hash,
        });
    }

    let (affected_objects, affected_operations) =
        compute_affected(&impacted, &snapshot.objects, &snapshot.requests, &snapshot.operations);
    let unresolved_conflicts = snapshot.conflicts.iter()
        .filter(|c| !c.status.eq_ignore_ascii_case("resolved")).count();

    Ok(RescanReport {
        scanned_at: unix_timestamp_string(), total_evidence: entries.len(),
        drifted_count, shifted_count, missing_count, unresolved_conflicts,
        entries, affected_objects, affected_operations,
    })
}

fn compute_affected(
    impacted_ev: &HashSet<String>,
    objects: &[BizObjectDraft],
    requests: &[BizRequestDraft],
    operations: &[BizOperationDraft],
) -> (Vec<String>, Vec<String>) {
    if impacted_ev.is_empty() { return (vec![], vec![]); }
    let aff_objs: BTreeSet<String> = objects.iter()
        .filter(|o| o.evidence.iter().any(|e| impacted_ev.contains(e)))
        .map(|o| o.id.clone()).collect();
    let aff_reqs: HashSet<String> = requests.iter()
        .filter(|r| r.evidence.iter().any(|e| impacted_ev.contains(e)))
        .map(|r| r.id.clone()).collect();
    let aff_ops: BTreeSet<String> = operations.iter()
        .filter(|op| {
            op.evidence.iter().any(|e| impacted_ev.contains(e))
                || op.rules.iter().any(|r| r.evidence.iter().any(|e| impacted_ev.contains(e)))
                || (!op.commit_call.is_empty() && aff_reqs.contains(&op.commit_call))
                || (!op.object.is_empty() && aff_objs.contains(&op.object))
        })
        .map(|op| op.id.clone()).collect();
    (aff_objs.into_iter().collect(), aff_ops.into_iter().collect())
}

fn resolve_evidence_file(source_root: &Path, material: &str, rel_file: &str) -> Option<PathBuf> {
    let safe_rel = sanitize_relative_path(rel_file)?;
    let direct = source_root.join(&safe_rel);
    if direct.is_file() { return Some(direct); }
    let mat = sanitize_relative_path(material)?;
    let under_mat = source_root.join(mat).join(&safe_rel);
    under_mat.is_file().then_some(under_mat)
}

fn sanitize_relative_path(raw: &str) -> Option<PathBuf> {
    let mut out = PathBuf::new();
    for comp in Path::new(raw.trim()).components() {
        match comp {
            Component::Normal(p) => out.push(p),
            Component::CurDir => {}
            Component::ParentDir | Component::RootDir | Component::Prefix(_) => return None,
        }
    }
    (!out.as_os_str().is_empty()).then_some(out)
}

fn parse_lines_spec(spec: &str) -> Result<(usize, usize), String> {
    let (s_raw, e_raw) = spec.split_once('-').map(|(a, b)| (a, Some(b))).unwrap_or((spec, None));
    let start = parse_positive_line(s_raw, spec)?;
    let end = match e_raw { Some(b) => parse_positive_line(b, spec)?, None => start };
    if start > end { return Err(format!("invalid line range '{spec}': {start} > {end}")); }
    Ok((start, end))
}

fn parse_positive_line(raw: &str, spec: &str) -> Result<usize, String> {
    if raw.is_empty() || !raw.bytes().all(|b| b.is_ascii_digit()) {
        return Err(format!("invalid line number '{raw}' in '{spec}'"));
    }
    let n: usize = raw.parse().map_err(|_| format!("invalid line number in '{spec}'"))?;
    if n < 1 { Err(format!("line number must be >= 1 in '{spec}'")) } else { Ok(n) }
}

fn split_normalized_lines(norm: &str) -> Vec<&str> {
    if norm.is_empty() { vec![] } else { norm.strip_suffix('\n').unwrap_or(norm).split('\n').collect() }
}

fn hash_line_window(lines: &[&str], start_idx: usize, window_len: usize) -> String {
    sha256_digest(lines[start_idx..start_idx + window_len].join("\n").as_bytes())
}

fn sha256_digest(bytes: &[u8]) -> String {
    format!("sha256:{}", hex::encode(Sha256::digest(bytes)))
}

fn detect_symbol_shift(lines: &[&str], window_len: usize, symbol: &str, expected_hash: &str) -> bool {
    if window_len == 0 || window_len > lines.len() { return false; }
    let leaf = symbol_leaf_name(symbol);
    let mut checked = HashSet::new();
    let limit = lines.len() - window_len;
    for (i, line) in lines.iter().enumerate() {
        if !(contains_symbol_token(line, symbol) || (!leaf.is_empty() && contains_symbol_token(line, &leaf))) {
            continue;
        }
        for w_start in i.saturating_sub(window_len - 1)..=i.min(limit) {
            if checked.insert(w_start) && hash_line_window(lines, w_start, window_len) == expected_hash {
                return true;
            }
        }
    }
    false
}

fn symbol_leaf_name(symbol: &str) -> String {
    let mut leaf = symbol;
    for sep in ["::", ".", "#"] {
        if let Some(idx) = leaf.rfind(sep) { leaf = &leaf[idx + sep.len()..]; }
    }
    let t = leaf.trim();
    if t.is_empty() || t == symbol { String::new() } else { t.to_string() }
}

fn contains_symbol_token(line: &str, token: &str) -> bool {
    if token.is_empty() || line.len() < token.len() { return false; }
    let (bytes, tb) = (line.as_bytes(), token.as_bytes());
    let (chk_l, chk_r) = (is_ident(tb[0]), is_ident(tb[tb.len() - 1]));
    let mut off = 0;
    while off + token.len() <= line.len() {
        let Some(rel) = line[off..].find(token) else { return false };
        let (pos, end) = (off + rel, off + rel + token.len());
        if (!chk_l || pos == 0 || !is_ident(bytes[pos - 1])) && (!chk_r || end == bytes.len() || !is_ident(bytes[end])) {
            return true;
        }
        off = pos + line[pos..].chars().next().map(|c| c.len_utf8()).unwrap_or(1);
    }
    false
}

fn is_ident(b: u8) -> bool { b.is_ascii_alphanumeric() || b == b'_' }
