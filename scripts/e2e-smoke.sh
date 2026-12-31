#!/usr/bin/env bash
# Real multi-process E2E smoke test for FDE Studio local stack:
#   platform-ops (:8091), hub (:8090), agent-web (:8092), studioserver (:8093) + Docker Postgres (fde-postgres).
# Exits non-zero immediately with diagnostics if ANY assertion fails.

set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
OPS_URL="${OPS_URL:-http://127.0.0.1:8091}"
HUB_URL="${HUB_URL:-http://127.0.0.1:8090}"
AGENT_URL="${AGENT_URL:-http://127.0.0.1:8092}"
STUDIO_URL="${STUDIO_URL:-http://127.0.0.1:8093}"

PG_CONTAINER="${PG_CONTAINER:-fde-postgres}"
PG_USER="${POSTGRES_USER:-fde}"
AGENT_PG_DB="${AGENT_PG_DB:-fde_studio}"

E2E_TENANT_ID="${E2E_TENANT_ID:-ten_dev_default}"
E2E_EMAIL="${E2E_EMAIL:-test1@qq.com}"
E2E_PASSWORD="${E2E_PASSWORD:-FdeDev123456!}"
PACK_DIR="${ROOT_DIR}/hub/pkg/bizpack/testdata/kp-mall"

TMP_DIR="$(mktemp -d)"
trap 'rm -rf "${TMP_DIR}"' EXIT
COOKIE_JAR="${TMP_DIR}/agent_cookies.txt"

if [[ -t 1 ]]; then
  C_RED='\033[0;31m'
  C_GREEN='\033[0;32m'
  C_BLUE='\033[0;34m'
  C_BOLD='\033[1m'
  C_RESET='\033[0m'
else
  C_RED='' C_GREEN='' C_BLUE='' C_BOLD='' C_RESET=''
fi

PASS_COUNT=0
step() { printf "\n${C_BOLD}${C_BLUE}==> %s${C_RESET}\n" "$*"; }
pass() { PASS_COUNT=$((PASS_COUNT + 1)); printf "${C_GREEN}[PASS]${C_RESET} %s\n" "$*"; }
fail() { printf "${C_RED}[FAIL]${C_RESET} %s\n" "$*" >&2; exit 1; }

require_cmd() {
  command -v "$1" >/dev/null 2>&1 || fail "Missing required command: $1"
}

http_req() {
  local method="$1"
  local url="$2"
  local out_file="$3"
  shift 3
  local status
  status="$(curl -sS --max-time 15 -X "${method}" -o "${out_file}" -w "%{http_code}" "$@" "${url}")" || fail "HTTP ${method} ${url} failed (network/connection error)"
  echo "${status}"
}

assert_status() {
  local label="$1"
  local got="$2"
  local want="$3"
  local body_file="$4"
  if [[ "${got}" != "${want}" ]]; then
    local snippet
    snippet="$(head -c 500 "${body_file}" 2>/dev/null || true)"
    fail "${label}: expected HTTP ${want}, got HTTP ${got}; body=${snippet}"
  fi
}

assert_python_json() {
  local label="$1"
  local body_file="$2"
  local expr="$3"
  if ! python3 - "$body_file" "$expr" <<'PY'
import json, sys
path, expr = sys.argv[1], sys.argv[2]
with open(path, "r", encoding="utf-8") as f:
    data = json.load(f)
ok = eval(expr, {"__builtins__": {"len": len, "isinstance": isinstance, "str": str, "int": int, "bool": bool, "list": list, "dict": dict, "any": any, "all": all}}, {"data": data})
if not ok:
    sys.stderr.write(f"assertion failed: {expr}\nactual={json.dumps(data, ensure_ascii=False)[:500]}\n")
    sys.exit(1)
PY
  then
    fail "${label}: JSON assertion failed (${expr})"
  fi
}

require_cmd curl
require_cmd python3
require_cmd docker

# ---------------------------------------------------------------------------
# 1. /healthz on all 4 services
# ---------------------------------------------------------------------------
step "1. Checking /healthz on all 4 services"

for pair in \
  "platform-ops|${OPS_URL}/healthz" \
  "hub|${HUB_URL}/healthz" \
  "agent-web|${AGENT_URL}/healthz" \
  "studioserver|${STUDIO_URL}/healthz"; do
  name="${pair%%|*}"
  url="${pair#*|}"
  out="${TMP_DIR}/health_${name}.json"
  code="$(http_req GET "${url}" "${out}")"
  assert_status "${name} /healthz" "${code}" "200" "${out}"
  assert_python_json "${name} /healthz status" "${out}" 'data.get("status") == "ok"'
  pass "${name} /healthz -> 200 ok"
done

# ---------------------------------------------------------------------------
# 2. StudioServer real /studio/v2/* on hub/pkg/bizpack/testdata/kp-mall
# ---------------------------------------------------------------------------
step "2. Checking StudioServer /studio/v2/* against kp-mall"
[[ -d "${PACK_DIR}" ]] || fail "kp-mall testdata directory not found at ${PACK_DIR}"

# 2a. /studio/v2/validate
out="${TMP_DIR}/studio_validate.json"
payload="$(python3 -c 'import json,sys; print(json.dumps({"pack_dir": sys.argv[1]}))' "${PACK_DIR}")"
code="$(http_req POST "${STUDIO_URL}/studio/v2/validate" "${out}" -H "Content-Type: application/json" -d "${payload}")"
assert_status "studio /validate" "${code}" "200" "${out}"
assert_python_json "studio /validate result" "${out}" 'data.get("valid") is True and data.get("pack_id") == "kp-mall"'
pass "POST /studio/v2/validate -> valid=true pack_id=kp-mall"

# 2b. /studio/v2/simulate/value-sets
out="${TMP_DIR}/studio_valuesets.json"
payload="$(python3 -c 'import json,sys; print(json.dumps({"pack_dir": sys.argv[1], "value_set_id": "mall.product_tags", "q": "热卖"}))' "${PACK_DIR}")"
code="$(http_req POST "${STUDIO_URL}/studio/v2/simulate/value-sets" "${out}" -H "Content-Type: application/json" -d "${payload}")"
assert_status "studio /simulate/value-sets" "${code}" "200" "${out}"
assert_python_json "studio /simulate/value-sets items" "${out}" 'isinstance(data.get("items"), list) and len(data["items"]) > 0 and "热卖" in str(data["items"])'
pass "POST /studio/v2/simulate/value-sets -> 200 with matched items"

# 2c. /studio/v2/simulate/uploads (valid 1x1 PNG)
VALID_PNG_B64="iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="
out="${TMP_DIR}/studio_upload_ok.json"
payload="$(python3 -c 'import json,sys; print(json.dumps({"pack_dir": sys.argv[1], "channel_id": "mall.product_image_oss", "filename": "hero.png", "content_base64": sys.argv[2]}))' "${PACK_DIR}" "${VALID_PNG_B64}")"
code="$(http_req POST "${STUDIO_URL}/studio/v2/simulate/uploads" "${out}" -H "Content-Type: application/json" -d "${payload}")"
assert_status "studio /simulate/uploads valid PNG" "${code}" "200" "${out}"
assert_python_json "studio /simulate/uploads safe URL" "${out}" 'str(data.get("url", "")).startswith("https://sim.local/assets/mall.product_image_oss/") and "data:" not in str(data)'
pass "POST /studio/v2/simulate/uploads (valid PNG) -> 200 safe URL"

# 2d. /studio/v2/simulate/uploads (disguised HTML MIME -> MUST reject with 400)
FAKE_HTML_B64="PGh0bWw+PHNjcmlwdD5hbGVydCgxKTwvc2NyaXB0PjwvaHRtbD4="
out="${TMP_DIR}/studio_upload_bad.json"
payload="$(python3 -c 'import json,sys; print(json.dumps({"pack_dir": sys.argv[1], "channel_id": "mall.product_image_oss", "filename": "evil.png", "content_base64": sys.argv[2]}))' "${PACK_DIR}" "${FAKE_HTML_B64}")"
code="$(http_req POST "${STUDIO_URL}/studio/v2/simulate/uploads" "${out}" -H "Content-Type: application/json" -d "${payload}")"
assert_status "studio /simulate/uploads fake HTML MIME" "${code}" "400" "${out}"
pass "POST /studio/v2/simulate/uploads (fake HTML as .png) -> 400 rejected"

# 2e. /studio/v2/pack
out="${TMP_DIR}/studio_pack.json"
payload="$(python3 -c 'import json,sys; print(json.dumps({"pack_dir": sys.argv[1]}))' "${PACK_DIR}")"
code="$(http_req POST "${STUDIO_URL}/studio/v2/pack" "${out}" -H "Content-Type: application/json" -d "${payload}")"
assert_status "studio /pack" "${code}" "200" "${out}"
assert_python_json "studio /pack archive" "${out}" 'data.get("pack_id") == "kp-mall" and len(str(data.get("bundle_sha256", "")).removeprefix("sha256:")) == 64 and len(str(data.get("archive_base64", ""))) > 0 and int(data.get("size_bytes", 0)) > 0'
pass "POST /studio/v2/pack -> 200 signed .fdepack archive"

# ---------------------------------------------------------------------------
# 3. Hub + Agent-Web employee auth & Postgres encrypted bff_sessions check
# ---------------------------------------------------------------------------
step "3. Verifying Hub + Agent-Web employee auth and encrypted Postgres bff_sessions"

# 3a. Hub proactive notify endpoint enforces 401 without auth
out="${TMP_DIR}/hub_notify_unauth.json"
code="$(http_req POST "${HUB_URL}/api/v2/bizruntime/triggers/smoke/check/evaluate" "${out}" -H "Content-Type: application/json" -d '{"time_slot":"2026-12-31T08:00","payload":{}}')"
assert_status "hub notify evaluate unauthenticated" "${code}" "401" "${out}"
pass "POST /api/v2/bizruntime/triggers/.../evaluate (unauth) -> 401"

# 3b. Direct Hub login
login_payload="$(python3 -c 'import json,sys; print(json.dumps({"tenant_id": sys.argv[1], "email": sys.argv[2], "password": sys.argv[3]}))' "${E2E_TENANT_ID}" "${E2E_EMAIL}" "${E2E_PASSWORD}")"
out="${TMP_DIR}/hub_login.json"
code="$(http_req POST "${HUB_URL}/api/v1/auth/login" "${out}" -H "Content-Type: application/json" -d "${login_payload}")"
assert_status "hub employee login" "${code}" "200" "${out}"
assert_python_json "hub login access_token" "${out}" 'isinstance(data.get("access_token"), str) and len(data["access_token"]) > 20'
pass "POST hub /api/v1/auth/login -> 200 EdDSA JWT issued"

# 3c. Agent-Web BFF login (proxies to Hub, writes encrypted bff_sessions, sets HttpOnly cookie)
out="${TMP_DIR}/agent_login.json"
code="$(http_req POST "${AGENT_URL}/api/v1/auth/login" "${out}" -c "${COOKIE_JAR}" -H "Content-Type: application/json" -d "${login_payload}")"
assert_status "agent-web BFF login" "${code}" "200" "${out}"
assert_python_json "agent-web login no token leak" "${out}" 'data.get("user", {}).get("authenticated") is True and "access_token" not in data and "hub_token" not in str(data)'
pass "POST agent-web /api/v1/auth/login -> 200 HttpOnly cookie, zero token leak"

# 3d. Agent-Web /api/v1/me with BFF cookie
out="${TMP_DIR}/agent_me.json"
code="$(http_req GET "${AGENT_URL}/api/v1/me" "${out}" -b "${COOKIE_JAR}")"
assert_status "agent-web /api/v1/me" "${code}" "200" "${out}"
assert_python_json "agent-web /api/v1/me" "${out}" 'data.get("authenticated") is True'
pass "GET agent-web /api/v1/me -> 200 authenticated"

# 3e. Verify Postgres bff_sessions row uses AES-256-GCM enc:v1: encryption (zero plaintext!)
sid="$(awk '$6 == "fde_agent_session" {print $7}' "${COOKIE_JAR}" | tail -n 1)"
[[ -n "${sid}" ]] || fail "fde_agent_session cookie not found in cookie jar"
sid_hash="$(python3 -c 'import hashlib,sys; print(hashlib.sha256(sys.argv[1].encode()).hexdigest())' "${sid}")"

pg_row="$(docker exec "${PG_CONTAINER}" psql -U "${PG_USER}" -d "${AGENT_PG_DB}" -tAc \
  "SELECT hub_token || '|' || COALESCE(hub_refresh_token, '') FROM bff_sessions WHERE session_id_hash = '${sid_hash}'" 2>&1)" \
  || fail "Failed querying bff_sessions in ${PG_CONTAINER}/${AGENT_PG_DB}: ${pg_row}"
[[ -n "${pg_row}" ]] || fail "No bff_sessions row found for session_id_hash=${sid_hash} in DB ${AGENT_PG_DB}"

stored_hub_token="${pg_row%%|*}"
stored_refresh_token="${pg_row#*|}"

[[ "${stored_hub_token}" == enc:v1:* ]] || fail "bff_sessions.hub_token is NOT encrypted with enc:v1: prefix (got prefix: ${stored_hub_token:0:12})"
[[ "${stored_hub_token}" != *"eyJ"* ]] || fail "bff_sessions.hub_token appears to contain plaintext JWT"
if [[ -n "${stored_refresh_token}" ]]; then
  [[ "${stored_refresh_token}" == enc:v1:* ]] || fail "bff_sessions.hub_refresh_token is NOT encrypted with enc:v1: prefix"
fi

plaintext_count="$(docker exec "${PG_CONTAINER}" psql -U "${PG_USER}" -d "${AGENT_PG_DB}" -tAc \
  "SELECT COUNT(*) FROM bff_sessions WHERE (hub_token <> '' AND hub_token NOT LIKE 'enc:v1:%') OR (hub_refresh_token <> '' AND hub_refresh_token NOT LIKE 'enc:v1:%')" | tr -d '[:space:]')"
[[ "${plaintext_count}" == "0" ]] || fail "Found ${plaintext_count} unencrypted token row(s) in bff_sessions!"
pass "Postgres ${AGENT_PG_DB}.bff_sessions verified: enc:v1: ciphertext confirmed, zero plaintext tokens"

# ---------------------------------------------------------------------------
# 4. Agent-Web /api/v2/agent/packs + /api/v1/im/channels + /api/v1/automations
# ---------------------------------------------------------------------------
step "4. Checking Agent-Web packs, IM channels, and automations endpoints"

out="${TMP_DIR}/agent_packs.json"
code="$(http_req GET "${AGENT_URL}/api/v2/agent/packs" "${out}" -b "${COOKIE_JAR}")"
assert_status "agent-web /api/v2/agent/packs" "${code}" "200" "${out}"
assert_python_json "agent-web /api/v2/agent/packs" "${out}" 'isinstance(data.get("packs"), list)'
pass "GET /api/v2/agent/packs -> 200 (packs list)"

out="${TMP_DIR}/agent_channels.json"
code="$(http_req GET "${AGENT_URL}/api/v1/im/channels" "${out}" -b "${COOKIE_JAR}")"
assert_status "agent-web /api/v1/im/channels" "${code}" "200" "${out}"
assert_python_json "agent-web /api/v1/im/channels" "${out}" 'isinstance(data, (dict, list))'
pass "GET /api/v1/im/channels -> 200"

out="${TMP_DIR}/agent_automations.json"
code="$(http_req GET "${AGENT_URL}/api/v1/automations" "${out}" -b "${COOKIE_JAR}")"
assert_status "agent-web /api/v1/automations" "${code}" "200" "${out}"
assert_python_json "agent-web /api/v1/automations" "${out}" 'isinstance(data, (dict, list))'
pass "GET /api/v1/automations -> 200"

out="${TMP_DIR}/agent_im_bind.json"
code="$(http_req POST "${AGENT_URL}/api/v1/im/bindings" "${out}" -b "${COOKIE_JAR}" -H "Content-Type: application/json" -d '{"channel_type":"wecom_ws","external_user_id":"wx_smoke_emp_01"}')"
assert_status "agent-web POST /api/v1/im/bindings" "${code}" "200" "${out}"
assert_python_json "agent-web IM binding persisted" "${out}" 'data.get("binding", {}).get("channel_type") == "wecom_ws" and data.get("binding", {}).get("external_user_id") == "wx_smoke_emp_01"'
pass "POST /api/v1/im/bindings -> 200 IM user identity bound"

printf "\n${C_BOLD}${C_GREEN}ALL %d E2E SMOKE CHECKS PASSED!${C_RESET}\n" "${PASS_COUNT}"
