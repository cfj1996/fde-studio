use super::*;
use base64::{engine::general_purpose::STANDARD as B64, Engine as _};
use std::collections::BTreeMap;
use std::fs;
use std::io::{Read, Write};
use std::net::TcpListener;
use std::path::{Path, PathBuf};
use std::sync::atomic::{AtomicU64, Ordering};
use std::thread;

static TMP_COUNTER: AtomicU64 = AtomicU64::new(1);

fn make_temp_dir(prefix: &str) -> PathBuf {
    let n = TMP_COUNTER.fetch_add(1, Ordering::Relaxed);
    let dir = std::env::temp_dir().join(format!(
        "fde-bizpack-studio-test-{prefix}-{}-{n}",
        std::process::id()
    ));
    let _ = fs::remove_dir_all(&dir);
    fs::create_dir_all(&dir).expect("create temp dir");
    dir
}

#[test]
fn s1_minimal_create_generates_six_layer_skeleton_without_env_or_secrets() {
    let root = make_temp_dir("s1-create");
    let pack_dir = root.join("kp-mall-pack");
    let summary = create_bizpack_project("KP Mall", &pack_dir).expect("create project");

    assert_eq!(summary.id, "kp-mall");
    assert_eq!(summary.name, "KP Mall");
    assert_eq!(summary.version, "0.1.0");
    assert!(pack_dir.join("pack.yaml").is_file());
    for layer in ["shared", "requests", "objects", "operations", "ui", "evidence", "tests"] {
        assert!(pack_dir.join(layer).is_dir(), "missing layer dir {layer}");
    }

    let yaml = fs::read_to_string(pack_dir.join("pack.yaml")).expect("read pack.yaml");
    assert!(yaml.contains("apiVersion: bizpack.fde.dev/v0.2"));
    assert!(!yaml.contains("baseUrl"));
    assert!(!yaml.contains("base_url"));
    assert!(!yaml.contains("Bearer"));
    assert!(!pack_dir.join(".fde-local.json").exists());
    assert_no_env_or_secrets_in_pack_dir(&pack_dir).expect("pack_dir must be clean");

    let _ = fs::remove_dir_all(&root);
}

#[test]
fn s2_secret_vault_encrypts_token_outside_pack_dir_and_detects_tampering() {
    let root = make_temp_dir("s2-vault");
    let pack_dir = root.join("my-pack");
    let vault_dir = root.join("isolated-vault");
    create_bizpack_project("My Pack", &pack_dir).expect("create pack");

    let vault = LocalSecretVault::with_dir(&vault_dir);
    let secret_token = "c3_super_secret_token_99887766";
    let mut ctx = BTreeMap::new();
    ctx.insert("tenant_id".to_string(), "t-100".to_string());

    let view = vault
        .save_local_env(
            pack_dir.to_str().unwrap(),
            "https://staging.kp.example.com",
            ctx.clone(),
            Some(secret_token),
        )
        .expect("save local env");
    assert!(view.has_token);
    assert_eq!(view.base_url, "https://staging.kp.example.com");
    assert_eq!(view.context_defaults, ctx);

    // LocalEnvView JSON must NEVER contain the raw token
    let view_json = serde_json::to_string(&view).unwrap();
    assert!(!view_json.contains(secret_token));

    // pack_dir must NEVER contain .fde-local.json or raw token
    assert!(!pack_dir.join(".fde-local.json").exists());
    assert_no_env_or_secrets_in_pack_dir(&pack_dir).expect("pack_dir remains secret-free");

    // Vault file on disk must NOT contain plaintext token
    let mut vault_files = Vec::new();
    for entry in fs::read_dir(&vault_dir).unwrap() {
        let p = entry.unwrap().path();
        if p.extension().and_then(|e| e.to_str()) == Some("json") {
            let raw = fs::read_to_string(&p).unwrap();
            assert!(!raw.contains(secret_token), "vault file leaked plaintext token!");
            vault_files.push(p);
        }
    }
    assert_eq!(vault_files.len(), 1);

    // Decrypting via internal API succeeds
    let decrypted = vault.read_secret_token(pack_dir.to_str().unwrap()).unwrap();
    assert_eq!(decrypted.as_deref(), Some(secret_token));

    // Preserving token when token_opt is None
    let view2 = vault
        .save_local_env(pack_dir.to_str().unwrap(), "https://staging2.kp.example.com", ctx, None)
        .unwrap();
    assert!(view2.has_token);
    assert_eq!(
        vault.read_secret_token(pack_dir.to_str().unwrap()).unwrap().as_deref(),
        Some(secret_token)
    );

    // Vault inside pack_dir must be rejected
    let bad_vault = LocalSecretVault::with_dir(pack_dir.join("vault"));
    assert!(bad_vault
        .save_local_env(pack_dir.to_str().unwrap(), "https://x.test", BTreeMap::new(), Some("tok"))
        .is_err());

    // Tampering with ciphertext must fail HMAC authentication
    let vf = &vault_files[0];
    let mut val: serde_json::Value = serde_json::from_str(&fs::read_to_string(vf).unwrap()).unwrap();
    val["token_envelope"]["ciphertext_b64"] = serde_json::Value::String(B64.encode(b"tampered-bytes"));
    fs::write(vf, serde_json::to_string_pretty(&val).unwrap()).unwrap();
    let err = vault.read_secret_token(pack_dir.to_str().unwrap()).unwrap_err();
    assert!(err.contains("HMAC"), "expected HMAC failure, got: {err}");

    let _ = fs::remove_dir_all(&root);
}

#[test]
fn s2_secret_guard_blocks_env_baseurl_bearer_and_c3_token_in_pack_dir() {
    assert!(assert_no_env_or_secrets_in_content("pack.yaml", "baseUrl: https://prod.corp").is_err());
    assert!(assert_no_env_or_secrets_in_content("pack.yaml", "base_url: http://10.0.0.1").is_err());
    assert!(assert_no_env_or_secrets_in_content("req.yaml", "Authorization: Bearer eyJhbGciOiJIUzI1NiJ9").is_err());
    assert!(assert_no_env_or_secrets_in_content("req.yaml", "x-c3-token: abcdef123456").is_err());
    assert!(assert_no_env_or_secrets_in_content("req.yaml", "access_token: secret_12345").is_err());
    // Safe structural connector/auth_binding declaration (header name + slot only, zero plaintext value) MUST pass
    assert!(assert_no_env_or_secrets_in_content(
        "pack.yaml",
        "connectors:\n  kp_main:\n    base_url_slot: kp_mall_api\n    auth_binding:\n      source: user_oauth\n      in: header\n      name: x-c3-token\n      prefix: \"\"\n"
    ).is_ok());

    let root = make_temp_dir("s2-guard");
    create_bizpack_project("Guard Test", &root).unwrap();
    // Attempt saving an operation whose rule/title leaks a Bearer token must be rejected
    let leaky_op = BizOperationDraft {
        id: "mall.leaky".to_string(),
        object: "mall.product".to_string(),
        role: "create".to_string(),
        aspect: "basic".to_string(),
        title: "Use Bearer supersecrettoken123".to_string(),
        when_to_use: String::new(),
        permission_keys: vec![],
        confirm: "required".to_string(),
        commit_mode: "direct".to_string(),
        commit_call: String::new(),
        merge_group: None,
        rules: vec![],
        evidence: vec![],
    };
    assert!(save_bizpack_operation(&root, leaky_op).is_err());
    assert!(!root.join("operations/mall_leaky.yaml").exists());

    // Plaintext token in .fde-local.json inside pack_dir must be caught
    fs::write(root.join(".fde-local.json"), r#"{"token":"plaintext_secret"}"#).unwrap();
    assert!(assert_no_env_or_secrets_in_pack_dir(&root).is_err());

    let _ = fs::remove_dir_all(&root);
}

#[test]
fn s3_importers_parse_routes_openapi_har_and_curl_while_stripping_auth_headers() {
    // 1. JSON menu tree
    let menu_json = r#"[
      { "id": "goods", "title": "商品管理", "children": [
        { "id": "goods_list", "title": "商品列表", "path": "/product/list" },
        { "id": "material_lib", "title": "素材管理", "path": "/material/list", "status": "out_of_scope" }
      ]}
    ]"#;
    let scopes = import_routes(menu_json, "json").expect("import json routes");
    assert_eq!(scopes.len(), 2);
    assert_eq!(scopes[0].menu, "商品管理/商品列表");
    assert_eq!(scopes[0].status, "in_scope");
    assert_eq!(scopes[1].status, "out_of_scope");

    // 2. Vue/React router JS/TS
    let vue_router = r#"
      export const routes = [
        { path: '/admin/products', name: 'ProductList', meta: { title: '商品列表' } },
        { path: '/admin/orders', name: 'OrderList', title: '订单管理' }
      ];
    "#;
    let vue_scopes = import_routes(vue_router, "vue").expect("import vue routes");
    assert_eq!(vue_scopes.len(), 2);
    assert_eq!(vue_scopes[0].path.as_deref(), Some("/admin/products"));
    assert_eq!(vue_scopes[1].menu, "订单管理");

    // 3. OpenAPI 3 YAML
    let openapi_yaml = r#"
openapi: 3.0.3
info: { title: Mall API, version: "1.0" }
paths:
  /admin/products/{id}:
    get:
      operationId: getProduct
      summary: 获取商品详情
      parameters:
        - { name: id, in: path, required: true }
        - { name: Authorization, in: header }
    delete:
      operationId: deleteProduct
      summary: 删除商品
  /admin/products:
    post:
      operationId: createProduct
      summary: 创建商品
      requestBody:
        content:
          application/json:
            schema:
              type: object
              properties:
                name: { type: string }
                price: { type: string }
"#;
    let oas = import_openapi(openapi_yaml).expect("import openapi");
    assert_eq!(oas.requests.len(), 3);
    assert_eq!(oas.operations.len(), 3);
    assert!(oas.stripped_headers.contains(&"authorization".to_string()));
    let get_req = oas.requests.iter().find(|r| r.method == "GET").unwrap();
    assert_eq!(get_req.effect, "read");
    assert!(get_req.path_params.contains_key("id"));
    assert!(!get_req.headers.contains_key("Authorization"));
    let del_req = oas.requests.iter().find(|r| r.method == "DELETE").unwrap();
    assert_eq!(del_req.effect, "destructive");
    let post_req = oas.requests.iter().find(|r| r.method == "POST").unwrap();
    assert_eq!(post_req.effect, "write");
    assert!(post_req.body_fields.contains_key("price"));

    // 4. HAR JSON with sensitive headers
    let har_json = r#"{
      "log": {
        "entries": [{
          "request": {
            "method": "POST",
            "url": "https://legacy.kp.internal/admin/product/save?site=cn",
            "headers": [
              { "name": "Authorization", "value": "Bearer live-secret-123" },
              { "name": "Cookie", "value": "JSESSIONID=secret" },
              { "name": "x-c3-token", "value": "c3-secret-token" },
              { "name": "X-Api-Key", "value": "api-key-secret" },
              { "name": "X-Tenant-Code", "value": "kp" }
            ],
            "postData": { "text": "{\"name\":\"MacBook\",\"price\":\"9999.00\"}" }
          }
        }]
      }
    }"#;
    let har = import_har_or_curl(har_json).expect("import har");
    assert_eq!(har.requests.len(), 1);
    assert_eq!(har.requests[0].path, "/admin/product/save");
    assert!(har.requests[0].query.contains_key("site"));
    assert!(har.requests[0].body_fields.contains_key("name"));
    assert_eq!(har.requests[0].headers.get("X-Tenant-Code").map(String::as_str), Some("kp"));
    let har_serialized = serde_json::to_string(&har).unwrap();
    assert!(!har_serialized.contains("live-secret-123"));
    assert!(!har_serialized.contains("JSESSIONID"));
    assert!(!har_serialized.contains("c3-secret-token"));
    assert!(!har_serialized.contains("api-key-secret"));
    assert!(!har_serialized.contains("legacy.kp.internal"));
    for expected in ["authorization", "cookie", "x-api-key", "x-c3-token"] {
        assert!(har.stripped_headers.contains(&expected.to_string()), "missing stripped {expected}");
    }

    // 5. curl CLI string with sensitive headers
    let curl_cmd = r#"curl -X POST 'https://admin.kp.local/admin/sku/level-price?mode=batch' \
      -H 'Authorization: Bearer topsecret' \
      -H 'x-auth-token: auth-secret-xyz' \
      -H 'Set-Cookie: sid=bad' \
      -H 'X-Client-App: studio' \
      -b 'session=abc' \
      -d '{"product_id":"100","vip_price":"88.00"}'"#;
    let curl = import_har_or_curl(curl_cmd).expect("import curl");
    assert_eq!(curl.requests.len(), 1);
    assert_eq!(curl.requests[0].method, "POST");
    assert_eq!(curl.requests[0].path, "/admin/sku/level-price");
    assert_eq!(curl.requests[0].headers.get("X-Client-App").map(String::as_str), Some("studio"));
    let curl_serialized = serde_json::to_string(&curl).unwrap();
    assert!(!curl_serialized.contains("topsecret"));
    assert!(!curl_serialized.contains("auth-secret-xyz"));
    assert!(!curl_serialized.contains("admin.kp.local"));
    for expected in ["authorization", "cookie", "set-cookie", "x-auth-token"] {
        assert!(curl.stripped_headers.contains(&expected.to_string()), "missing stripped {expected}");
    }
}

#[test]
fn s4_and_s5_workspace_roundtrip_conflict_resolution_and_lf_rescan() {
    let root = make_temp_dir("s4-s5");
    let pack_dir = root.join("pack");
    let src_dir = root.join("src");
    let vault_dir = root.join("vault");
    create_bizpack_project("Rescan Mall", &pack_dir).unwrap();

    // Save scopes, object, operation
    let scopes = vec![
        ScopeItem {
            id: "product_mgmt".into(),
            menu: "商品管理/商品列表".into(),
            path: Some("/product/list".into()),
            status: "in_scope".into(),
            phase: Some(1),
            fallback_note: None,
            legacy_page_path: None,
            object_ids: vec!["mall.product".into()],
        },
        ScopeItem {
            id: "material_lib".into(),
            menu: "素材库".into(),
            path: None,
            status: "out_of_scope".into(),
            phase: None,
            fallback_note: Some("本期直接上传".into()),
            legacy_page_path: Some("/admin/material".into()),
            object_ids: vec![],
        },
    ];
    save_bizpack_scope(&pack_dir, scopes).unwrap();
    save_bizpack_object(
        &pack_dir,
        BizObjectDraft {
            id: "mall.product".into(),
            scope_ref: "product_mgmt".into(),
            title: "商品".into(),
            identity_key: "id".into(),
            identity_display: "name".into(),
            summary_fields: vec!["id".into(), "name".into()],
            mapping_id: String::new(),
            fields: vec![BizFieldDraft {
                name: "price".into(),
                title: "原价".into(),
                field_type: "string".into(),
                wire: Some("min_prc".into()),
                codec: Some("mall.money_fen".into()),
                r#ref: None,
                enum_values: vec![],
                sensitivity: None,
                opaque_to_llm: false,
                required: true,
            }],
            relations: vec![],
            evidence: vec!["ev.entity".into()],
            validation: BizObjectValidation::default(),
        },
    )
    .unwrap();
    save_bizpack_operation(
        &pack_dir,
        BizOperationDraft {
            id: "mall.product.set_level_price".into(),
            object: "mall.product".into(),
            role: "action".into(),
            aspect: "level_price".into(),
            title: "配置等级价".into(),
            when_to_use: "配置等级价".into(),
            permission_keys: vec!["price:set".into()],
            confirm: "required".into(),
            commit_mode: "direct".into(),
            commit_call: "mall.level.save".into(),
            merge_group: None,
            rules: vec![BizRuleDraft {
                id: "r_floor".into(),
                expr: "decimal(input.price) > decimal('0')".into(),
                message: "价格必须大于0".into(),
                evidence: vec!["ev.validator".into()],
                confirmed_by: None,
            }],
            evidence: vec!["ev.validator".into()],
        },
    )
    .unwrap();

    // Create 3 source files: (1) CRLF ok, (2) shifted lines, (3) drifted content, plus (4) missing
    fs::create_dir_all(src_dir.join("java")).unwrap();
    let entity_lf = "line1\npublic class ProductDO {\n  Long id;\n}\n";
    let (entity_hash, _) = normalize_and_hash_slice(entity_lf.as_bytes(), "2-4", "ProductDO", "").unwrap();
    // Write CRLF version on disk — must still match LF hash!
    fs::write(src_dir.join("java/ProductDO.java"), entity_lf.replace('\n', "\r\n")).unwrap();

    let validator_orig = "package v;\npublic void validateLevelPrice() {\n  checkFloor();\n}\n";
    let (val_hash, _) = normalize_and_hash_slice(validator_orig.as_bytes(), "2-4", "Validator.validateLevelPrice", "").unwrap();
    // Shift down by 2 comment lines on disk -> status should be "shifted"
    let validator_shifted = "// header1\n// header2\npackage v;\npublic void validateLevelPrice() {\n  checkFloor();\n}\n";
    fs::write(src_dir.join("java/Validator.java"), validator_shifted).unwrap();

    // Drifted file
    fs::write(src_dir.join("java/Drifted.java"), "a\nmodified_code()\nc\n").unwrap();

    // Write evidence + open conflict YAML
    let ev_yaml = format!(
        r#"apiVersion: bizpack.fde.dev/v0.2
kind: evidence
id: ev.entity
source_type: code
material: backend
locator:
  file: java/ProductDO.java
  symbol: ProductDO
  lines: "2-4"
content_hash: {entity_hash}
reproducible: true
---
apiVersion: bizpack.fde.dev/v0.2
kind: evidence
id: ev.validator
source_type: code
material: backend
locator:
  file: java/Validator.java
  symbol: Validator.validateLevelPrice
  lines: "2-4"
content_hash: {val_hash}
reproducible: true
---
apiVersion: bizpack.fde.dev/v0.2
kind: evidence
id: ev.drifted
source_type: code
material: backend
locator:
  file: java/Drifted.java
  symbol: Drifted.run
  lines: "1-3"
content_hash: sha256:0000000000000000000000000000000000000000000000000000000000000000
reproducible: true
---
apiVersion: bizpack.fde.dev/v0.2
kind: evidence
id: ev.missing
source_type: doc
material: docs
locator:
  file: docs/gone.md
  symbol: Gone
  lines: "1-5"
content_hash: sha256:1111111111111111111111111111111111111111111111111111111111111111
reproducible: true
---
apiVersion: bizpack.fde.dev/v0.2
kind: conflict
id: mall.conflict.price
subject: "operation:mall.product.set_level_price#/rules/r_floor"
code_says:
  text: "等级价 <= 原价"
  evidence: ev.validator
doc_says:
  text: "等级价 >= 成本价"
  evidence: ev.missing
default: code
status: open
"#
    );
    fs::write(pack_dir.join("evidence/product.yaml"), ev_yaml).unwrap();

    // Rescan before conflict resolution
    let report = rescan_evidence(&pack_dir, &src_dir).expect("rescan");
    assert_eq!(report.total_evidence, 4);
    assert_eq!(report.shifted_count, 1);
    assert_eq!(report.drifted_count, 1);
    assert_eq!(report.missing_count, 1);
    assert_eq!(report.unresolved_conflicts, 1);
    assert_eq!(report.entries.iter().find(|e| e.evidence_id == "ev.entity").unwrap().status, "ok");
    assert_eq!(report.entries.iter().find(|e| e.evidence_id == "ev.validator").unwrap().status, "shifted");
    assert_eq!(report.entries.iter().find(|e| e.evidence_id == "ev.drifted").unwrap().status, "drifted");
    assert_eq!(report.entries.iter().find(|e| e.evidence_id == "ev.missing").unwrap().status, "missing");
    assert!(report.affected_operations.contains(&"mall.product.set_level_price".to_string()));
    assert!(!report.affected_objects.contains(&"mall.product".to_string()));

    // Resolve conflict -> unresolved_conflicts drops to 0
    let resolved = resolve_bizpack_conflict(
        &pack_dir,
        "mall.conflict.price",
        "code",
        "dev@kp",
        "以代码实现为准",
    )
    .expect("resolve conflict");
    assert_eq!(resolved.status, "resolved");
    assert_eq!(resolved.resolution.as_ref().unwrap().adopted, "code");

    let report2 = rescan_evidence(&pack_dir, &src_dir).expect("rescan after resolve");
    assert_eq!(report2.unresolved_conflicts, 0);

    // Load full workspace snapshot
    let vault = LocalSecretVault::with_dir(&vault_dir);
    let snap = load_bizpack_workspace(&pack_dir, &vault).expect("load workspace");
    assert_eq!(snap.scopes.len(), 2);
    assert_eq!(snap.objects.len(), 1);
    assert_eq!(snap.operations.len(), 1);
    assert_eq!(snap.conflicts.len(), 1);
    assert_eq!(snap.conflicts[0].status, "resolved");
    assert!(!snap.local_env.has_token);

    let _ = fs::remove_dir_all(&root);
}

#[test]
fn loads_real_kp_mall_testdata_pack_cleanly() {
    let manifest_dir = Path::new(env!("CARGO_MANIFEST_DIR"));
    let kp_mall = manifest_dir.join("../../hub/pkg/bizpack/testdata/kp-mall");
    if !kp_mall.is_dir() {
        return;
    }
    assert_no_env_or_secrets_in_pack_dir(&kp_mall).expect("kp-mall must pass secret guard");
    let vault = LocalSecretVault::with_dir(make_temp_dir("kp-mall-vault"));
    let snap = load_bizpack_workspace(&kp_mall, &vault).expect("load kp-mall");
    assert_eq!(snap.manifest.id, "kp-mall");
    assert_eq!(snap.scopes.len(), 2);
    assert!(snap.objects.iter().any(|o| o.id == "mall.product" && o.mapping_id == "mall.product_wire"));
    assert!(!snap.requests.is_empty());
    assert!(!snap.operations.is_empty());
    assert!(!snap.evidence.is_empty());
    assert_eq!(snap.conflicts.len(), 1);
    assert_eq!(snap.conflicts[0].status, "resolved");
}

#[test]
fn upload_pack_to_hub_posts_octet_stream_with_bearer_auth() {
    let listener = TcpListener::bind("127.0.0.1:0").expect("bind mock hub");
    let addr = listener.local_addr().unwrap();
    let payload_bytes = b"MOCK-FDEPACK-ARCHIVE-BYTES";
    let expected_len = payload_bytes.len();

    let server = thread::spawn(move || {
        let (mut stream, _) = listener.accept().unwrap();
        let mut buf = vec![0u8; 4096];
        let n = stream.read(&mut buf).unwrap();
        let req_text = String::from_utf8_lossy(&buf[..n]).to_string();
        assert!(req_text.starts_with("POST /control/v2/bizruntime/packs/upload HTTP/1.1"));
        assert!(req_text.to_ascii_lowercase().contains("authorization: bearer hub-dev-token"));
        assert!(req_text.to_ascii_lowercase().contains("content-type: application/octet-stream"));
        assert!(req_text.to_ascii_lowercase().contains(&format!("content-length: {expected_len}")));

        let body = r#"{"pack_id":"kp-mall","version":"1.0.1","bundle_sha256":"sha256:abcd","security_epoch":2,"uploaded_by":"dev@kp","uploaded_at":"2026-12-30T12:00:00Z"}"#;
        let resp = format!(
            "HTTP/1.1 201 Created\r\nContent-Type: application/json\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{}",
            body.len(),
            body
        );
        stream.write_all(resp.as_bytes()).unwrap();
    });

    let res = upload_pack_to_hub(
        &format!("http://{addr}"),
        "hub-dev-token",
        &B64.encode(payload_bytes),
    )
    .expect("upload to mock hub");
    server.join().unwrap();

    assert!(res.uploaded);
    assert_eq!(res.pack_id, "kp-mall");
    assert_eq!(res.version, "1.0.1");
    assert_eq!(res.bundle_sha256, "sha256:abcd");
    assert_eq!(res.security_epoch, 2);
}

#[test]
fn yaml_roundtrip_preserves_all_object_operation_and_scope_fields() {
    let root = make_temp_dir("yaml-roundtrip");
    let pack_dir = root.join("pack");
    let vault = LocalSecretVault::with_dir(root.join("vault"));
    create_bizpack_project("Roundtrip Mall", &pack_dir).unwrap();

    save_bizpack_scope(
        &pack_dir,
        vec![ScopeItem {
            id: "product_mgmt".into(),
            menu: "商品管理".into(),
            path: Some("/product".into()),
            status: "in_scope".into(),
            phase: Some(1),
            fallback_note: None,
            legacy_page_path: None,
            object_ids: vec!["mall.product".into(), "mall.sku".into()],
        }],
    )
    .unwrap();

    save_bizpack_object(
        &pack_dir,
        BizObjectDraft {
            id: "mall.product".into(),
            scope_ref: "product_mgmt".into(),
            title: "商品".into(),
            identity_key: "id".into(),
            identity_display: "name".into(),
            summary_fields: vec!["id".into(), "spu_code".into(), "price".into()],
            mapping_id: String::new(),
            fields: vec![
                BizFieldDraft {
                    name: "cost_price".into(),
                    title: "成本价".into(),
                    field_type: "string".into(),
                    wire: Some("cost_prc".into()),
                    codec: Some("mall.money_fen".into()),
                    r#ref: Some("type:mall.Money".into()),
                    enum_values: vec![],
                    sensitivity: Some("confidential".into()),
                    opaque_to_llm: false,
                    required: true,
                },
                BizFieldDraft {
                    name: "status".into(),
                    title: "状态".into(),
                    field_type: "string".into(),
                    wire: None,
                    codec: None,
                    r#ref: None,
                    enum_values: vec!["on_sale".into(), "off_sale".into()],
                    sensitivity: None,
                    opaque_to_llm: true,
                    required: false,
                },
            ],
            relations: vec![
                BizRelationDraft {
                    name: "skus".into(),
                    to: "mall.sku".into(),
                    cardinality: "many".into(),
                    load_request: Some("mall.sku.list".into()),
                    out_of_scope: false,
                    fallback_hint: None,
                    legacy_page_path: None,
                },
                BizRelationDraft {
                    name: "materials".into(),
                    to: "mall.material".into(),
                    cardinality: "many".into(),
                    load_request: None,
                    out_of_scope: true,
                    fallback_hint: Some("本期直接上传".into()),
                    legacy_page_path: Some("/admin/material/pick".into()),
                },
            ],
            evidence: vec!["mall.ev.product".into()],
            validation: BizObjectValidation::default(),
        },
    )
    .unwrap();

    save_bizpack_operation(
        &pack_dir,
        BizOperationDraft {
            id: "mall.product.set_level_price".into(),
            object: "mall.product".into(),
            role: "action".into(),
            aspect: "level_price".into(),
            title: "配置等级价".into(),
            when_to_use: "配置等级价".into(),
            permission_keys: vec!["price:set".into(), "product:edit".into()],
            confirm: "required".into(),
            commit_mode: "read_modify_write".into(),
            commit_call: "mall.product.save_full".into(),
            merge_group: Some("product_create_and_price".into()),
            rules: vec![BizRuleDraft {
                id: "r_floor".into(),
                expr: "decimal(input.price) > decimal('0')".into(),
                message: "价格必须大于0".into(),
                evidence: vec!["ev.validator".into()],
                confirmed_by: Some("dev@kp".into()),
            }],
            evidence: vec!["ev.ctrl".into()],
        },
    )
    .unwrap();

    let snap = load_bizpack_workspace(&pack_dir, &vault).expect("reload workspace");
    assert_eq!(snap.scopes[0].object_ids, vec!["mall.product", "mall.sku"]);

    let obj = &snap.objects[0];
    assert_eq!(obj.summary_fields, vec!["id", "spu_code", "price"]);
    let cost = obj.fields.iter().find(|f| f.name == "cost_price").unwrap();
    assert!(cost.required);
    assert_eq!(cost.sensitivity.as_deref(), Some("confidential"));
    assert_eq!(cost.r#ref.as_deref(), Some("type:mall.Money"));
    assert_eq!(cost.wire.as_deref(), Some("cost_prc"));
    assert_eq!(cost.codec.as_deref(), Some("mall.money_fen"));
    let status = obj.fields.iter().find(|f| f.name == "status").unwrap();
    assert!(status.opaque_to_llm);
    assert_eq!(status.enum_values, vec!["on_sale", "off_sale"]);
    let skus = obj.relations.iter().find(|r| r.name == "skus").unwrap();
    assert_eq!(skus.load_request.as_deref(), Some("mall.sku.list"));
    let mats = obj.relations.iter().find(|r| r.name == "materials").unwrap();
    assert!(mats.out_of_scope);
    assert_eq!(mats.fallback_hint.as_deref(), Some("本期直接上传"));
    assert_eq!(mats.legacy_page_path.as_deref(), Some("/admin/material/pick"));

    let op = &snap.operations[0];
    assert_eq!(op.permission_keys, vec!["price:set", "product:edit"]);
    assert_eq!(op.merge_group.as_deref(), Some("product_create_and_price"));
    assert_eq!(op.rules[0].confirmed_by.as_deref(), Some("dev@kp"));

    let _ = fs::remove_dir_all(&root);
}

#[test]
fn utf8_multibyte_symbol_shift_never_panics() {
    // Token starts with multi-byte UTF-8 and ends with ASCII ident char (`1`),
    // so matching `价格v1` against `价格v10` fails the right boundary and advances `off`.
    let orig = "intro\n# 价格v10 说明\n# 价格v1 正式规则\nbody\n";
    let (expected_hash, _) = normalize_and_hash_slice(orig.as_bytes(), "2-4", "价格v1", "").unwrap();
    let shifted = "// pad1\n// pad2\nintro\n# 价格v10 说明\n# 价格v1 正式规则\nbody\n";
    let (_actual, is_shifted) =
        normalize_and_hash_slice(shifted.as_bytes(), "2-4", "价格v1", &expected_hash).unwrap();
    assert!(is_shifted, "expected UTF-8 multi-byte symbol shift to be detected without panicking");
}

#[test]
fn ui_section_and_ui_view_roundtrip_and_secret_guard() {
    let root = make_temp_dir("ui_roundtrip");
    let pack_dir = root.join("pack");
    create_bizpack_project("UI Demo", &pack_dir).expect("create project");
    let vault = LocalSecretVault::with_dir(root.join("vault"));

    let sec = BizUISectionDraft {
        id: "mall.ui.order_create".into(),
        for_operation: "mall.order.create".into(),
        extends: Some("auto".into()),
        title: "新建采购单".into(),
        preferred_surface: "hosted_view".into(),
        overrides: serde_json::json!({
            "fields": {
                "line_items": {
                    "widget": "record_list",
                    "nested_mode": "sub_drawer",
                    "record_columns": [
                        {"name": "sku", "label": "SKU", "type": "string", "widget": "text_input"}
                    ]
                }
            }
        }),
    };
    save_bizpack_ui_section(&pack_dir, sec.clone()).expect("save ui_section");

    let view = BizUIViewDraft {
        id: "mall.ui.sales_overview".into(),
        for_operation: "mall.sales.summary".into(),
        title: "销售总览".into(),
        preferred_surface: "side_panel".into(),
        blocks: vec![serde_json::json!({
            "id": "trend",
            "type": "chart",
            "chart_type": "line",
            "x_field": "day",
            "y_fields": [{"field": "gmv", "label": "GMV"}]
        })],
    };
    save_bizpack_ui_view(&pack_dir, view.clone()).expect("save ui_view");

    // Secret in UI override must be rejected
    let bad_sec = BizUISectionDraft {
        id: "mall.ui.bad".into(),
        for_operation: "mall.order.create".into(),
        extends: Some("auto".into()),
        title: "Bearer secret_token_123456".into(),
        preferred_surface: "side_panel".into(),
        overrides: serde_json::json!({}),
    };
    assert!(save_bizpack_ui_section(&pack_dir, bad_sec).is_err());

    let snap = load_bizpack_workspace(&pack_dir, &vault).expect("reload workspace");
    assert_eq!(snap.ui_sections.len(), 1);
    assert_eq!(snap.ui_sections[0].id, sec.id);
    assert_eq!(snap.ui_sections[0].preferred_surface, "hosted_view");
    assert_eq!(snap.ui_views.len(), 1);
    assert_eq!(snap.ui_views[0].id, view.id);
    assert!(snap.manifest.includes.contains(&"ui/mall_ui_order_create.yaml".to_string()));
    assert!(snap.manifest.includes.contains(&"ui/mall_ui_sales_overview.yaml".to_string()));

    let _ = fs::remove_dir_all(&root);
}

#[test]
fn s_flowlang_files_list_save_and_guards() {
    let root = make_temp_dir("flowlang-files");
    let pack_dir = root.join("mall-pack");
    create_bizpack_project("Mall FlowLang", &pack_dir).expect("create pack");

    // Listing empty pack_dir returns empty arrays and creates NO apis/ or flows/ dirs
    let empty = bizpack_list_flowlang_files(pack_dir.to_string_lossy().into_owned())
        .expect("list empty");
    assert!(empty.apis.is_empty());
    assert!(empty.flows.is_empty());
    assert!(!pack_dir.join("apis").exists());
    assert!(!pack_dir.join("flows").exists());

    // Saving valid .api and .flow files succeeds atomically
    let api_src = "connector mall_erp { protocol: http }\ntype Order { id: string }\n";
    let flow_src = "import mall from \"./mall.api\"\nflow orders { output { ok: true } }\n";
    let saved_api = bizpack_save_flowlang_file(
        pack_dir.to_string_lossy().into_owned(),
        "apis/mall.api".into(),
        api_src.into(),
    )
    .expect("save apis/mall.api");
    assert_eq!(saved_api.path, "apis/mall.api");
    let saved_flow = bizpack_save_flowlang_file(
        pack_dir.to_string_lossy().into_owned(),
        "flows/orders.flow".into(),
        flow_src.into(),
    )
    .expect("save flows/orders.flow");
    assert_eq!(saved_flow.path, "flows/orders.flow");

    let snap = bizpack_list_flowlang_files(pack_dir.to_string_lossy().into_owned())
        .expect("list saved");
    assert_eq!(snap.apis.len(), 1);
    assert_eq!(snap.apis[0].path, "apis/mall.api");
    assert_eq!(snap.apis[0].content, api_src);
    assert_eq!(snap.flows.len(), 1);
    assert_eq!(snap.flows[0].path, "flows/orders.flow");
    assert_eq!(snap.flows[0].content, flow_src);

    // Path traversal, wrong prefix/ext, hidden files rejected
    for bad_path in [
        "../evil.api",
        "apis/../evil.api",
        "apis/bad.txt",
        "flows/bad.api",
        "objects/prod.yaml",
        "apis/.api",
        "apis/.hidden.api",
        "/etc/passwd.api",
    ] {
        assert!(
            bizpack_save_flowlang_file(
                pack_dir.to_string_lossy().into_owned(),
                bad_path.into(),
                "connector x { protocol: http }\n".into(),
            )
            .is_err(),
            "expected bad path '{bad_path}' to be rejected"
        );
    }

    // Secret / base_url literals rejected and not written to disk
    for bad_content in [
        "base_url: https://prod.corp.com\n",
        "// Bearer eyJhbGciOiJIUzI1NiJ9.abcdef\n",
        "api_key = \"sk-1234567890abcdef\"\n",
    ] {
        assert!(
            bizpack_save_flowlang_file(
                pack_dir.to_string_lossy().into_owned(),
                "apis/secret.api".into(),
                bad_content.into(),
            )
            .is_err(),
            "expected secret content to be rejected"
        );
    }
    assert!(!pack_dir.join("apis/secret.api").exists());

    let _ = fs::remove_dir_all(&root);
}
