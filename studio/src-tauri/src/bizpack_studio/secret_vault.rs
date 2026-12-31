use base64::{engine::general_purpose::STANDARD as B64, Engine as _};
use hmac::{Hmac, Mac};
use serde::{Deserialize, Serialize};
use sha2::{Digest, Sha256};
use std::collections::BTreeMap;
use std::fs;
use std::io::Read;
use std::path::{Path, PathBuf};
use std::sync::atomic::{AtomicU64, Ordering};
use std::time::{SystemTime, UNIX_EPOCH};

use crate::bizpack_studio::types::LocalEnvView;

type HmacSha256 = Hmac<Sha256>;
static ENTROPY_COUNTER: AtomicU64 = AtomicU64::new(1);

#[derive(Debug, Clone, Serialize, Deserialize)]
struct EncryptedTokenEnvelope {
    salt_b64: String,
    nonce_b64: String,
    ciphertext_b64: String,
    mac_b64: String,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
struct VaultFileRecord {
    version: u32,
    pack_dir_hash: String,
    base_url: String,
    #[serde(default)]
    context_defaults: BTreeMap<String, String>,
    has_token: bool,
    updated_at: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    token_envelope: Option<EncryptedTokenEnvelope>,
}

/// Encrypted, HMAC-authenticated local test secret vault stored OUTSIDE `pack_dir`.
#[derive(Debug, Clone)]
pub struct LocalSecretVault {
    vault_dir: PathBuf,
}

impl LocalSecretVault {
    pub fn default_vault() -> Result<Self, String> {
        if let Ok(custom) = std::env::var("FDE_STUDIO_VAULT_DIR") {
            if !custom.trim().is_empty() {
                return Ok(Self { vault_dir: PathBuf::from(custom.trim()) });
            }
        }
        let home = std::env::var("HOME")
            .or_else(|_| std::env::var("USERPROFILE"))
            .map_err(|_| "Cannot determine HOME directory for FDE Studio secret vault".to_string())?;
        Ok(Self { vault_dir: PathBuf::from(home).join(".fde-studio").join("vault") })
    }

    pub fn with_dir<P: AsRef<Path>>(dir: P) -> Self {
        Self { vault_dir: dir.as_ref().to_path_buf() }
    }

    pub fn save_local_env(
        &self,
        pack_dir: &str,
        base_url: &str,
        context_defaults: BTreeMap<String, String>,
        token_opt: Option<&str>,
    ) -> Result<LocalEnvView, String> {
        validate_pack_dir_and_vault(pack_dir, &self.vault_dir)?;
        let trimmed_url = base_url.trim();
        if !trimmed_url.is_empty() {
            let parsed = url::Url::parse(trimmed_url)
                .map_err(|e| format!("Invalid local env baseUrl '{trimmed_url}': {e}"))?;
            if parsed.scheme() != "http" && parsed.scheme() != "https" {
                return Err("Local env baseUrl must use http:// or https://".to_string());
            }
        }
        let pack_hash = hash_pack_dir(pack_dir);
        let existing = self.read_record(&pack_hash)?;
        let token_envelope = match token_opt {
            Some(raw) if !raw.trim().is_empty() => {
                Some(encrypt_token(&self.load_or_init_machine_key()?, &pack_hash, raw.trim().as_bytes())?)
            }
            Some(_) => None,
            None => existing.and_then(|r| r.token_envelope),
        };
        let now = unix_timestamp_string();
        let record = VaultFileRecord {
            version: 1,
            pack_dir_hash: pack_hash.clone(),
            base_url: trimmed_url.to_string(),
            context_defaults,
            has_token: token_envelope.is_some(),
            updated_at: now.clone(),
            token_envelope,
        };
        self.write_record(&pack_hash, &record)?;
        Ok(LocalEnvView {
            base_url: record.base_url,
            context_defaults: record.context_defaults,
            has_token: record.has_token,
            updated_at: Some(now),
        })
    }

    pub fn load_local_env_view(&self, pack_dir: &str) -> Result<LocalEnvView, String> {
        match self.read_record(&hash_pack_dir(pack_dir))? {
            Some(rec) => Ok(LocalEnvView {
                base_url: rec.base_url,
                context_defaults: rec.context_defaults,
                has_token: rec.token_envelope.is_some() && rec.has_token,
                updated_at: Some(rec.updated_at),
            }),
            None => Ok(LocalEnvView::default()),
        }
    }

    /// Rust-internal helper for in-memory token forwarding. NEVER exposed via Tauri IPC.
    pub fn read_secret_token(&self, pack_dir: &str) -> Result<Option<String>, String> {
        let pack_hash = hash_pack_dir(pack_dir);
        let Some(rec) = self.read_record(&pack_hash)? else { return Ok(None) };
        let Some(env) = rec.token_envelope else { return Ok(None) };
        if rec.pack_dir_hash != pack_hash {
            return Err("Vault record pack_dir_hash mismatch (possible tampering)".to_string());
        }
        let bytes = decrypt_token(&self.load_or_init_machine_key()?, &pack_hash, &env)?;
        String::from_utf8(bytes).map(Some).map_err(|_| "Decrypted token is not valid UTF-8".into())
    }

    fn record_path(&self, pack_hash: &str) -> PathBuf {
        self.vault_dir.join(format!("{}.vault.json", &pack_hash[..24]))
    }

    fn read_record(&self, pack_hash: &str) -> Result<Option<VaultFileRecord>, String> {
        let path = self.record_path(pack_hash);
        if !path.is_file() { return Ok(None); }
        let text = fs::read_to_string(&path).map_err(|e| format!("Vault read failed: {e}"))?;
        serde_json::from_str(&text).map(Some).map_err(|e| format!("Invalid vault JSON: {e}"))
    }

    fn write_record(&self, pack_hash: &str, record: &VaultFileRecord) -> Result<(), String> {
        ensure_private_dir(&self.vault_dir)?;
        let json = serde_json::to_string_pretty(record).map_err(|e| e.to_string())?;
        write_private_file(&self.record_path(pack_hash), json.as_bytes())
    }

    fn load_or_init_machine_key(&self) -> Result<[u8; 32], String> {
        ensure_private_dir(&self.vault_dir)?;
        let key_path = self.vault_dir.join(".machine.key");
        if key_path.is_file() {
            let raw = fs::read_to_string(&key_path).map_err(|e| e.to_string())?;
            if let Ok(dec) = hex::decode(raw.trim()) {
                if dec.len() == 32 {
                    let mut out = [0u8; 32];
                    out.copy_from_slice(&dec);
                    return Ok(out);
                }
            }
        }
        let mut key = [0u8; 32];
        fill_random_bytes(&mut key);
        write_private_file(&key_path, hex::encode(key).as_bytes())?;
        Ok(key)
    }
}

fn canonicalize_best_effort(path: &Path) -> PathBuf {
    if let Ok(canon) = fs::canonicalize(path) {
        return canon;
    }
    let mut tail = Vec::new();
    let mut cur = path.to_path_buf();
    while !cur.exists() {
        let Some(name) = cur.file_name() else { break };
        tail.push(name.to_os_string());
        if !cur.pop() {
            return path.to_path_buf();
        }
    }
    let mut base = fs::canonicalize(&cur).unwrap_or(cur);
    for seg in tail.into_iter().rev() {
        base.push(seg);
    }
    base
}

fn validate_pack_dir_and_vault(pack_dir: &str, vault_dir: &Path) -> Result<(), String> {
    if pack_dir.trim().is_empty() { return Err("pack_dir is required".into()); }
    let pack = canonicalize_best_effort(Path::new(pack_dir));
    let vault = canonicalize_best_effort(vault_dir);
    if vault.starts_with(&pack) {
        return Err("Security violation: secret vault directory must be outside pack_dir".into());
    }
    Ok(())
}

fn hash_pack_dir(pack_dir: &str) -> String {
    let norm = fs::canonicalize(pack_dir)
        .map(|p| p.to_string_lossy().to_string())
        .unwrap_or_else(|_| pack_dir.trim().replace('\\', "/"));
    hex::encode(Sha256::digest(norm.as_bytes()))
}

fn derive_subkeys(key: &[u8; 32], pack_hash: &str, salt: &[u8]) -> ([u8; 32], [u8; 32]) {
    (
        hmac_sha256(key, &[b"fde-studio-vault-enc-v1", pack_hash.as_bytes(), salt]),
        hmac_sha256(key, &[b"fde-studio-vault-mac-v1", pack_hash.as_bytes(), salt]),
    )
}

fn encrypt_token(key: &[u8; 32], pack_hash: &str, plain: &[u8]) -> Result<EncryptedTokenEnvelope, String> {
    let (mut salt, mut nonce) = ([0u8; 16], [0u8; 16]);
    fill_random_bytes(&mut salt);
    fill_random_bytes(&mut nonce);
    let (enc_key, mac_key) = derive_subkeys(key, pack_hash, &salt);
    let ct = xor_ctr_stream(&enc_key, &nonce, plain);
    let mac = hmac_sha256(&mac_key, &[b"v1", pack_hash.as_bytes(), &salt, &nonce, &ct]);
    Ok(EncryptedTokenEnvelope {
        salt_b64: B64.encode(salt),
        nonce_b64: B64.encode(nonce),
        ciphertext_b64: B64.encode(ct),
        mac_b64: B64.encode(mac),
    })
}

fn decrypt_token(key: &[u8; 32], pack_hash: &str, env: &EncryptedTokenEnvelope) -> Result<Vec<u8>, String> {
    let salt = B64.decode(&env.salt_b64).map_err(|_| "Invalid vault salt")?;
    let nonce = B64.decode(&env.nonce_b64).map_err(|_| "Invalid vault nonce")?;
    let ct = B64.decode(&env.ciphertext_b64).map_err(|_| "Invalid vault ciphertext")?;
    let mac_bytes = B64.decode(&env.mac_b64).map_err(|_| "Invalid vault MAC")?;
    let (enc_key, mac_key) = derive_subkeys(key, pack_hash, &salt);
    let mut mac = HmacSha256::new_from_slice(&mac_key).map_err(|e| e.to_string())?;
    for part in [b"v1".as_slice(), pack_hash.as_bytes(), &salt, &nonce, &ct] { mac.update(part); }
    mac.verify_slice(&mac_bytes).map_err(|_| "Vault HMAC authentication failed: record tampered")?;
    Ok(xor_ctr_stream(&enc_key, &nonce, &ct))
}

fn xor_ctr_stream(enc_key: &[u8; 32], nonce: &[u8], data: &[u8]) -> Vec<u8> {
    let mut out = Vec::with_capacity(data.len());
    for (idx, chunk) in data.chunks(32).enumerate() {
        let stream = hmac_sha256(enc_key, &[nonce, &(idx as u64).to_be_bytes()]);
        for (i, b) in chunk.iter().enumerate() { out.push(b ^ stream[i]); }
    }
    out
}

fn hmac_sha256(key: &[u8], parts: &[&[u8]]) -> [u8; 32] {
    let mut mac = HmacSha256::new_from_slice(key).expect("HMAC accepts any key size");
    for part in parts { mac.update(part); }
    let mut out = [0u8; 32];
    out.copy_from_slice(&mac.finalize().into_bytes());
    out
}

fn fill_random_bytes(buf: &mut [u8]) {
    if let Ok(mut f) = fs::File::open("/dev/urandom") {
        if f.read_exact(buf).is_ok() { return; }
    }
    let now = SystemTime::now().duration_since(UNIX_EPOCH).unwrap_or_default().as_nanos();
    let seq = ENTROPY_COUNTER.fetch_add(1, Ordering::Relaxed);
    for (round, chunk) in buf.chunks_mut(32).enumerate() {
        let mut h = Sha256::new();
        h.update(now.to_le_bytes());
        h.update(seq.to_le_bytes());
        h.update(std::process::id().to_le_bytes());
        h.update((round as u64).to_le_bytes());
        chunk.copy_from_slice(&h.finalize()[..chunk.len()]);
    }
}

fn ensure_private_dir(dir: &Path) -> Result<(), String> {
    fs::create_dir_all(dir).map_err(|e| format!("Failed to create vault dir: {e}"))?;
    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        let _ = fs::set_permissions(dir, fs::Permissions::from_mode(0o700));
    }
    Ok(())
}

fn write_private_file(path: &Path, bytes: &[u8]) -> Result<(), String> {
    fs::write(path, bytes).map_err(|e| format!("Failed to write vault file: {e}"))?;
    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        let _ = fs::set_permissions(path, fs::Permissions::from_mode(0o600));
    }
    Ok(())
}

pub(crate) fn unix_timestamp_string() -> String {
    format!("{}", SystemTime::now().duration_since(UNIX_EPOCH).unwrap_or_default().as_secs())
}
