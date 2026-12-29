//! Unit tests for strict live-verify host allowlist, bare IP rejection, and real HTTP method guard (T019 · SC-002).

use crate::guard_allowlist::{
    enforce_live_verify_guard, enforce_redirect_target, is_bare_ip_or_metadata_host,
    is_http_method_mutation, ERR_BARE_IP_FORBIDDEN, ERR_CROSS_ORIGIN_WRITE_REDIRECT_BLOCKED,
    ERR_DISGUISED_MUTATION_BLOCKED, ERR_HOST_NOT_IN_ALLOWLIST, ERR_PROD_ENV_FORBIDDEN,
};

#[test]
fn rejects_non_allowlisted_host_and_empty_allowlist() {
    let err = enforce_live_verify_guard(
        "staging",
        "https://api.prod.example.com/orders/cancel",
        "POST",
        "mutation",
        &["test-wms.internal".to_string()],
    )
    .unwrap_err();
    assert!(err.contains(ERR_HOST_NOT_IN_ALLOWLIST), "unexpected err: {err}");

    let empty_err = enforce_live_verify_guard(
        "dev",
        "https://test-wms.internal/orders",
        "GET",
        "query",
        &[],
    )
    .unwrap_err();
    assert!(empty_err.contains(ERR_HOST_NOT_IN_ALLOWLIST), "unexpected err: {empty_err}");
}

#[test]
fn rejects_bare_ipv4_ipv6_and_cloud_metadata_hosts() {
    for raw in [
        "http://10.0.0.5:8080/api/order",
        "http://127.0.0.1:9000/api/order",
        "http://169.254.169.254/latest/meta-data/",
        "http://100.100.100.200/latest/meta-data/",
        "http://[::1]:8080/api/order",
        "http://metadata.google.internal/computeMetadata/v1/",
    ] {
        assert!(is_bare_ip_or_metadata_host(raw), "expected bare/metadata rejection for {raw}");
        let err = enforce_live_verify_guard(
            "dev",
            raw,
            "GET",
            "query",
            &["10.0.0.5".to_string(), "169.254.169.254".to_string(), "*.internal".to_string()],
        )
        .unwrap_err();
        assert!(err.contains(ERR_BARE_IP_FORBIDDEN), "expected BARE_IP_FORBIDDEN for {raw}, got: {err}");
    }
}

#[test]
fn rejects_prod_env_and_disguised_query_with_post_method() {
    let prod_err = enforce_live_verify_guard(
        "prod",
        "https://test-wms.internal/api/inventory",
        "GET",
        "query",
        &["test-wms.internal".to_string()],
    )
    .unwrap_err();
    assert!(prod_err.contains(ERR_PROD_ENV_FORBIDDEN), "unexpected err: {prod_err}");

    assert!(is_http_method_mutation("POST"));
    assert!(is_http_method_mutation("PUT"));
    assert!(is_http_method_mutation("PATCH"));
    assert!(is_http_method_mutation("DELETE"));
    assert!(!is_http_method_mutation("GET"));
    assert!(!is_http_method_mutation("HEAD"));
    assert!(!is_http_method_mutation("OPTIONS"));

    let disguised = enforce_live_verify_guard(
        "staging",
        "https://test-wms.internal/api/inventory/adjust",
        "POST",
        "query",
        &["test-wms.internal".to_string()],
    )
    .unwrap_err();
    assert!(disguised.contains(ERR_DISGUISED_MUTATION_BLOCKED), "unexpected err: {disguised}");
}

#[test]
fn allows_valid_staging_wildcard_allowlist_and_blocks_cross_origin_write_redirect() {
    let ok = enforce_live_verify_guard(
        "staging",
        "https://wms.staging.corp.internal/api/inventory/adjust",
        "POST",
        "mutation",
        &["*.staging.corp.internal".to_string()],
    )
    .expect("matching wildcard staging host should pass");
    assert!(ok.is_mutation);
    assert_eq!(ok.normalized_host, "wms.staging.corp.internal");

    let redir_err = enforce_redirect_target(
        "https://wms.staging.corp.internal/api/inventory/adjust",
        "https://erp.prod.corp.internal/api/inventory/adjust",
        "POST",
        &["*.staging.corp.internal".to_string()],
    )
    .unwrap_err();
    assert!(
        redir_err.contains(ERR_CROSS_ORIGIN_WRITE_REDIRECT_BLOCKED),
        "unexpected redirect err: {redir_err}"
    );
}
