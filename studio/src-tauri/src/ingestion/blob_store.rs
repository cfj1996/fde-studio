use sha2::{Digest, Sha256};
use std::fs;
use std::path::{Path, PathBuf};

pub struct BlobStore {
    root: PathBuf,
}

impl BlobStore {
    pub fn for_pack(pack_dir: &Path) -> Self {
        Self {
            root: pack_dir.join(".fde").join("blobs"),
        }
    }

    pub fn blobs_dir(&self) -> &Path {
        &self.root
    }

    pub fn put_bytes(&self, bytes: &[u8]) -> Result<(String, PathBuf), String> {
        fs::create_dir_all(&self.root)
            .map_err(|e| format!("create blobs dir '{}': {e}", self.root.display()))?;
        let sha = hex::encode(Sha256::digest(bytes));
        let path = self.root.join(&sha);
        if !path.is_file() {
            fs::write(&path, bytes)
                .map_err(|e| format!("write blob '{}': {e}", path.display()))?;
        }
        Ok((sha, path))
    }

    pub fn put_file(&self, src_path: &Path) -> Result<(String, PathBuf), String> {
        let bytes = fs::read(src_path)
            .map_err(|e| format!("read file for blob store '{}': {e}", src_path.display()))?;
        self.put_bytes(&bytes)
    }

    pub fn get_path(&self, sha256: &str) -> PathBuf {
        self.root.join(sha256)
    }
}
