use std::fs;
use std::path::PathBuf;
use std::time::{SystemTime, UNIX_EPOCH};

use studio_lib::editor_open::{
    build_editor_command_spec, open_in_editor_core, resolve_safe_editor_target,
};
use studio_lib::map_db::MapDb;

fn temp_dir(name: &str) -> PathBuf {
    let dir = std::env::temp_dir().join(format!(
        "fde-editor-open-{name}-{}-{}",
        std::process::id(),
        SystemTime::now().duration_since(UNIX_EPOCH).unwrap().as_nanos()
    ));
    let _ = fs::remove_dir_all(&dir);
    fs::create_dir_all(&dir).unwrap();
    dir
}

#[test]
fn resolve_safe_editor_target_allows_local_and_remote_clone_roots_and_rejects_traversal() {
    let pack_dir = temp_dir("pack");
    let local_repo = temp_dir("local-repo");
    fs::create_dir_all(local_repo.join("src")).unwrap();
    fs::write(local_repo.join("src/refund.go"), "package refund\n").unwrap();

    let remote_clone = pack_dir.join(".fde").join("remote-repos").join("abc123");
    fs::create_dir_all(remote_clone.join("pkg")).unwrap();
    fs::write(remote_clone.join("pkg/order.go"), "package order\n").unwrap();

    let outside_dir = temp_dir("outside");
    let outside_file = outside_dir.join("secret.txt");
    fs::write(&outside_file, "secret").unwrap();

    let db = MapDb::open_for_pack(&pack_dir).unwrap();
    db.conn()
        .execute(
            "INSERT INTO sources(source_id,kind,name,locator,digest,status,fact_count,last_synced_at) VALUES ('src_local','code_repo','local',?1,'d1','ready',1,'2026-12-28T00:00:00Z')",
            [local_repo.to_string_lossy().as_ref()],
        )
        .unwrap();
    db.conn()
        .execute(
            "INSERT INTO sources(source_id,kind,name,locator,digest,status,fact_count,last_synced_at) VALUES ('src_remote','code_repo','remote','https://git.example.com/repo.git','d2','ready',1,'2026-12-28T00:00:00Z')",
            [],
        )
        .unwrap();
    drop(db);

    // 1. Registered local source root allowed
    let resolved_local =
        resolve_safe_editor_target(&pack_dir, Some("src_local"), "src/refund.go").unwrap();
    assert!(resolved_local.ends_with("refund.go"));

    // 2. Registered remote git clone under .fde/remote-repos/<sha> allowed
    let resolved_remote =
        resolve_safe_editor_target(&pack_dir, None, "pkg/order.go").unwrap();
    assert!(resolved_remote.ends_with("order.go"));

    // 3. Relative path traversal rejected (BDD #17)
    assert!(resolve_safe_editor_target(&pack_dir, Some("src_local"), "../../etc/passwd").is_err());
    assert!(resolve_safe_editor_target(&pack_dir, Some("src_local"), "..\\..\\secret.txt").is_err());

    // 4. Absolute path outside registered roots rejected (Review Focus #4)
    assert!(
        resolve_safe_editor_target(&pack_dir, Some("src_local"), &outside_file.to_string_lossy())
            .is_err()
    );

    // 5. Symlink escaping registered root rejected (if OS allows symlink creation)
    #[cfg(unix)]
    {
        let link = local_repo.join("src/escape.txt");
        if std::os::unix::fs::symlink(&outside_file, &link).is_ok() {
            assert!(resolve_safe_editor_target(&pack_dir, Some("src_local"), "src/escape.txt").is_err());
        }
    }

    let _ = fs::remove_dir_all(&pack_dir);
    let _ = fs::remove_dir_all(&local_repo);
    let _ = fs::remove_dir_all(&outside_dir);
}

#[test]
fn build_editor_command_spec_uses_fixed_preset_args_and_rejects_unknown_presets() {
    let target = PathBuf::from("/workspace/src/refund.go");
    let (bin, args) = build_editor_command_spec("vscode", &target, Some(42)).unwrap();
    assert_eq!(bin, "code");
    assert_eq!(args, vec!["-g".to_string(), "/workspace/src/refund.go:42".to_string()]);

    let (bin2, args2) = build_editor_command_spec("cursor", &target, Some(7)).unwrap();
    assert_eq!(bin2, "cursor");
    assert_eq!(args2, vec!["-g".to_string(), "/workspace/src/refund.go:7".to_string()]);

    let (bin3, args3) = build_editor_command_spec("jetbrains", &target, Some(15)).unwrap();
    assert_eq!(bin3, "idea");
    assert_eq!(args3, vec!["--line".to_string(), "15".to_string(), "/workspace/src/refund.go".to_string()]);

    assert!(build_editor_command_spec("bash -c rm", &target, None).is_err());
}

#[test]
fn open_in_editor_falls_back_to_clipboard_when_binary_missing() {
    let pack_dir = temp_dir("pack-missing-bin");
    let local_repo = temp_dir("repo-missing-bin");
    fs::create_dir_all(local_repo.join("src")).unwrap();
    fs::write(local_repo.join("src/a.go"), "package a\n").unwrap();

    let db = MapDb::open_for_pack(&pack_dir).unwrap();
    db.conn()
        .execute(
            "INSERT INTO sources(source_id,kind,name,locator,digest,status,fact_count,last_synced_at) VALUES ('s1','code_repo','local',?1,'d1','ready',1,'2026-12-28T00:00:00Z')",
            [local_repo.to_string_lossy().as_ref()],
        )
        .unwrap();
    drop(db);

    let res = open_in_editor_core(
        &pack_dir,
        Some("s1"),
        "src/a.go",
        Some(12),
        Some("jetbrains"),
        Some("__nonexistent_fde_ide_binary_xyz__"),
    )
    .unwrap();
    assert!(!res.opened);
    assert_eq!(res.fallback.as_deref(), Some("copied_to_clipboard"));
    assert!(res.resolved_path.unwrap().contains("a.go"));

    let _ = fs::remove_dir_all(&pack_dir);
    let _ = fs::remove_dir_all(&local_repo);
}

#[test]
fn explicit_source_id_does_not_leak_into_remote_repos_and_strips_windows_verbatim_prefix() {
    let pack_dir = temp_dir("pack-iso");
    let local_repo = temp_dir("local-iso");
    fs::create_dir_all(local_repo.join("src")).unwrap();
    fs::write(local_repo.join("src/only_local.go"), "package a\n").unwrap();

    let remote_clone = pack_dir.join(".fde").join("remote-repos").join("sha999");
    fs::create_dir_all(remote_clone.join("src")).unwrap();
    fs::write(remote_clone.join("src/only_remote.go"), "package b\n").unwrap();

    let db = MapDb::open_for_pack(&pack_dir).unwrap();
    db.conn()
        .execute(
            "INSERT INTO sources(source_id,kind,name,locator,digest,status,fact_count,last_synced_at) VALUES ('src_local','code_repo','local',?1,'d1','ready',1,'2026-12-28T00:00:00Z')",
            [local_repo.to_string_lossy().as_ref()],
        )
        .unwrap();
    drop(db);

    // Explicit source_id=src_local MUST NOT fall back into .fde/remote-repos/*
    assert!(resolve_safe_editor_target(&pack_dir, Some("src_local"), "src/only_remote.go").is_err());

    // Resolved path must not leak Windows \\?\ verbatim prefix
    let res = open_in_editor_core(
        &pack_dir,
        Some("src_local"),
        "src/only_local.go",
        Some(5),
        Some("vscode"),
        Some("__missing_bin_for_test__"),
    )
    .unwrap();
    let rp = res.resolved_path.unwrap();
    assert!(!rp.starts_with(r"\\?\"), "must strip Windows verbatim prefix, got: {rp}");

    let _ = fs::remove_dir_all(&pack_dir);
    let _ = fs::remove_dir_all(&local_repo);
}
